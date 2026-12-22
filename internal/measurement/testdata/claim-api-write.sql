-- Run after authentication, authorization and transaction-local actor setup.
-- Bind $1 to the client's UUID and $2 to the server's binary request fingerprint.
-- Use a READ COMMITTED transaction. If this returns a UUID, use it for the new record.
-- Commit only after all related writes succeed. Send the response after commit.
-- On zero rows, run replay-api-write.sql as a separate statement in this transaction.
INSERT INTO public.api_writes (user_id, request_key, request_hash)
VALUES (current_setting('shadetree.user_id')::uuid, $1::uuid, $2::bytea)
ON CONFLICT (user_id, request_key) DO NOTHING
RETURNING result_id;
