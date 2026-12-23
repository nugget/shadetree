-- Enable the existing event and logbook records. No dates or links are
-- inferred for observations or squawks already in the archive.
GRANT SELECT,
    INSERT (id, vehicle_id, kind, name, planned_start_on, planned_finish_on,
            started_on, finished_on, odometer_in_id, odometer_out_id, notes),
    UPDATE (vehicle_id, kind, name, planned_start_on, planned_finish_on,
            started_on, finished_on, odometer_in_id, odometer_out_id, notes, deleted)
    ON public.events TO SESSION_USER;
GRANT SELECT,
    INSERT (id, vehicle_id, occurred_on, occurred_at, time_zone, odometer_reading_id,
            event_id, author_id, title, body),
    UPDATE (vehicle_id, occurred_on, occurred_at, time_zone, odometer_reading_id,
            event_id, author_id, title, body, deleted)
    ON public.logbook_entries TO SESSION_USER;
GRANT INSERT (event_id, event_phase), UPDATE (event_id, event_phase)
    ON public.squawks TO SESSION_USER;
GRANT SELECT (event_id, logbook_entry_id), INSERT (event_id, logbook_entry_id)
    ON public.media_attachments TO SESSION_USER;

-- Check all active uses without exposing expense records to the login.
CREATE VIEW public.active_event_references (event_id) AS
    SELECT event_id FROM public.logbook_entries WHERE deleted IS NULL
    UNION ALL SELECT event_id FROM public.squawks WHERE deleted IS NULL
    UNION ALL SELECT event_id FROM public.measurement_sets WHERE deleted IS NULL
    UNION ALL SELECT event_id FROM public.expenses WHERE deleted IS NULL;
GRANT SELECT ON public.active_event_references TO SESSION_USER;
