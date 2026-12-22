-- Convert the existing column in place so the login retains its read grant
-- and the conversion leaves account identity and attribution untouched.
ALTER TABLE public.users ALTER COLUMN is_admin DROP DEFAULT;
ALTER TABLE public.users ALTER COLUMN is_admin TYPE text
    USING CASE WHEN is_admin THEN 'admin' ELSE 'member' END;
ALTER TABLE public.users RENAME COLUMN is_admin TO role;
ALTER TABLE public.users
    ALTER COLUMN role SET DEFAULT 'member',
    ADD CONSTRAINT users_role_check CHECK (role IN ('viewer', 'member', 'admin'));
COMMENT ON COLUMN public.users.role IS 'Site-wide archive access inherited by all current tokens. Viewers read, members also create and edit, and administrators can perform restricted operations.';
