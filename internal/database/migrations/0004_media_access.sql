-- Original bytes and link destinations are fixed at creation. Allow
-- corrections to the description of an original and each use of it.
GRANT SELECT, INSERT (id, content, content_type, original_filename, source, source_reference),
    UPDATE (content_type, original_filename, source, source_reference)
    ON public.media TO SESSION_USER;

GRANT SELECT (id, media_id, vehicle_id, fuel_fill_id, odometer_reading_id, caption, added, deleted),
    INSERT (id, media_id, vehicle_id, fuel_fill_id, odometer_reading_id, caption),
    UPDATE (caption) ON public.media_attachments TO SESSION_USER;
