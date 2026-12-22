-- The technician directory exposes only the account label and availability.
CREATE VIEW public.technicians AS
    SELECT id, coalesce(nullif(display_name,''),username) AS name,
           disabled IS NOT NULL AS inactive FROM public.users;
GRANT SELECT ON public.technicians, public.vehicle_restrictions TO SESSION_USER;

GRANT SELECT, INSERT (id, name, description), UPDATE (name, description, deleted)
    ON public.services TO SESSION_USER;
GRANT SELECT, INSERT (id, name, notes), UPDATE (name, notes, deleted)
    ON public.workshops TO SESSION_USER;

GRANT SELECT,
    INSERT (id, vehicle_id, provider_kind, workshop_id, summary, notes, started_on, completed_on,
            odometer_in_id, odometer_out_id, invoice_number, cost, currency, payment_source,
            payment_wallet, card_present, work_kind, expected),
    UPDATE (provider_kind, workshop_id, summary, notes, started_on, completed_on,
            odometer_in_id, odometer_out_id, invoice_number, cost, currency, payment_source,
            payment_wallet, card_present, work_kind, expected, deleted, vehicle_id)
    ON public.work_records TO SESSION_USER;
GRANT SELECT, INSERT (work_record_id, service_id, notes), UPDATE (notes, deleted)
    ON public.work_record_services TO SESSION_USER;
GRANT SELECT, INSERT (work_record_id, user_id), UPDATE (deleted)
    ON public.work_record_technicians TO SESSION_USER;
GRANT SELECT, INSERT (work_record_id, vehicle_id, squawk_id, outcome), UPDATE (outcome, deleted)
    ON public.work_record_squawks TO SESSION_USER;

GRANT SELECT,
    INSERT (id, vehicle_id, summary, origin, notes, observed_on, observed_at, time_zone,
            odometer_reading_id, assigned_to, workshop_id, scheduled_for, due_on, review_on,
            review_odometer, review_unit, impact, restriction, reported_by, status),
    UPDATE (summary, origin, notes, observed_on, observed_at, time_zone, odometer_reading_id,
            assigned_to, workshop_id, scheduled_for, due_on, review_on, review_odometer,
            review_unit, impact, restriction, status, disposition, closed, closed_by,
            released, released_by, deleted, vehicle_id)
    ON public.squawks TO SESSION_USER;
GRANT SELECT, INSERT (squawk_id, user_id, kind, notes) ON public.squawk_updates TO SESSION_USER;

GRANT SELECT (work_record_id, squawk_id), INSERT (work_record_id, squawk_id)
    ON public.media_attachments TO SESSION_USER;
