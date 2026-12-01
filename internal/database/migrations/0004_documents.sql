-- Intake's documents: the paperwork Shadetree holds in its file store until a
-- person reviews it. A document belongs to no record yet, so it is not an
-- attachment; when review accepts its records, their attachments name the
-- same stored file.
--
-- A bytea column whose name ends in _sha256 names a file in the file store.
-- The nightly backup copies and checks every file such a column names, so a
-- column holding any other kind of hash takes another name.

-- One file taken in for review, such as a scanned invoice copied from
-- paperless-ngx, and where it came from. Intake adds rows and never replaces
-- them. A file is taken in once. Two scans of one invoice have different
-- bytes, so they are two documents, which review pairs by vendor and invoice
-- number.
CREATE TABLE documents (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- The paperless-ngx document the file was copied from, or NULL for a file
    -- from anywhere else. Not unique: paperless-ngx can serve new bytes under
    -- one ID, and each file is its own document.
    paperless_id bigint,
    -- The file's SHA-256, its name in the file store. Unique across every
    -- row, so no file is taken in twice, whatever later becomes of it.
    file_sha256 bytea NOT NULL UNIQUE,
    -- 'application/pdf', 'image/jpeg' or 'image/png', as Shadetree reads the
    -- file's first bytes, never as the source labels it.
    content_type text NOT NULL,
    byte_size bigint NOT NULL,
    -- The source's text for the file, such as paperless-ngx's OCR, as it was
    -- when the file was taken in. It is a UTF-8 file in the file store, kept
    -- out of the row so lists stay small and change events never copy it.
    -- NULL when the source had none.
    text_sha256 bytea,
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
