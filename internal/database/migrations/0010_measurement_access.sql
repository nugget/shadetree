-- A metric keeps its result kind. A reading keeps its set and original ID.
GRANT SELECT, INSERT (id, name, description, result_kind), UPDATE (name, description, deleted)
    ON public.metrics TO SESSION_USER;
GRANT SELECT,
    INSERT (id, vehicle_id, observed_on, observed_at, time_zone, odometer_reading_id,
            event_id, work_record_id, squawk_id, notes),
    UPDATE (vehicle_id, observed_on, observed_at, time_zone, odometer_reading_id,
            event_id, work_record_id, squawk_id, notes, deleted)
    ON public.measurement_sets TO SESSION_USER;
GRANT SELECT,
    INSERT (measurement_set_id, metric_id, position, point, tire_id, value, unit, qualifier, boolean_value, notes),
    UPDATE (metric_id, position, point, tire_id, value, unit, qualifier, boolean_value, notes, deleted)
    ON public.measurements TO SESSION_USER;

-- Check existing references without exposing event or tire details.
GRANT SELECT (id, vehicle_id, deleted) ON public.events TO SESSION_USER;
GRANT SELECT (id, deleted) ON public.tires TO SESSION_USER;
GRANT SELECT (measurement_id, measurement_set_id), INSERT (measurement_id, measurement_set_id)
    ON public.media_attachments TO SESSION_USER;
