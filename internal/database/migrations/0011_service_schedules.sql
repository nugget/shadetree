-- A rule stays with its original vehicle and service. The visit supplies the
-- vehicle for a milestone so both composite foreign keys can check it.
GRANT SELECT,
    INSERT (id, vehicle_id, service_id, source, schedule_kind, first_months, first_distance,
            interval_months, interval_distance, distance_unit, anchor_on, enabled, notes),
    UPDATE (source, schedule_kind, first_months, first_distance, interval_months,
            interval_distance, distance_unit, anchor_on, enabled, notes, deleted)
    ON public.service_schedules TO SESSION_USER;
GRANT INSERT (service_schedule_id, occurrence, schedule_vehicle_id),
    UPDATE (service_schedule_id, occurrence, schedule_vehicle_id)
    ON public.work_record_services TO SESSION_USER;
GRANT SELECT (service_schedule_id), INSERT (service_schedule_id)
    ON public.media_attachments TO SESSION_USER;
