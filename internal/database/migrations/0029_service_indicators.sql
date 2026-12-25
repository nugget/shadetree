-- A symbol groups reminders without changing any service or schedule IDs.
ALTER TABLE public.services ADD COLUMN indicator text
    CHECK (indicator IN ('oil','brakes','tires','battery','coolant','air_filter')),
    ADD COLUMN indicator_png bytea CHECK (octet_length(indicator_png) BETWEEN 1 AND 8192),
    ADD CHECK (indicator IS NULL OR indicator_png IS NULL);
COMMENT ON COLUMN public.services.indicator IS
    'Optional dashboard symbol shared by all schedules for this service.';
COMMENT ON COLUMN public.services.indicator_png IS
    'Optional private monochrome lamp mask, up to 64 pixels square.';
GRANT INSERT (indicator,indicator_png), UPDATE (indicator,indicator_png) ON public.services TO SESSION_USER;
