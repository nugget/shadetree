-- The same opaque WebAuthn handle belongs to every passkey on an account.
-- This installation serves one relying party. Keep account IDs out of authenticators.
ALTER TABLE public.users ADD COLUMN passkey_handle bytea NOT NULL
    DEFAULT (uuid_send(gen_random_uuid()) || uuid_send(gen_random_uuid()))
    UNIQUE CHECK (octet_length(passkey_handle) = 32);
COMMENT ON COLUMN public.users.passkey_handle IS 'Stable random discoverable credential handle. Never use a username or email here.';

CREATE TABLE public.passkeys (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL REFERENCES public.users(id),
    rp text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    credential_key bytea NOT NULL UNIQUE CHECK (octet_length(credential_key) BETWEEN 1 AND 1023),
    public_key bytea NOT NULL CHECK (octet_length(public_key) > 0),
    sign_count bigint NOT NULL CHECK (sign_count BETWEEN 0 AND 4294967295),
    flags smallint NOT NULL CHECK (flags BETWEEN 0 AND 255),
    added timestamptz NOT NULL DEFAULT statement_timestamp(),
    last_used_at timestamptz,
    revoked timestamptz
);
CREATE INDEX passkeys_user_idx ON public.passkeys(user_id) WHERE revoked IS NULL;
COMMENT ON TABLE public.passkeys IS 'Discoverable account credentials. Revocation disables all copies held by a passkey provider.';
COMMENT ON COLUMN public.passkeys.credential_key IS 'Authenticator credential ID. Unique even after revocation. Expose only the row UUID to account management.';
COMMENT ON COLUMN public.passkeys.public_key IS 'COSE public key verified at enrollment. Never accept a replacement on login.';
COMMENT ON COLUMN public.passkeys.flags IS 'Raw authenticator flags from registration or the last verified assertion.';

CREATE TABLE public.sessions (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    passkey_id uuid NOT NULL REFERENCES public.passkeys(id),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    origin text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    personal boolean NOT NULL,
    added timestamptz NOT NULL DEFAULT statement_timestamp(),
    last_active_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires timestamptz NOT NULL CHECK (expires > added),
    revoked timestamptz
);
CREATE INDEX sessions_passkey_idx ON public.sessions(passkey_id) WHERE revoked IS NULL;
COMMENT ON TABLE public.sessions IS 'One revocable browser sign-in. Resolve the account and current role through the signing passkey on every request.';
COMMENT ON COLUMN public.sessions.name IS 'Display label supplied by the client. Never proof of device identity.';
COMMENT ON COLUMN public.sessions.token_hash IS 'Digest of a random cookie secret. Never expose it to clients.';

CREATE TABLE public.provisioning_tokens (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL REFERENCES public.users(id),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    origin text NOT NULL,
    recovery boolean NOT NULL,
    added timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires timestamptz NOT NULL DEFAULT (statement_timestamp() + interval '24 hours'),
    revoked timestamptz,
    consumed_at timestamptz,
    CHECK (revoked IS NULL OR consumed_at IS NULL)
);
CREATE UNIQUE INDEX one_pending_link ON public.provisioning_tokens(user_id)
    WHERE revoked IS NULL AND consumed_at IS NULL;
COMMENT ON TABLE public.provisioning_tokens IS 'Owner-issued permission to enroll one passkey. Consume only in the successful registration transaction.';

GRANT SELECT (passkey_handle) ON public.users TO SESSION_USER;
GRANT SELECT, INSERT (user_id,rp,name,credential_key,public_key,sign_count,flags),
    UPDATE (name,sign_count,flags,last_used_at,revoked) ON public.passkeys TO SESSION_USER;
GRANT SELECT, INSERT (passkey_id,token_hash,origin,name,personal,expires),
    UPDATE (last_active_at,revoked) ON public.sessions TO SESSION_USER;
GRANT SELECT, UPDATE (consumed_at) ON public.provisioning_tokens TO SESSION_USER;
