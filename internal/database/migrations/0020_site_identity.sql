-- The installation is distinct from outside shops in public.workshops.
-- Presentation images are explicitly public. Never expose archive media here.
ALTER TABLE public.site_settings
    ADD COLUMN short_name text,
    ADD COLUMN accent_color text,
    ADD COLUMN address_line_1 text,
    ADD COLUMN address_line_2 text,
    ADD COLUMN city text,
    ADD COLUMN region text,
    ADD COLUMN postal_code text,
    ADD COLUMN country text,
    ADD COLUMN phone text,
    ADD COLUMN email text,
    ADD COLUMN url text,
    ADD COLUMN logo bytea,
    ADD COLUMN logomark bytea,
    ADD COLUMN favicon bytea,
    ADD COLUMN app_icon bytea;

COMMENT ON COLUMN public.site_settings.name IS 'Public installation name for clients and new passkey registrations.';
COMMENT ON COLUMN public.site_settings.short_name IS 'Abbreviated public name for compact displays. Defaults to the installation name.';
COMMENT ON COLUMN public.site_settings.accent_color IS 'Public sRGB accent in lowercase #rrggbb.';
COMMENT ON COLUMN public.site_settings.address_line_1 IS 'First line of the workshop mailing address for signed-in clients.';
COMMENT ON COLUMN public.site_settings.address_line_2 IS 'Second address line, such as a suite or unit.';
COMMENT ON COLUMN public.site_settings.city IS 'Workshop city or locality.';
COMMENT ON COLUMN public.site_settings.region IS 'Workshop state, province or region.';
COMMENT ON COLUMN public.site_settings.postal_code IS 'Preserve letters, spaces and leading zeros.';
COMMENT ON COLUMN public.site_settings.country IS 'Workshop country as printed on receipts.';
COMMENT ON COLUMN public.site_settings.phone IS 'Workshop telephone number in display format.';
COMMENT ON COLUMN public.site_settings.email IS 'Workshop contact email address.';
COMMENT ON COLUMN public.site_settings.url IS 'Workshop website for receipts and signed-in clients. Independent of the sign-in origin.';
COMMENT ON COLUMN public.site_settings.logo IS 'Public workshop logo PNG, optionally wide.';
COMMENT ON COLUMN public.site_settings.logomark IS 'Public square workshop mark PNG.';
COMMENT ON COLUMN public.site_settings.favicon IS 'Public square browser tab PNG.';
COMMENT ON COLUMN public.site_settings.app_icon IS 'Public square application icon PNG.';

GRANT SELECT (id, name, short_name, accent_color, address_line_1, address_line_2, city,
              region, postal_code, country, phone, email, url, time_zone, registration_warning_days,
              logo, logomark, favicon, app_icon),
      UPDATE (name, short_name, accent_color, address_line_1, address_line_2, city,
              region, postal_code, country, phone, email, url, time_zone, registration_warning_days,
              logo, logomark, favicon, app_icon)
ON public.site_settings TO SESSION_USER;
