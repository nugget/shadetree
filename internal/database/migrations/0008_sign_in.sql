-- Browser sign-in: each user's password, the sessions that signing in
-- starts, and the single-use links that set a password. Secrets are stored
-- only as hashes: a password as an Argon2id string that names its own
-- parameters, the rest as the SHA-256 of a 256-bit random secret.
ALTER TABLE users ADD COLUMN password_hash text;

-- A signed-in browser, which holds the secret in a cookie.
CREATE TABLE sessions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users,
    secret_hash bytea NOT NULL UNIQUE,
    -- Moves forward as the session is used.
    expires_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    -- When it was signed out or ended by an administrator.
    ended_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user ON sessions (user_id);

-- A link that sets a user's password once.
CREATE TABLE password_links (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users,
    secret_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    -- When it set a password, or a newer link or an administrator ended it.
    ended_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX password_links_user ON password_links (user_id);
