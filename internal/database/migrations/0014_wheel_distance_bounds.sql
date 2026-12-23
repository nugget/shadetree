-- Check the evidence at read time. A later correction can move a reading
-- or a checkpoint without changing the link between them.
CREATE OR REPLACE VIEW public.wheel_installation_distances AS
WITH bounds AS (
    SELECT vehicle_id,
           max(observed_at) AS last_instant,
           max(observed_on) FILTER (WHERE observed_at IS NULL) AS last_untimed_day,
           max(observed_on) FILTER (WHERE observed_at IS NOT NULL) AS last_timed_day
    FROM public.odometer_readings
    WHERE deleted IS NULL
    GROUP BY vehicle_id
), latest AS (
    -- An untimed reading on the last timed day makes the order ambiguous.
    SELECT r.vehicle_id, (array_agg(r.id))[1] AS id
    FROM public.odometer_readings r
    JOIN bounds b ON b.vehicle_id=r.vehicle_id
    WHERE r.deleted IS NULL AND (
        (r.observed_at=b.last_instant AND (b.last_untimed_day IS NULL OR r.observed_on>b.last_untimed_day))
        OR (r.observed_at IS NULL AND r.observed_on=b.last_untimed_day
            AND (b.last_timed_day IS NULL OR r.observed_on>b.last_timed_day)))
    GROUP BY r.vehicle_id
    HAVING count(*)=1
), endpoints AS (
    SELECT i.id AS wheel_installation_id, i.vehicle_id, i.position, i.wheel_id, m.tire_id,
           i.removed_change_id IS NULL AS installed, a.id AS from_reading_id, b.id AS through_reading_id,
           CASE a.unit WHEN 'km' THEN a.reading WHEN 'mi' THEN a.reading*1.609344 END AS start_km,
           CASE b.unit WHEN 'km' THEN b.reading WHEN 'mi' THEN b.reading*1.609344 END AS end_km,
           -- Compare each reading to both bounds. An untimed reading can
           -- share a day with a timed reading that falls outside the period.
           coalesce(a.observed_at<=b.observed_at, a.observed_on<=b.observed_on)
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
    LEFT JOIN latest ON latest.vehicle_id=i.vehicle_id AND i.removed_change_id IS NULL AND latest.id<>a.id
    LEFT JOIN public.odometer_readings b ON b.id=CASE WHEN i.removed_change_id IS NULL
        THEN latest.id ELSE r.odometer_reading_id END AND b.deleted IS NULL
    WHERE i.deleted IS NULL
)
SELECT wheel_installation_id, vehicle_id, position, wheel_id, tire_id, installed,
       from_reading_id, through_reading_id,
       (CASE WHEN within_period AND end_km>=start_km THEN end_km-start_km END)::numeric(21,10) AS distance_km
FROM endpoints;

COMMENT ON VIEW public.wheel_installation_distances IS
    'Only ordered readings within the installation and removal bounds establish distance. Compare known instants, otherwise local days. Open installations require a unique later observation. Keep evidence IDs when distance is unknown.';
