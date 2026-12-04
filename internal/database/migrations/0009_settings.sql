-- The settings that make an installation its own, which an administrator
-- changes from the browser rather than the stack's environment. One row,
-- whose id is always 1, holds them all, each in a column of its own type.
-- There is no row until the first save, so until then every setting has
-- its default.
CREATE TABLE settings (
    id smallint PRIMARY KEY,
    -- What the site is called, in every page's title and header; empty
    -- for the default, Shadetree.
    site_name text NOT NULL DEFAULT '',
    -- The logo, a PNG or JPEG in the file store, or NULL for none.
    logo_sha256 bytea,
    updated_by bigint REFERENCES users,
    updated_at timestamptz NOT NULL DEFAULT now()
);
