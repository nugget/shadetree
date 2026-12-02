-- Attachments get their first writer: the API, which puts a stored file,
-- such as a scanned invoice or a photo, on a vehicle, a work record, or a
-- registration. Nothing wrote the table before this, so it is empty, and
-- its columns take the shapes the API writes.

-- Every attachment is a stored file. A link, which 0001 allowed, waits
-- until something needs one.
ALTER TABLE attachments DROP COLUMN url;

ALTER TABLE attachments
    -- bytea, as every column that names a stored file is, so the nightly
    -- backup copies the file.
    ALTER COLUMN file_sha256 TYPE bytea USING decode(file_sha256, 'hex'),
    ALTER COLUMN file_sha256 SET NOT NULL,
    -- What Shadetree reads from the file's bytes when it is attached, never
    -- what a client says.
    ALTER COLUMN content_type SET NOT NULL,
    ALTER COLUMN byte_size SET NOT NULL,
    ADD COLUMN notes text NOT NULL DEFAULT '',
    -- The paperless-ngx document the file was copied from, or NULL. Two
    -- attachments of one file, on two records, both carry it.
    ADD COLUMN paperless_id bigint,
    ADD COLUMN updated_by bigint REFERENCES users,
    ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
