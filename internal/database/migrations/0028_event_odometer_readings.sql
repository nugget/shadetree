-- Historical imports may include reconstructed values. Leave the origin
-- unknown for existing records rather than guessing from their links.
ALTER TABLE public.odometer_readings ADD COLUMN origin text
    CHECK (origin IN ('observed','reported','synthetic'));
COMMENT ON COLUMN public.odometer_readings.origin IS
    'Observed on the vehicle, reported by a source or synthetically reconstructed. Null when unknown.';
GRANT INSERT (origin), UPDATE (origin) ON public.odometer_readings TO SESSION_USER;

-- One reading can document both boundaries of a stationary vehicle. Preserve
-- both roles and allow any number of distinct readings with no role.
CREATE TABLE public.event_odometer_readings (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    event_id uuid NOT NULL,
    vehicle_id uuid NOT NULL,
    odometer_reading_id uuid NOT NULL,
    role text CHECK (role IN ('start','finish')),
    added timestamptz DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamptz DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamptz,
    added_by uuid REFERENCES public.users(id),
    changed_by uuid REFERENCES public.users(id),
    FOREIGN KEY (event_id,vehicle_id) REFERENCES public.event_vehicles(event_id,vehicle_id),
    FOREIGN KEY (vehicle_id,odometer_reading_id) REFERENCES public.odometer_readings(vehicle_id,id),
    UNIQUE NULLS NOT DISTINCT (event_id,vehicle_id,odometer_reading_id,role)
);
CREATE UNIQUE INDEX event_odometer_boundary_idx ON public.event_odometer_readings (event_id,vehicle_id,role)
    WHERE deleted IS NULL AND role IS NOT NULL;
CREATE INDEX event_odometer_reading_idx ON public.event_odometer_readings (odometer_reading_id);
COMMENT ON TABLE public.event_odometer_readings IS
    'Explicit evidence for one participant. A date match alone never creates a link.';
COMMENT ON COLUMN public.event_odometer_readings.role IS
    'Start or finish as identified by the source. Omit for other explicit links.';

INSERT INTO public.event_odometer_readings
    (event_id,vehicle_id,odometer_reading_id,role,added,changed,added_by,changed_by,deleted)
SELECT p.event_id,p.vehicle_id,b.reading_id,b.role,p.added,p.changed,p.added_by,p.changed_by,p.deleted
FROM public.event_vehicles p
CROSS JOIN LATERAL (VALUES (p.odometer_in_id,'start'),(p.odometer_out_id,'finish')) b(reading_id,role)
WHERE b.reading_id IS NOT NULL;
CREATE TRIGGER event_odometer_readings_stamp_record BEFORE INSERT OR UPDATE ON public.event_odometer_readings
    FOR EACH ROW EXECUTE FUNCTION public.stamp_record();
GRANT SELECT, INSERT (event_id,vehicle_id,odometer_reading_id,role), UPDATE (deleted)
    ON public.event_odometer_readings TO SESSION_USER;

CREATE OR REPLACE VIEW public.active_reading_references (reading_id) AS
    SELECT odometer_in_id FROM public.vehicles WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.vehicles WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.fuel_fills WHERE deleted IS NULL
    UNION ALL SELECT l.odometer_reading_id FROM public.event_odometer_readings l
        JOIN public.event_vehicles p USING (event_id,vehicle_id) JOIN public.events e ON e.id=p.event_id
        WHERE l.deleted IS NULL AND p.deleted IS NULL AND e.deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.logbook_entries WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.squawks WHERE deleted IS NULL
    UNION ALL SELECT odometer_in_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.wheel_changes WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.measurement_sets WHERE deleted IS NULL;

