-- Each account keeps one replaceable PNG outside public site artwork and
-- archive originals. Disablement hides the picture without erasing it.
ALTER TABLE public.users ADD COLUMN profile_picture bytea;
COMMENT ON COLUMN public.users.profile_picture IS 'Optional square PNG visible to signed-in users while the account is enabled.';
GRANT SELECT (profile_picture), UPDATE (profile_picture) ON public.users TO SESSION_USER;

CREATE OR REPLACE VIEW public.technicians AS
    SELECT id, coalesce(nullif(display_name,''),username) AS name,
           disabled IS NOT NULL AS inactive,
           disabled IS NULL AND profile_picture IS NOT NULL AS has_picture
    FROM public.users;
