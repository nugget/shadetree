-- What a reader made of a stored file: its text, such as paperless-ngx's OCR,
-- or a model's draft of the records a scan holds. A reading depends only on
-- the file's bytes and on what read them, so it belongs to the file, whatever
-- records the file is attached to. Readings are only added: reading a file
-- again, with a better model or prompt, puts the new reading beside the old
-- ones, to compare before trusting any.
CREATE TABLE readings (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- The stored file that was read.
    file_sha256 bytea NOT NULL,
    -- What produced the reading, such as 'paperless-ngx' for its OCR, or a
    -- model's name.
    reader text NOT NULL,
    -- The instructions the reader was given, or '' for one that takes none,
    -- such as OCR. Kept so the same prompt can be given to a better reader.
    prompt text NOT NULL DEFAULT '',
    -- The reading itself, a JSON object: {"text": "…"} for a file's text, or
    -- a model's draft. Readings run to tens of kilobytes, so the row keeps
    -- them, and lists read them without a trip to the file store.
    result jsonb NOT NULL,
    created_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now()
);
-- Readings are listed by file, oldest first.
CREATE INDEX readings_file ON readings (file_sha256, id);
