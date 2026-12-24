-- Use one calendar for the whole workshop without changing the connection's
-- time zone or the source day of an observation.
CREATE VIEW public.workshop_calendar AS
SELECT (CURRENT_TIMESTAMP AT TIME ZONE coalesce(
    (SELECT time_zone FROM public.site_settings), 'UTC'))::date AS evaluated_on;

COMMENT ON VIEW public.workshop_calendar IS
    'One row with the workshop day at transaction start. An unset workshop time zone uses UTC.';
GRANT SELECT ON public.workshop_calendar TO SESSION_USER;

-- Keep actual coverage separate from the sequence of renewal deadlines.
-- For reminders only, a sticker with no start extends the preceding
-- deadline. It cannot fill an earlier gap between two other terms.
CREATE OR REPLACE VIEW public.registration_renewals AS
WITH terms AS (
    SELECT id, vehicle_id, starts_on, expires_on, issued_on, remind_on
    FROM public.registrations WHERE deleted IS NULL
), dated AS (
    -- A shorter overlapping term must not create a gap. Include expired
    -- terms so the preceding deadline survives until the next term starts.
    SELECT vehicle_id, starts_on, max(expires_on) OVER (
        PARTITION BY vehicle_id ORDER BY starts_on
        GROUPS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
    ) AS previous_end
    FROM terms WHERE starts_on IS NOT NULL
), gaps AS (
    SELECT vehicle_id, min(previous_end) AS stop_on
    FROM dated CROSS JOIN public.workshop_calendar
    WHERE starts_on > evaluated_on AND starts_on > previous_end+1
    GROUP BY vehicle_id
), eligible AS (
    -- Apply the first recorded break before inferring any sticker spans.
    -- Both the projection and its fallback must respect the same boundary.
    SELECT t.* FROM terms t LEFT JOIN gaps USING (vehicle_id)
    WHERE stop_on IS NULL OR t.expires_on <= stop_on
), deadlines AS (
    SELECT vehicle_id, expires_on, coalesce(starts_on,
        lag(expires_on, 1, evaluated_on) OVER (
            PARTITION BY vehicle_id ORDER BY expires_on, starts_on NULLS LAST, id
        )) AS connects_on
    FROM eligible CROSS JOIN public.workshop_calendar
    WHERE expires_on >= evaluated_on AND (starts_on IS NULL OR starts_on <= expires_on)
), periods AS (
    SELECT vehicle_id, unnest(range_agg(daterange(connects_on, expires_on, '[]'))) AS span
    FROM deadlines GROUP BY vehicle_id
)
SELECT v.id AS vehicle_id, v.display_name, v.plate,
       CASE WHEN due.id IS NULL THEN 'no_record'
            WHEN active.id IS NOT NULL THEN 'current'
            WHEN due.expires_on < evaluated_on THEN 'expired'
            WHEN p.span IS NULL AND due.starts_on > evaluated_on THEN 'upcoming'
            ELSE 'unknown' END AS coverage_status,
       active.id AS current_registration_id, active.expires_on AS current_expires_on,
       upcoming.starts_on AS next_starts_on, due.id AS renewal_registration_id,
       due.expires_on AS renew_by, due.expires_on - evaluated_on AS days_until_renewal, due.remind_on
FROM public.vehicles v
CROSS JOIN public.workshop_calendar
LEFT JOIN periods p ON p.vehicle_id=v.id AND p.span @> evaluated_on
LEFT JOIN LATERAL (
    SELECT id, expires_on FROM terms
    WHERE vehicle_id=v.id AND evaluated_on BETWEEN starts_on AND expires_on
    ORDER BY starts_on DESC, id DESC LIMIT 1
) active ON true
LEFT JOIN LATERAL (
    SELECT min(starts_on) AS starts_on FROM terms
    WHERE vehicle_id=v.id AND starts_on > evaluated_on
) upcoming ON true
LEFT JOIN LATERAL (
    SELECT id, starts_on, expires_on, remind_on FROM eligible
    WHERE vehicle_id=v.id
    -- In a gap there is no span covering today. Keep the most recent
    -- elapsed deadline ahead of paperwork for the next period.
    ORDER BY CASE WHEN expires_on=upper(p.span)-1 THEN 0
                  WHEN starts_on > evaluated_on THEN 2 ELSE 1 END,
             CASE WHEN upcoming.starts_on IS NOT NULL AND expires_on < evaluated_on
                  THEN expires_on END DESC NULLS LAST,
             coalesce(starts_on, expires_on, issued_on) DESC NULLS LAST, id DESC
    LIMIT 1
) due ON true
WHERE v.deleted IS NULL AND (v.retired_on IS NULL OR v.retired_on > evaluated_on);

COMMENT ON VIEW public.registration_renewals IS
    'One row per active vehicle on the workshop day. A missing start can extend a renewal deadline without proving current coverage.';
COMMENT ON COLUMN public.registration_renewals.renew_by IS
    'Inclusive deadline through confirmed renewals up to a recorded gap. Check coverage_status separately.';
