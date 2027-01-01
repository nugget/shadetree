-- Run in pgAdmin against the rewrite database. One row per public table or view column.
-- This reads the catalog only. Differences in nullability or defaults can be deliberate.
-- The type conventions below describe the current rewrite. Change them only by design.
-- For a narrower review, filter the final SELECT by relation_name, column_name or family.
WITH fields AS (
    SELECT c.oid AS relation_id, a.attnum AS ordinal,
           CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view' END AS kind,
           c.relname::text AS relation_name, a.attname::text AS column_name,
           pg_catalog.format_type(a.atttypid, a.atttypmod) AS sql_type,
           a.attnotnull AS declared_not_null,
           CASE WHEN a.attgenerated = '' THEN pg_catalog.pg_get_expr(d.adbin, d.adrelid) END AS default_value,
           CASE WHEN a.attgenerated <> '' THEN pg_catalog.pg_get_expr(d.adbin, d.adrelid) END AS generated_value,
           pg_catalog.col_description(c.oid, a.attnum) AS description
    FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid
    LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = c.oid AND d.adnum = a.attnum
    WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r','v')
      AND c.relname <> 'schema_migrations' AND a.attnum > 0 AND NOT a.attisdropped
), by_name AS (
    SELECT column_name, count(*) AS occurrences, count(DISTINCT sql_type) AS types,
           count(DISTINCT declared_not_null) FILTER (WHERE kind = 'table') AS null_rules,
           count(DISTINCT (default_value IS NULL, default_value)) FILTER (WHERE kind = 'table') AS default_rules
    FROM fields GROUP BY column_name
), references_by_field AS (
    SELECT k.conrelid, p.src,
           string_agg(DISTINCT t.relname || '.' || b.attname, ', ') AS references_to,
           bool_or((a.atttypid, a.atttypmod) IS DISTINCT FROM (b.atttypid, b.atttypmod)) AS fk_mismatch
    FROM pg_catalog.pg_constraint k
    CROSS JOIN LATERAL unnest(k.conkey, k.confkey) AS p(src, dst)
    JOIN pg_catalog.pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = p.src
    JOIN pg_catalog.pg_attribute b ON b.attrelid = k.confrelid AND b.attnum = p.dst
    JOIN pg_catalog.pg_class t ON t.oid = k.confrelid
    WHERE k.contype = 'f'
    GROUP BY k.conrelid, p.src
), inventory AS (
    SELECT f.*, n.occurrences, n.types, n.null_rules, n.default_rules,
           r.references_to, r.fk_mismatch,
           CASE
             WHEN column_name IN ('cost','amount') THEN 'Transaction amount'
             WHEN column_name IN ('reading','review_odometer','first_distance','interval_distance') THEN 'Odometer or service distance'
             WHEN column_name IN ('unit_price','distance_km','known_km','known_miles') THEN 'Calculated result'
             WHEN column_name = 'volume' THEN 'Fuel volume'
             WHEN column_name IN ('latitude','longitude') THEN 'Coordinates'
             WHEN column_name IN ('location_accuracy_m','elevation_m') THEN 'Location in metres'
             WHEN column_name = 'temperature_c' THEN 'Temperature'
             WHEN relation_name = 'measurements' AND column_name = 'value' THEN 'Measured quantity'
             WHEN relation_name = 'wheels' AND column_name IN ('diameter_in','width_in','offset_mm') THEN 'Measured quantity'
             WHEN relation_name = 'tires' AND column_name = 'starting_distance' THEN 'Measured quantity'
             WHEN relation_name = 'vehicles' AND column_name IN ('front_tire_pressure','rear_tire_pressure') THEN 'Measured quantity'
             WHEN column_name IN ('filled_on','filled_at','observed','observed_on','observed_at','performed_on','performed_at','occurred_on','occurred_at','time_zone') THEN 'Dates and observation times'
             WHEN column_name IN ('added','changed','deleted','added_by','changed_by','disabled','expires','revoked') THEN 'Lifecycle'
             WHEN sql_type = 'date' THEN 'Calendar date'
             WHEN sql_type = 'timestamp with time zone' THEN 'Instant'
             WHEN sql_type = 'uuid' THEN 'Identity or reference'
             WHEN sql_type = 'boolean' THEN 'Flag'
             WHEN sql_type IN ('smallint','integer','bigint') THEN 'Whole number'
             WHEN sql_type = 'text' THEN 'Text'
             WHEN sql_type = 'bytea' THEN 'Binary'
             ELSE sql_type
           END AS family
    FROM fields f JOIN by_name n USING (column_name)
    LEFT JOIN references_by_field r ON r.conrelid = f.relation_id AND r.src = f.ordinal
),
conventions AS (
    SELECT inventory.*,
           CASE
             WHEN family IN ('Transaction amount','Odometer or service distance') THEN 'numeric(14,4)'
             WHEN column_name = 'distance_km' THEN 'numeric(21,10)'
             WHEN column_name IN ('known_miles','known_km','unit_price') THEN 'numeric(18,4)'
             WHEN family = 'Measured quantity' THEN 'numeric'
             WHEN family = 'Coordinates' THEN 'numeric(9,6)'
             WHEN family = 'Location in metres' THEN 'numeric(8,2)'
             WHEN family = 'Temperature' THEN 'numeric(5,2)'
             WHEN family = 'Fuel volume' THEN 'numeric(9,4)'
             WHEN relation_name = 'api_writes' AND column_name = 'request_key' THEN 'uuid'
             WHEN column_name IN ('id','added_by','changed_by','reported_by','assigned_to','released_by','closed_by')
               OR right(column_name,3) = '_id' THEN 'uuid'
             WHEN column_name IN ('added','changed','deleted','disabled','expires','revoked','released','closed','observed')
               OR right(column_name,3) = '_at' THEN 'timestamp with time zone'
             WHEN right(column_name,3) = '_on' OR column_name IN ('scheduled_for','renew_by') THEN 'date'
             WHEN column_name IN ('expected','card_present','partial','fuel_economy_reset','enabled','boolean_value') THEN 'boolean'
             WHEN column_name IN ('token_hash','request_hash') THEN 'bytea'
             WHEN column_name IN ('unit','currency','time_zone','role','payment_wallet','payment_source','result_kind')
               OR right(column_name,5) = '_unit' THEN 'text'
           END AS expected_type
    FROM inventory
), reviewed AS (
    SELECT i.*,
           CASE
             WHEN fk_mismatch THEN 'Foreign key type differs from target'
             WHEN expected_type IS NOT NULL AND sql_type <> expected_type THEN 'Type differs from family convention'
             WHEN types > 1 THEN 'Same column name has multiple SQL types'
             WHEN kind = 'table' AND sql_type = 'uuid' AND column_name <> 'id' AND references_to IS NULL
               -- The caller supplies the request key. The endpoint determines the result table.
               AND NOT (relation_name = 'api_writes' AND column_name IN ('request_key','result_id'))
               THEN 'UUID has no foreign key'
             WHEN sql_type IN ('real','double precision') THEN 'Review floating-point storage'
             WHEN family = 'Measured quantity' THEN 'Variable scale by design. Preserve exact input in API'
             WHEN sql_type = 'numeric' AND kind = 'table' THEN 'No specified precision or scale'
             WHEN sql_type = 'numeric' THEN 'Specify result precision in API'
             WHEN column_name = 'observed' THEN 'Review date-only history'
             WHEN kind = 'table' AND column_name IN ('filled_at','observed_at','performed_at','occurred_at')
               AND (declared_not_null OR NOT EXISTS (
                   SELECT FROM fields dt WHERE dt.relation_id = i.relation_id
                   AND dt.column_name = left(i.column_name,-3) || '_on' AND dt.sql_type = 'date'
                   AND dt.declared_not_null = (i.relation_name <> 'squawks')))
               THEN 'Review local day and optional instant'
             WHEN kind = 'table' AND column_name IN ('filled_at','observed_at','performed_at','occurred_at')
               AND NOT EXISTS (SELECT FROM fields z WHERE z.relation_id = i.relation_id AND z.column_name = 'time_zone')
               THEN 'No original time zone on this record'
           END AS review
    FROM conventions i
)
SELECT review, family, relation_name, column_name, sql_type, kind,
       CASE WHEN kind='view' THEN 'infer from expression'
            WHEN declared_not_null THEN 'required' ELSE 'nullable' END AS nullability,
       default_value, generated_value, references_to, occurrences AS same_name_count,
       types AS same_name_type_count, null_rules > 1 AS table_null_rules_vary,
       default_rules > 1 AS table_defaults_vary, expected_type, description
FROM reviewed
ORDER BY review NULLS LAST, family, column_name, relation_name;
