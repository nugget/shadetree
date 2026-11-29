-- Shadetree's prototype schema: the MVP object model in plain tables.
--
-- Foreign keys point at parent rows, NOT NULL marks what every row needs, and
-- JSONB holds the shapes that are still settling. Go validates values, so
-- there are no CHECK constraints or triggers, and writers set updated_at
-- themselves. These tables will change as the API and web UI arrive. Until
-- the first deployment this file may be edited in place; afterwards changes go
-- in new numbered files that keep existing data.

-- A person who signs in, or a service account. Disabled, never deleted.
CREATE TABLE users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL UNIQUE,
    display_name text NOT NULL DEFAULT '',
    is_admin boolean NOT NULL DEFAULT false,
    disabled_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- An API token. Only a hash of the secret is stored; the token is shown once.
-- Any valid token has full access for now.
CREATE TABLE auth_tokens (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users,
    -- The token's public part, used to name it in logs and the CLI.
    public_id text NOT NULL UNIQUE,
    -- SHA-256 of the secret part.
    secret_hash bytea NOT NULL,
    -- What the token is for, such as "laptop" or "backup script".
    name text NOT NULL,
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- A vehicle and the units its odometer and fuel are recorded in.
CREATE TABLE vehicles (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    model_year smallint,
    make text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    vin text NOT NULL DEFAULT '',
    plate text NOT NULL DEFAULT '',
    -- 'mi' or 'km'. Values are never converted between units.
    distance_unit text NOT NULL,
    -- 'us_gal' or 'l'.
    volume_unit text NOT NULL,
    -- When it first went into service; time-based schedules start here.
    in_service_on date,
    -- When and at what odometer you got it, for used vehicles.
    acquired_on date,
    acquired_odometer integer,
    retired_on date,
    -- Anything else worth keeping: oil capacity, tire sizes, paint code.
    details jsonb NOT NULL DEFAULT '{}',
    notes text NOT NULL DEFAULT '',
    -- Where an imported row came from, such as 'lubelogger:vehicles:42'.
    import_source text UNIQUE,
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

-- One fill-up, in its vehicle's units. MPG is computed from these rows, never
-- stored: partial fills accumulate toward the next full fill, and a fill that
-- follows a missed fill starts a new calculation.
CREATE TABLE fuel_logs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    vehicle_id bigint NOT NULL REFERENCES vehicles,
    filled_at timestamptz NOT NULL,
    odometer integer NOT NULL,
    volume numeric(9, 4) NOT NULL,
    unit_price numeric(7, 4),
    cost_cents bigint,
    partial boolean NOT NULL DEFAULT false,
    follows_missed_fill boolean NOT NULL DEFAULT false,
    fuel_grade text NOT NULL DEFAULT '',
    station text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    import_source text UNIQUE,
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE INDEX fuel_logs_vehicle_odometer ON fuel_logs (vehicle_id, odometer);

-- One registration period for a vehicle. Renewing adds a row, so the rows are
-- the vehicle's registration history, and the most recently issued one is
-- current. The jurisdiction sets the expiry, so a renewal is due at the
-- current row's expires_on rather than computed like a maintenance schedule.
-- A vehicle that is never registered, such as a mower, has no rows.
CREATE TABLE registrations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    vehicle_id bigint NOT NULL REFERENCES vehicles,
    -- Where it is registered, as an ISO 3166-2 code such as 'US-TX', or an
    -- ISO 3166-1 alpha-2 code such as 'DE' where registration is national.
    jurisdiction text NOT NULL,
    -- The plate this registration was issued for; vehicles.plate is the one
    -- on the vehicle now.
    plate text NOT NULL DEFAULT '',
    -- The kind of registration, such as 'passenger', 'antique', 'trailer', or
    -- 'non-operation' for a vehicle kept off the road.
    class text NOT NULL DEFAULT '',
    -- When it was issued or renewed. The latest issued registration is the
    -- current one, so every row needs this date.
    issued_on date NOT NULL,
    -- When it lapses. Null means it does not expire, so there is nothing to
    -- renew, as for a vehicle filed as kept off the road.
    expires_on date,
    -- The fees and taxes paid for this period.
    cost_cents bigint,
    -- Anything jurisdiction-specific, such as the county or a sticker number:
    -- {"county": "…", "sticker": "…"}.
    details jsonb NOT NULL DEFAULT '{}',
    notes text NOT NULL DEFAULT '',
    import_source text UNIQUE,
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE INDEX registrations_vehicle ON registrations (vehicle_id, issued_on);

-- A kind of job: "Oil change", "Brake pad service". The parts and tools here
-- are the defaults for any vehicle.
CREATE TABLE job_types (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    -- [{"part_number": "…", "description": "…", "quantity": "1", "unit": "each"}]
    parts jsonb NOT NULL DEFAULT '[]',
    -- [{"name": "Torque wrench", "spec": "20–100 N·m"}]
    tools jsonb NOT NULL DEFAULT '[]',
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

-- This job on this vehicle: its schedule, parts, tools and notes. The factory
-- rule and your override sit side by side, so nothing is lost; every change
-- also writes an event with its note.
CREATE TABLE vehicle_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    vehicle_id bigint NOT NULL REFERENCES vehicles,
    job_type_id bigint NOT NULL REFERENCES job_types,
    -- What the manual says: {"every_distance": 10000, "every_months": 12}.
    -- Also first-at ("first_distance"), one-time, wear limits
    -- ({"wear": {"limit_mm": 3, "positions": ["front_left", …]}}), and a lead
    -- time before the registration expires ({"before_registration_days": 90}).
    factory_rule jsonb NOT NULL DEFAULT '{}',
    -- Your override, same shape. Null means follow the factory rule.
    rule jsonb,
    -- Why you overrode it, such as "track use".
    rule_note text NOT NULL DEFAULT '',
    -- Switched off for this vehicle; the reason goes in notes.
    disabled boolean NOT NULL DEFAULT false,
    -- This vehicle's parts and tools, added to the job type's defaults.
    parts jsonb NOT NULL DEFAULT '[]',
    tools jsonb NOT NULL DEFAULT '[]',
    notes text NOT NULL DEFAULT '',
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    UNIQUE (vehicle_id, job_type_id)
);

-- A named set of jobs, such as "10k service" or "30k service". A vehicle_id
-- limits it to one vehicle; otherwise it is garage-wide.
CREATE TABLE worklists (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    vehicle_id bigint REFERENCES vehicles,
    -- The job types in this worklist, in order.
    job_type_ids bigint[] NOT NULL DEFAULT '{}',
    notes text NOT NULL DEFAULT '',
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

-- A visit to the shop or the driveway. "I'm doing an oil change" starts as a
-- planned record; marking it done is what resets the schedules it covers.
-- Work known only secondhand, such as a previous owner's receipts, is kind
-- 'baseline'; imported history keeps its own kind.
CREATE TABLE work_records (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    vehicle_id bigint NOT NULL REFERENCES vehicles,
    -- 'planned', 'in_progress' or 'done'.
    status text NOT NULL DEFAULT 'done',
    -- 'service', 'repair', 'upgrade', 'inspection', 'expense' or 'baseline'.
    kind text NOT NULL DEFAULT 'service',
    -- Empty while planned.
    occurred_on date,
    odometer integer,
    description text NOT NULL DEFAULT '',
    vendor text NOT NULL DEFAULT '',
    -- The total. Lines are detail and need not add up to it.
    cost_cents bigint,
    notes text NOT NULL DEFAULT '',
    import_source text UNIQUE,
    created_by bigint REFERENCES users,
    updated_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE INDEX work_records_vehicle ON work_records (vehicle_id, occurred_on);

-- What a work record used or charged: parts, labor, fees.
CREATE TABLE work_record_lines (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    work_record_id bigint NOT NULL REFERENCES work_records ON DELETE CASCADE,
    -- 'part', 'labor', 'fee' or 'other'.
    kind text NOT NULL DEFAULT 'part',
    description text NOT NULL DEFAULT '',
    part_number text NOT NULL DEFAULT '',
    quantity numeric(10, 3),
    unit text,
    cost_cents bigint
);

-- The jobs a work record covers. A job's schedule restarts from its latest
-- row, by date and then odometer, whose outcome is 'done' on a work record
-- that is done and not deleted. A skipped job stays due, and jobs on planned
-- or in-progress records don't count yet.
CREATE TABLE work_record_jobs (
    work_record_id bigint NOT NULL REFERENCES work_records ON DELETE CASCADE,
    vehicle_job_id bigint NOT NULL REFERENCES vehicle_jobs,
    -- 'done' or 'skipped'.
    outcome text NOT NULL DEFAULT 'done',
    -- Why it was skipped, or anything worth remembering.
    note text NOT NULL DEFAULT '',
    -- Readings taken during the job: {"front_left_mm": 4.8, "front_right_mm": 6.1}.
    measurements jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (work_record_id, vehicle_job_id)
);

-- A file or a link attached to anything: a vehicle, a job type, a vehicle
-- job, a work record, a fill or a registration. Files live on the data volume
-- under their SHA-256.
CREATE TABLE attachments (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- The table the attachment belongs to, such as 'vehicle_jobs'.
    owner_type text NOT NULL,
    owner_id bigint NOT NULL,
    file_sha256 text,
    content_type text,
    byte_size bigint,
    url text,
    title text NOT NULL DEFAULT '',
    created_by bigint REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE INDEX attachments_owner ON attachments (owner_type, owner_id);

-- Who changed what, when and why. Overrides, switching a job off, and
-- anything else worth a history write an event; nothing updates or deletes
-- them.
CREATE TABLE events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at timestamptz NOT NULL DEFAULT now(),
    user_id bigint REFERENCES users,
    -- The table and row the event is about.
    entity_type text NOT NULL,
    entity_id bigint NOT NULL,
    -- What happened, such as 'rule_overridden' or 'job_disabled'.
    action text NOT NULL,
    note text NOT NULL DEFAULT '',
    -- The values before and after: {"before": {…}, "after": {…}}.
    data jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX events_entity ON events (entity_type, entity_id, at);
