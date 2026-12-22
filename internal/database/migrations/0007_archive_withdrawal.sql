-- Retain the original relationships. Only active rows reserve a reading
-- or prevent attaching the same original to the same record again.
ALTER TABLE public.fuel_fills DROP CONSTRAINT fuel_fills_odometer_reading_id_key;
CREATE UNIQUE INDEX fuel_fills_odometer_reading_id_key
    ON public.fuel_fills (odometer_reading_id)
    WHERE deleted IS NULL AND odometer_reading_id IS NOT NULL;

ALTER TABLE public.media_attachments DROP CONSTRAINT media_attachments_media_target_key;
CREATE UNIQUE INDEX media_attachments_media_target_key
    ON public.media_attachments (media_id, vehicle_id, fuel_fill_id, odometer_reading_id,
        work_record_id, squawk_id, tire_id, tire_mounting_id, registration_id, service_schedule_id,
        measurement_id, event_id, expense_id, service_guide_id, logbook_entry_id, measurement_set_id)
    NULLS NOT DISTINCT WHERE deleted IS NULL;
COMMENT ON TABLE public.media_attachments IS
    'One use of an original. Reattaching after withdrawal creates a new link and preserves the old one.';

-- Check all uses of an odometer value without granting the application
-- access to unrelated columns. Evidence follows the visibility of its target.
CREATE VIEW public.active_reading_references (reading_id) AS
    SELECT odometer_in_id FROM public.vehicles WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.vehicles WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.fuel_fills WHERE deleted IS NULL
    UNION ALL SELECT odometer_in_id FROM public.events WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.events WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.logbook_entries WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.squawks WHERE deleted IS NULL
    UNION ALL SELECT odometer_in_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.wheel_changes WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.measurement_sets WHERE deleted IS NULL;

GRANT SELECT ON public.active_reading_references TO SESSION_USER;
GRANT UPDATE (deleted) ON public.fuel_fills, public.odometer_readings,
    public.media, public.media_attachments TO SESSION_USER;
