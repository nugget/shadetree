-- Keep the submitted scale, including a documented zero.
ALTER TABLE public.tires
    ADD COLUMN starting_distance numeric
        CHECK (starting_distance >= 0 AND starting_distance < 10000000000 AND scale(starting_distance) <= 4),
    ADD COLUMN starting_distance_unit text CHECK (starting_distance_unit IN ('mi', 'km')),
    ADD COLUMN starting_distance_source text CHECK (starting_distance_source ~ '[^[:space:]]'),
    ADD CONSTRAINT tires_starting_distance_fields_check
        CHECK (num_nonnulls(starting_distance, starting_distance_unit, starting_distance_source) IN (0, 3));

COMMENT ON COLUMN public.tires.starting_distance IS
    'Distance on this physical tire before its first recorded installation. Null when unknown.';
COMMENT ON COLUMN public.tires.starting_distance_unit IS
    'Original unit of the starting distance, mi or km.';
COMMENT ON COLUMN public.tires.starting_distance_source IS
    'Evidence for prior tire use, such as a previous owner’s log.';

GRANT INSERT (starting_distance, starting_distance_unit, starting_distance_source),
      UPDATE (starting_distance, starting_distance_unit, starting_distance_source)
    ON public.tires TO SESSION_USER;

-- Aggregate first so each rotation or return from storage cannot add prior use again.
CREATE OR REPLACE VIEW public.tire_mileage AS
WITH periods AS (
    SELECT tire_id, sum(distance_km) AS km, bool_or(distance_km IS NULL) AS incomplete,
           bool_or(installed) AS installed
    FROM public.wheel_installation_distances
    WHERE tire_id IS NOT NULL
    GROUP BY tire_id
), totals AS (
    SELECT t.id AS tire_id,
           CASE t.starting_distance_unit
               WHEN 'mi' THEN t.starting_distance * 1.609344 + coalesce(p.km, 0)
               WHEN 'km' THEN t.starting_distance + coalesce(p.km, 0)
               ELSE p.km
           END AS km,
           coalesce(p.incomplete, t.starting_distance IS NULL) AS incomplete,
           coalesce(p.installed, false) AS installed
    FROM public.tires t LEFT JOIN periods p ON p.tire_id = t.id
    WHERE t.deleted IS NULL
)
SELECT tire_id, round(km / 1.609344, 4)::numeric(18,4) AS known_miles,
       round(km, 4)::numeric(18,4) AS known_km, incomplete, installed
FROM totals;

COMMENT ON VIEW public.tire_mileage IS
    'Documented starting distance plus measured installation distances, rounded once. Both totals are null without any supported distance.';
COMMENT ON COLUMN public.tire_mileage.incomplete IS
    'True if an installation lacks a usable distance or the tire has neither installations nor a starting distance. Unrecorded use cannot be detected.';
