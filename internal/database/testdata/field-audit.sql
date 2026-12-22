-- Run in pgAdmin on a migrated database. Reads PostgreSQL catalogs only.
-- One row per public table or view column. Filter the final SELECT to narrow the report.
-- insert_rule describes storage. The API still needs to decide who may write each field.
-- A difference across tables calls for a review. A shared column name can have several meanings.
-- View nullability cannot be inferred here. The review notes are prompts for API design.
-- The schema snapshot may change. Verify each prompt against its current default and constraints.
WITH fields AS (
    SELECT c.oid AS relation_id, a.attnum AS ordinal,
           CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view' END AS kind,
           c.relname::text AS relation_name, a.attname::text AS column_name,
           pg_catalog.format_type(a.atttypid, a.atttypmod) AS sql_type,
           CASE WHEN c.relkind = 'r' THEN NOT a.attnotnull END AS nullable,
           CASE WHEN a.attgenerated = '' THEN pg_catalog.pg_get_expr(d.adbin, d.adrelid) END AS default_value,
           CASE WHEN a.attgenerated <> '' THEN pg_catalog.pg_get_expr(d.adbin, d.adrelid) END AS generated_value,
           pg_catalog.col_description(c.oid, a.attnum) AS description
    FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid
    LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = c.oid AND d.adnum = a.attnum
    WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r','v')
      AND c.relname <> 'schema_migrations' AND a.attnum > 0 AND NOT a.attisdropped
), by_name AS (
    SELECT column_name, count(*) AS table_uses,
           count(DISTINCT nullable) > 1 AS varies_nullable,
           count(DISTINCT (default_value IS NULL, default_value)) > 1 AS varies_default
    FROM fields WHERE kind = 'table' GROUP BY column_name
), links AS (
    -- Preserve grouped references. An optional pair with MATCH FULL cannot be half supplied.
    SELECT k.conrelid, p.src,
           string_agg(pg_catalog.pg_get_constraintdef(k.oid), ' + ' ORDER BY k.conname) AS related_rules
    FROM pg_catalog.pg_constraint k
    CROSS JOIN LATERAL unnest(k.conkey) AS p(src)
    WHERE k.contype IN ('f','c') AND k.connamespace = 'public'::regnamespace
    GROUP BY k.conrelid, p.src
), audit AS (
    SELECT f.*, n.table_uses, n.varies_nullable, n.varies_default, l.related_rules,
           CASE WHEN kind = 'view' THEN 'view'
                WHEN relation_name = 'api_writes' THEN 'internal receipt'
                WHEN generated_value IS NOT NULL THEN 'generated'
                WHEN f.column_name IN ('id','added','added_by','changed','changed_by') THEN 'identity or audit'
                WHEN relation_name = 'api_tokens' AND f.column_name = 'token_hash' THEN 'issuer only'
                WHEN f.column_name = 'deleted' THEN 'withdrawal'
                WHEN default_value IS NOT NULL THEN 'default'
                WHEN nullable THEN 'nullable'
                ELSE 'required' END AS insert_rule,
           CASE WHEN relation_name !~ '^[a-z][a-z0-9]*(_[a-z0-9]+)*$' OR
                     f.column_name !~ '^[a-z][a-z0-9]*(_[a-z0-9]+)*$' THEN 'check spelling'
                WHEN sql_type = 'uuid' AND f.column_name <> 'id' AND f.column_name !~ '_(id|by|to)$'
                     AND NOT (relation_name = 'api_writes' AND f.column_name = 'request_key')
                     THEN 'check reference name'
                WHEN sql_type = 'date' AND f.column_name !~ '_on$' THEN 'date outside _on convention'
                WHEN sql_type = 'timestamp with time zone' AND f.column_name !~ '_at$'
                     AND f.column_name NOT IN ('added','changed','deleted','disabled','expires','revoked','released','closed')
                     THEN 'instant outside _at or lifecycle convention'
           END AS naming_note,
           CASE
             WHEN kind = 'view' THEN NULL
             WHEN relation_name = 'api_writes' AND f.column_name = 'request_hash'
                THEN 'Server fingerprint only. Exclude retry receipts from generic endpoints.'
             WHEN relation_name = 'api_tokens' AND f.column_name = 'token_hash'
                THEN 'Exclude from generic API access, serialization and logs.'
             WHEN relation_name = 'fuel_fills' AND f.column_name IN ('partial','fuel_economy_reset')
                  AND (nullable OR default_value IS DISTINCT FROM 'false')
                THEN 'Expected a required flag with a false default.'
             WHEN relation_name = 'measurements' AND f.column_name IN ('value','unit','qualifier','boolean_value')
                THEN 'Use the metric kind. Numeric readings require a value and unit. Boolean readings require a true or false result alone.'
             WHEN relation_name = 'measurements' AND f.column_name = 'measurement_set_id'
                THEN 'Derive from the enclosing set in the same transaction.'
             WHEN relation_name = 'squawks' AND f.column_name IN ('origin','impact')
                THEN 'Check the default against the report. A dashboard warning may require explicit values.'
             WHEN relation_name = 'site_settings' AND f.column_name IN ('name','time_zone')
                THEN 'Use NULL to inherit. Blank text blocks fallback.'
             WHEN relation_name = 'site_settings' AND f.column_name = 'registration_warning_days'
                THEN 'Keep zero distinct from inheriting the application default.'
             WHEN relation_name = 'squawk_updates' AND f.column_name = 'notes'
                THEN 'The update itself needs meaningful text. SQL accepts whitespace.'
             WHEN relation_name = 'media_attachments' AND f.column_name = 'media_id'
                THEN 'Supply exactly one record target along with the media item.'
             WHEN relation_name = 'work_record_services' AND f.column_name = 'schedule_vehicle_id'
                THEN 'Derive from the work record when linking a schedule.'
             WHEN f.column_name IN ('card_present','expected','cost')
                THEN 'Retain unknown values separately from explicit false or zero.'
           END AS review_note
    FROM fields f
    LEFT JOIN by_name n ON f.kind = 'table' AND n.column_name = f.column_name
    LEFT JOIN links l ON l.conrelid = f.relation_id AND l.src = f.ordinal
)
SELECT relation_name, column_name, sql_type, insert_rule, nullable, default_value, generated_value,
       table_uses, varies_nullable, varies_default, naming_note, review_note, related_rules, description
FROM audit
ORDER BY (review_note IS NOT NULL) DESC,
         (varies_nullable OR varies_default OR naming_note IS NOT NULL) DESC NULLS LAST,
         column_name, relation_name;
