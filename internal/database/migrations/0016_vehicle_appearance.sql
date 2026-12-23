-- A thumbnail selects one direct attachment. A new attachment of the
-- same original must not revive a withdrawn selection.
ALTER TABLE public.media_attachments
    ADD CONSTRAINT media_attachments_vehicle_id_id_key UNIQUE (vehicle_id, id);

ALTER TABLE public.vehicles
    ADD COLUMN display_color text,
    ADD COLUMN thumbnail_attachment_id uuid,
    ADD CONSTRAINT vehicles_thumbnail_attachment_fkey
        FOREIGN KEY (id, thumbnail_attachment_id)
        REFERENCES public.media_attachments (vehicle_id, id);

COMMENT ON COLUMN public.vehicles.display_color IS
    'Optional opaque sRGB color for charts and icons, stored as lowercase #rrggbb, independent of paint.';
COMMENT ON COLUMN public.vehicles.thumbnail_attachment_id IS
    'Direct image attachment chosen for this vehicle. Hide it when the link or original is withdrawn.';

GRANT INSERT (display_color, thumbnail_attachment_id),
    UPDATE (display_color, thumbnail_attachment_id) ON public.vehicles TO SESSION_USER;
