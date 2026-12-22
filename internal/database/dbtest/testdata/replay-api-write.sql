-- Bind the same UUID and server fingerprint used by claim-api-write.sql.
-- A separate READ COMMITTED statement sees the concurrent winner after its commit.
-- Return the original ID without reapplying the operation. A null ID means conflicting
-- input for this key (HTTP 409). Treat a missing row as an error and roll back.
SELECT CASE WHEN request_hash = $2::bytea THEN result_id END AS result_id
FROM public.api_writes
WHERE user_id = current_setting('shadetree.user_id')::uuid AND request_key = $1::uuid;
