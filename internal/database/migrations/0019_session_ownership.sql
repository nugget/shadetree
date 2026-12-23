-- Each browser belongs to a local account. The credential records how
-- that browser signed in and which revocations apply to it.
ALTER TABLE public.sessions
    ADD COLUMN user_id uuid REFERENCES public.users(id),
    ADD COLUMN passkey_verified_at timestamptz;

-- Every 0018 session was issued immediately after verified registration
-- or login. Preserve the original verification time, even for revoked rows.
UPDATE public.sessions s
SET user_id = k.user_id, passkey_verified_at = s.added
FROM public.passkeys k
WHERE k.id = s.passkey_id;

ALTER TABLE public.passkeys ADD UNIQUE (user_id, id);
ALTER TABLE public.sessions
    ALTER COLUMN user_id SET NOT NULL,
    DROP CONSTRAINT sessions_passkey_id_fkey,
    ADD FOREIGN KEY (user_id, passkey_id) REFERENCES public.passkeys(user_id, id);
CREATE INDEX sessions_user_idx ON public.sessions(user_id) WHERE revoked IS NULL;

COMMENT ON TABLE public.sessions IS 'One revocable browser sign-in owned by a local account.';
COMMENT ON COLUMN public.sessions.passkey_id IS 'The passkey used for this sign-in must belong to the session owner.';
COMMENT ON COLUMN public.sessions.passkey_verified_at IS 'Verification for this browser only. A missing timestamp never authorizes adding or revoking a passkey.';

GRANT INSERT (user_id, passkey_verified_at) ON public.sessions TO SESSION_USER;
