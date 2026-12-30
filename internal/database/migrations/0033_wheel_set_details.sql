-- Preserve the original markings. A size designation alone does not establish
-- which dimension, unit or offset the owner intended.
ALTER TABLE public.wheel_sets
    ADD COLUMN description text,
    ADD COLUMN acquired_on date CHECK (isfinite(acquired_on)),
    ADD COLUMN disposed_on date CHECK (isfinite(disposed_on)),
    ADD COLUMN disposition text,
    ADD CONSTRAINT wheel_sets_ownership_dates CHECK (acquired_on <= disposed_on),
    ADD CONSTRAINT wheel_sets_disposition CHECK (
        disposition IS NULL OR (disposed_on IS NOT NULL AND btrim(disposition) <> '')
    );

CREATE INDEX wheel_sets_owned_idx ON public.wheel_sets (vehicle_id)
    WHERE deleted IS NULL AND disposed_on IS NULL;

COMMENT ON COLUMN public.wheel_sets.description IS 'Recognizable details such as color or manufacturer, separate from the short name and notes.';
COMMENT ON COLUMN public.wheel_sets.disposed_on IS 'Last day of ownership. Tires still mounted went with the rims.';
COMMENT ON COLUMN public.wheel_sets.disposition IS 'Reason ownership ended, such as sold, given away or scrapped.';

ALTER TABLE public.wheels
    ADD COLUMN diameter_in numeric CHECK (diameter_in > 0 AND diameter_in < 10000 AND scale(diameter_in) <= 4),
    ADD COLUMN width_in numeric CHECK (width_in > 0 AND width_in < 10000 AND scale(width_in) <= 4),
    ADD COLUMN offset_mm numeric CHECK (abs(offset_mm) < 10000 AND scale(offset_mm) <= 4),
    ADD COLUMN preferred_position text CHECK (preferred_position ~ '^[a-z][a-z0-9_]*$');

COMMENT ON COLUMN public.wheels.diameter_in IS 'Rim diameter in inches.';
COMMENT ON COLUMN public.wheels.width_in IS 'Rim width in inches.';
COMMENT ON COLUMN public.wheels.offset_mm IS 'Signed wheel offset (ET) in millimeters. Zero is a known offset.';
COMMENT ON COLUMN public.wheels.preferred_position IS 'Suggested position when there is no recorded installation on the vehicle.';

GRANT INSERT (description, acquired_on, disposed_on, disposition),
      UPDATE (description, acquired_on, disposed_on, disposition)
    ON public.wheel_sets TO SESSION_USER;
GRANT INSERT (diameter_in, width_in, offset_mm, preferred_position),
      UPDATE (diameter_in, width_in, offset_mm, preferred_position)
    ON public.wheels TO SESSION_USER;