-- Known instants order timed readings, even across source time zones.
-- An observation without a time can only compete on its local day.
CREATE OR REPLACE VIEW public.latest_odometer AS
WITH readings AS (
    SELECT id, vehicle_id, observed_on, observed_at, reading, unit,
           max(observed_at) OVER (PARTITION BY vehicle_id) AS last_instant
    FROM public.odometer_readings
    WHERE deleted IS NULL AND origin IS DISTINCT FROM 'synthetic' AND observed_on <= (SELECT evaluated_on FROM public.workshop_calendar)
), meters AS (
    -- An earlier instant can have a later local date across the date line.
    -- Only the last instant supplies a source day for comparison.
    SELECT *, max(observed_on) FILTER (WHERE observed_at IS NOT NULL)
        OVER (PARTITION BY vehicle_id) AS timed_day
    FROM readings WHERE observed_at IS NULL OR observed_at=last_instant
), checkpoints AS (
    SELECT odometer_in_id, odometer_out_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL
    SELECT a.odometer_reading_id,b.odometer_reading_id
    FROM public.event_odometer_readings a JOIN public.event_odometer_readings b USING (event_id,vehicle_id)
        JOIN public.event_vehicles p USING (event_id,vehicle_id)
        JOIN public.events e ON e.id=p.event_id
    WHERE a.role='start' AND b.role='finish' AND a.deleted IS NULL AND b.deleted IS NULL
        AND p.deleted IS NULL AND e.deleted IS NULL
), ordered AS (
    -- A date-only intake precedes its checkout even if another instant
    -- has since superseded that checkout on an earlier local day.
    SELECT m.*, max(m.observed_on) FILTER (WHERE m.observed_at IS NULL)
        OVER (PARTITION BY m.vehicle_id) AS untimed_day
    FROM meters m
    WHERE NOT EXISTS (
        SELECT FROM checkpoints pair JOIN public.odometer_readings outgoing ON outgoing.id=pair.odometer_out_id
        WHERE pair.odometer_in_id=m.id AND outgoing.id<>m.id AND outgoing.deleted IS NULL
            AND outgoing.origin IS DISTINCT FROM 'synthetic' AND outgoing.observed_on=m.observed_on
            -- The same instant can appear on two source days. A date-only
            -- checkout on the earlier day cannot displace either reading.
            AND (m.observed_at IS NULL OR outgoing.observed_at=m.observed_at
                 OR (outgoing.observed_at IS NULL AND outgoing.observed_on=m.timed_day))
    )
), remaining AS (
    SELECT *, max(reading) OVER (PARTITION BY vehicle_id) AS highest
    FROM ordered
    WHERE (observed_at IS NOT NULL AND (untimed_day IS NULL OR timed_day>=untimed_day))
       OR (observed_at IS NULL AND observed_on=untimed_day AND (timed_day IS NULL OR observed_on>=timed_day))
)
-- Only date-only readings in one unit can be ordered by value. Retain
-- all evidence for the winning value so an installation cannot use its
-- own reading twice. The ID tie-breaker only selects a stable citation.
SELECT vehicle_id, max(observed_on) AS observed_on, max(reading)::numeric(14,4) AS reading, max(unit) AS unit,
       array_agg(id ORDER BY observed_on DESC, observed_at DESC NULLS LAST, id)
           FILTER (WHERE reading=highest) AS evidence_ids
FROM remaining GROUP BY vehicle_id
HAVING min(unit)=max(unit) AND (count(observed_at)=0 OR min(reading)=max(reading));

ALTER TABLE public.event_vehicles DROP COLUMN odometer_in_id, DROP COLUMN odometer_out_id;

CREATE OR REPLACE VIEW public.wheel_installation_distances AS
WITH endpoints AS (
    SELECT i.id AS wheel_installation_id, i.vehicle_id, i.position, i.wheel_id, m.tire_id,
           i.removed_change_id IS NULL AS installed, a.id AS from_reading_id, b.id AS through_reading_id,
           CASE a.unit WHEN 'km' THEN a.reading WHEN 'mi' THEN a.reading*1.609344 END AS start_km,
           CASE b.unit WHEN 'km' THEN b.reading WHEN 'mi' THEN b.reading*1.609344 END AS end_km,
           -- Compare each reading to both bounds. An untimed reading can
           -- share a day with a timed reading that falls outside the period.
           a.origin IS DISTINCT FROM 'synthetic' AND b.origin IS DISTINCT FROM 'synthetic'
           AND coalesce(a.observed_at<=b.observed_at, a.observed_on<=b.observed_on)
           AND coalesce(a.observed_at>=f.performed_at, a.observed_on>=f.performed_on)
           AND coalesce(b.observed_at>=f.performed_at, b.observed_on>=f.performed_on)
           AND (i.removed_change_id IS NULL OR (
                coalesce(a.observed_at<=r.performed_at, a.observed_on<=r.performed_on)
                AND coalesce(b.observed_at<=r.performed_at, b.observed_on<=r.performed_on)
           )) AS within_period
    FROM public.wheel_installations i
    JOIN public.vehicles v ON v.id=i.vehicle_id AND v.deleted IS NULL
    LEFT JOIN public.tire_mountings m ON m.id=i.tire_mounting_id AND m.deleted IS NULL
    LEFT JOIN public.wheel_changes f ON f.id=i.installed_change_id AND f.deleted IS NULL
    LEFT JOIN public.wheel_changes r ON r.id=i.removed_change_id AND r.deleted IS NULL
    LEFT JOIN public.odometer_readings a ON a.id=f.odometer_reading_id AND a.deleted IS NULL
    LEFT JOIN public.latest_odometer latest ON latest.vehicle_id=i.vehicle_id
        AND i.removed_change_id IS NULL AND a.id<>ALL(latest.evidence_ids)
    LEFT JOIN public.odometer_readings b ON b.id=CASE WHEN i.removed_change_id IS NULL
        THEN latest.evidence_ids[1] ELSE r.odometer_reading_id END AND b.deleted IS NULL
    WHERE i.deleted IS NULL
)
SELECT wheel_installation_id, vehicle_id, position, wheel_id, tire_id, installed,
       from_reading_id, through_reading_id,
       (CASE WHEN within_period AND end_km>=start_km THEN end_km-start_km END)::numeric(21,10) AS distance_km
FROM endpoints;

COMMENT ON VIEW public.wheel_installation_distances IS
    'Only ordered readings within the installation and removal bounds establish distance. Compare known instants, otherwise local days. Open installations require a later reading from latest_odometer. Keep evidence IDs when distance is unknown.';
