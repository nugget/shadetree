-- A browser can label its current sign-in without changing its lifetime.
GRANT UPDATE (name) ON public.sessions TO SESSION_USER;
