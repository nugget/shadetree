-- Only a deliberate owner transaction may authorize anonymous reads.
CREATE TABLE public.guest_access (
    authorized boolean PRIMARY KEY CHECK (authorized)
);
GRANT SELECT ON public.guest_access TO SESSION_USER;
