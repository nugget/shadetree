-- M1: vehicles and their fuel fill-ups. Until the first deployment this file
-- may be edited in place; afterwards changes go in new numbered files.

-- Keeps updated_at current on every UPDATE, whichever code path writes.
CREATE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

-- A vehicle records the units its odometer and fuel volumes are entered in.
-- Values are never converted between unit systems.
CREATE TABLE vehicles (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (name ~ '\S'),
    model_year smallint CHECK (model_year BETWEEN 1886 AND 2100),
    make text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    vin text NOT NULL DEFAULT '',
    plate text NOT NULL DEFAULT '',
    distance_unit text NOT NULL CHECK (distance_unit IN ('mi', 'km')),
    volume_unit text NOT NULL CHECK (volume_unit IN ('us_gal', 'l')),
    import_source text UNIQUE CHECK (import_source ~ '\S'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

CREATE TRIGGER vehicles_set_updated_at BEFORE UPDATE ON vehicles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- One fill-up, in its vehicle's units. MPG is computed from these rows, never
-- stored: partial fills accumulate toward the next full fill, and a fill that
-- follows a missed fill starts a new calculation.
CREATE TABLE fuel_logs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    vehicle_id bigint NOT NULL REFERENCES vehicles (id),
    filled_at timestamptz NOT NULL,
    odometer integer NOT NULL CHECK (odometer >= 0),
    -- numeric accepts 'NaN', which compares greater than every number.
    volume numeric(9, 4) NOT NULL CHECK (volume > 0 AND volume <> 'NaN'),
    unit_price numeric(7, 4) CHECK (unit_price >= 0 AND unit_price <> 'NaN'),
    cost_cents bigint CHECK (cost_cents >= 0),
    partial boolean NOT NULL DEFAULT false,
    follows_missed_fill boolean NOT NULL DEFAULT false,
    fuel_grade text NOT NULL DEFAULT '',
    station text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    import_source text UNIQUE CHECK (import_source ~ '\S'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

CREATE INDEX fuel_logs_vehicle_odometer ON fuel_logs (vehicle_id, odometer)
    WHERE deleted_at IS NULL;

CREATE TRIGGER fuel_logs_set_updated_at BEFORE UPDATE ON fuel_logs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
