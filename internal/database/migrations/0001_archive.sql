-- Install into a new database. The runner has already checked and locked
-- its migration history. Reject an unversioned application schema too.
SET LOCAL search_path = pg_catalog;

DO $baseline$
BEGIN
    IF EXISTS (
        SELECT FROM pg_class
        WHERE relnamespace = 'public'::regnamespace
          AND relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
          AND relname <> 'schema_migrations'
    ) THEN
        RAISE EXCEPTION 'Shadetree requires a fresh public schema';
    END IF;
END
$baseline$;

CREATE FUNCTION public.stamp_record() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog'
    AS $$
DECLARE
    actor uuid := nullif(current_setting('shadetree.user_id',true),'')::uuid;
BEGIN
    -- A trusted API supplies the authenticated user for this transaction only.
    -- The table owner can bootstrap the first user and enter unattributed history.
    IF actor IS NULL THEN
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid=TG_RELID AND relowner=current_user::regrole) THEN
            RAISE EXCEPTION 'An authenticated Shadetree user is required for this write' USING ERRCODE='42501';
        END IF;
    ELSIF NOT EXISTS (SELECT FROM public.users u WHERE u.id=actor AND u.disabled IS NULL) THEN
        RAISE EXCEPTION 'An active Shadetree user is required for this write' USING ERRCODE='42501';
    END IF;

    IF TG_TABLE_NAME NOT IN ('users','site_settings','api_tokens') THEN
        IF NEW.deleted IS NOT NULL THEN
            IF TG_OP='UPDATE' AND OLD.deleted IS NOT NULL THEN
                NEW.deleted := OLD.deleted;
            ELSE
                NEW.deleted := CURRENT_TIMESTAMP;
            END IF;
        END IF;
    END IF;

    IF TG_OP='INSERT' THEN
        NEW.added := CURRENT_TIMESTAMP;
        NEW.added_by := actor;
    ELSE
        NEW.added := OLD.added;
        NEW.added_by := OLD.added_by;
        NEW.changed := OLD.changed;
        NEW.changed_by := OLD.changed_by;
        -- Generated media fields are computed after BEFORE triggers.
        IF TG_TABLE_NAME='media' THEN
            IF ROW(NEW.id,NEW.content_type,NEW.original_filename,NEW.source,NEW.source_reference,NEW.deleted,NEW.content)
                IS NOT DISTINCT FROM
               ROW(OLD.id,OLD.content_type,OLD.original_filename,OLD.source,OLD.source_reference,OLD.deleted,OLD.content)
            THEN RETURN NEW; END IF;
        ELSIF NEW IS NOT DISTINCT FROM OLD THEN
            RETURN NEW;
        END IF;
    END IF;
    NEW.changed := CURRENT_TIMESTAMP;
    NEW.changed_by := actor;
    RETURN NEW;
END;
$$;

COMMENT ON FUNCTION public.stamp_record() IS 'Stamp creator, latest editor and transaction times atomically. Pass the authenticated user with set_config(''shadetree.user_id'', user_uuid::text, true) inside the write transaction. The API authenticates this assertion. Database clients can set custom settings. Only the owner may omit it for bootstrap or administration. Soft deletion and restoration count as edits. No-op updates preserve attribution.';

-- Accounts and write attribution

CREATE TABLE public.users (
    id uuid DEFAULT uuidv7() NOT NULL,
    username text NOT NULL,
    display_name text DEFAULT ''::text NOT NULL,
    is_admin boolean DEFAULT false NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    disabled timestamp with time zone,
    preferences jsonb DEFAULT '{}'::jsonb NOT NULL,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT users_pkey PRIMARY KEY (id),
    CONSTRAINT users_username_key UNIQUE (username)
);

CREATE TRIGGER users_stamp_record BEFORE INSERT OR UPDATE ON public.users FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.users IS 'Local site accounts. A technician uses the same identity for every job, even after a name change.';
COMMENT ON COLUMN public.users.username IS 'Unique login name. Disabled accounts retain their usernames.';
COMMENT ON COLUMN public.users.display_name IS 'Name shown on work records. Use the username when this is empty.';
COMMENT ON COLUMN public.users.disabled IS 'When access was withdrawn. Keep the account for attribution on earlier records.';
COMMENT ON COLUMN public.users.preferences IS 'Personal JSON object. Optional temperature_unit (C or F), distance_unit (mi or km) and fuel_economy_unit (mpg_us, mpg_imperial, l_per_100_km or km_per_l) control display. Optional time_zone overrides the site for personal display. Optional default_currency is an ISO 4217 entry suggestion only. Keep unknown transaction currencies null. Optional payment_presets is an ordered array of objects with name and optional payment_source, payment_wallet and card_present. Copy known values only on selection. Omit account numbers and credentials.';
COMMENT ON COLUMN public.users.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.users.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.site_settings (
    id uuid DEFAULT uuidv7() NOT NULL,
    name text,
    time_zone text,
    registration_warning_days integer,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT site_settings_pkey PRIMARY KEY (id)
);

CREATE UNIQUE INDEX site_settings_singleton ON public.site_settings USING btree ((true));
CREATE TRIGGER site_settings_stamp_record BEFORE INSERT OR UPDATE ON public.site_settings FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.site_settings IS 'One configuration record for the installation, shared across physical garages. Null settings inherit application defaults. Personal display choices and entry suggestions belong in users.preferences.';
COMMENT ON COLUMN public.site_settings.name IS 'Display name for the installation.';
COMMENT ON COLUMN public.site_settings.time_zone IS 'Default IANA time zone for the installation. Preserve the original time zone and local date on each observation.';
COMMENT ON COLUMN public.site_settings.registration_warning_days IS 'Default number of calendar days before renew_by to start a registration warning. An explicit remind_on takes priority. Zero means the expiration day.';
COMMENT ON COLUMN public.site_settings.changed IS 'PostgreSQL records the transaction time of the last actual change.';
COMMENT ON COLUMN public.site_settings.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.site_settings.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.api_tokens (
    id uuid DEFAULT uuidv7() NOT NULL,
    user_id uuid NOT NULL,
    name text NOT NULL,
    token_hash bytea NOT NULL,
    expires timestamp with time zone,
    revoked timestamp with time zone,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT api_tokens_pkey PRIMARY KEY (id),
    CONSTRAINT api_tokens_token_hash_key UNIQUE (token_hash)
);

CREATE INDEX api_tokens_user_idx ON public.api_tokens USING btree (user_id);
CREATE TRIGGER api_tokens_stamp_record BEFORE INSERT OR UPDATE ON public.api_tokens FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.api_tokens IS 'Named API credentials. Resolve the active owner and current permissions on each request. Keep revoked rows. Exclude credentials from generic record endpoints.';
COMMENT ON COLUMN public.api_tokens.user_id IS 'Account whose authority this credential carries. Attribute garage writes to this user. The issuer may be a different user.';
COMMENT ON COLUMN public.api_tokens.name IS 'Human-readable label for managing this credential. Use the ID to revoke an individual token.';
COMMENT ON COLUMN public.api_tokens.token_hash IS 'Unique digest of a high-entropy random bearer token. Reveal the secret once at issuance. Never store the secret or include the digest in API output or logs.';
COMMENT ON COLUMN public.api_tokens.expires IS 'First instant at which authentication fails. Null means no scheduled expiration.';
COMMENT ON COLUMN public.api_tokens.revoked IS 'When access was permanently withdrawn. Keep the first revocation time and issue a new token to restore access.';
COMMENT ON COLUMN public.api_tokens.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.api_tokens.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.api_writes (
    user_id uuid NOT NULL,
    request_key uuid NOT NULL,
    request_hash bytea NOT NULL,
    result_id uuid DEFAULT uuidv7() NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    CONSTRAINT api_writes_pkey PRIMARY KEY (user_id, request_key)
);

COMMENT ON TABLE public.api_writes IS 'Retry receipts. Insert and read through the API transaction only. Keep a receipt across later edits and withdrawals.';
COMMENT ON COLUMN public.api_writes.user_id IS 'Authenticated account that submitted the operation. Scope retries to this account across credential changes.';
COMMENT ON COLUMN public.api_writes.request_key IS 'Client-generated UUID for one logical create request. Reuse on retries and generate a fresh key for a new submission.';
COMMENT ON COLUMN public.api_writes.request_hash IS 'Server fingerprint of the versioned operation, target, inputs and ordered file digests. Exclude credentials.';
COMMENT ON COLUMN public.api_writes.result_id IS 'Reserved UUID for the created record. Return this ID on an identical retry, even if the record has since changed.';
COMMENT ON COLUMN public.api_writes.added IS 'Transaction timestamp of the original successful write. Retries leave the receipt unchanged.';

-- Vehicles and operating history

CREATE TABLE public.vehicles (
    id uuid DEFAULT uuidv7() NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    display_name text NOT NULL,
    vehicle_type text,
    make text,
    model text,
    "trim" text,
    model_year smallint,
    vin text,
    manufacturer_serial text,
    first_in_service_on date,
    notes text DEFAULT ''::text NOT NULL,
    acquired_on date,
    odometer_in_id uuid,
    retired_on date,
    odometer_out_id uuid,
    plate text,
    odometer_unit text,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT vehicles_pkey PRIMARY KEY (id)
);

CREATE TRIGGER vehicles_stamp_record BEFORE INSERT OR UPDATE ON public.vehicles FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.vehicles IS 'Stable identity and current profile for one physical vehicle.';
COMMENT ON COLUMN public.vehicles.deleted IS 'Withdrawal hides vehicle history from ordinary reports. Retain related records and their individual withdrawal states. Restoring the vehicle does not release restrictions or restore separately withdrawn records.';
COMMENT ON COLUMN public.vehicles.first_in_service_on IS 'First day the vehicle entered service, which can precede its acquisition by this garage.';
COMMENT ON COLUMN public.vehicles.acquired_on IS 'Date this vehicle joined the garage. Leave null when unknown.';
COMMENT ON COLUMN public.vehicles.odometer_in_id IS 'Reading for this vehicle at acquisition, when recorded. Preserve its original meter unit.';
COMMENT ON COLUMN public.vehicles.retired_on IS 'Date this vehicle left the active fleet. Preserve its history and reserve deleted for a withdrawn record.';
COMMENT ON COLUMN public.vehicles.odometer_out_id IS 'Reading for this vehicle at retirement, when recorded. Do not substitute the latest available reading.';
COMMENT ON COLUMN public.vehicles.plate IS 'Plate currently displayed, when known. A change here leaves earlier registration documents intact.';
COMMENT ON COLUMN public.vehicles.odometer_unit IS 'Expected odometer unit for new entries, mi or km. Leave null when unknown. Changes preserve prior readings and the units specified by maintenance schedules.';
COMMENT ON COLUMN public.vehicles.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.vehicles.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.odometer_readings (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    observed_on date CONSTRAINT odometer_readings_observed_not_null NOT NULL,
    reading numeric(14,4) NOT NULL,
    unit text NOT NULL,
    added_by uuid,
    changed_by uuid,
    observed_at timestamp with time zone,
    time_zone text,
    CONSTRAINT odometer_readings_pkey PRIMARY KEY (id),
    CONSTRAINT odometer_readings_vehicle_id_id_key UNIQUE (vehicle_id, id)
);

CREATE INDEX odometer_readings_vehicle_observed_idx ON public.odometer_readings USING btree (vehicle_id, observed_on DESC, observed_at DESC NULLS LAST, id DESC) WHERE (deleted IS NULL);
CREATE TRIGGER odometer_readings_stamp_record BEFORE INSERT OR UPDATE ON public.odometer_readings FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.odometer_readings IS 'One observation of a vehicle meter, recorded in the original unit.';
COMMENT ON COLUMN public.odometer_readings.observed_on IS 'Local calendar date on which the meter was read. Keep this day in history regardless of the viewing time zone.';
COMMENT ON COLUMN public.odometer_readings.unit IS 'Unit shown on the instrument at this observation. Preserve it independently of the expected vehicle unit and personal display preferences.';
COMMENT ON COLUMN public.odometer_readings.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.odometer_readings.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';
COMMENT ON COLUMN public.odometer_readings.observed_at IS 'Exact instant when known. Null for date-only evidence. A real midnight is an explicit instant.';
COMMENT ON COLUMN public.odometer_readings.time_zone IS 'Original IANA time zone when known, otherwise the recorded UTC offset as +HH:MM or -HH:MM. Leave null if unavailable. Interpret numeric offsets as ISO offsets. Never infer the source zone from the viewer.';

CREATE TABLE public.fuel_fills (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    odometer_reading_id uuid,
    filled_on date NOT NULL,
    filled_at timestamp with time zone,
    volume numeric(9,4) NOT NULL,
    volume_unit text NOT NULL,
    cost numeric(14,4),
    currency text,
    partial boolean DEFAULT false NOT NULL,
    fuel_economy_reset boolean DEFAULT false NOT NULL,
    fuel_grade text,
    station text,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    latitude numeric(9,6),
    longitude numeric(9,6),
    location_accuracy_m numeric(8,2),
    location_source text,
    time_zone text,
    temperature_c numeric(5,2),
    elevation_m numeric(8,2),
    brand text,
    payment_source text,
    payment_wallet text,
    card_present boolean,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT fuel_fills_odometer_reading_id_key UNIQUE (odometer_reading_id),
    CONSTRAINT fuel_fills_pkey PRIMARY KEY (id)
);

CREATE INDEX fuel_fills_vehicle_date_idx ON public.fuel_fills USING btree (vehicle_id, filled_on DESC, id DESC) WHERE (deleted IS NULL);
CREATE TRIGGER fuel_fills_stamp_record BEFORE INSERT OR UPDATE ON public.fuel_fills FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON COLUMN public.fuel_fills.odometer_reading_id IS 'The reading taken at this fill. A null value means the source gives no reading.';
COMMENT ON COLUMN public.fuel_fills.filled_on IS 'Local calendar date of the fill. Use this day for event overlap even when the viewer is elsewhere.';
COMMENT ON COLUMN public.fuel_fills.filled_at IS 'Exact fill time when known. filled_on is the local calendar day of the fill.';
COMMENT ON COLUMN public.fuel_fills.volume_unit IS 'Unit in which fuel was dispensed for this transaction. Preserve the pump or receipt unit across changes in vehicle, user or location.';
COMMENT ON COLUMN public.fuel_fills.cost IS 'Original transaction total in major units of the recorded currency. Preserve any fractional amount and leave an unknown total null. No exchange rate is applied.';
COMMENT ON COLUMN public.fuel_fills.currency IS 'Uppercase three-letter ISO 4217 code for the original transaction currency, including historical codes. Leave null when unknown. Writers should validate codes against current and historical ISO lists.';
COMMENT ON COLUMN public.fuel_fills.partial IS 'True when the tank was left partly filled. Include this volume in the interval ending at the next full fill if the baseline remains valid. A partial fill cannot establish a baseline.';
COMMENT ON COLUMN public.fuel_fills.fuel_economy_reset IS 'Discard the previous fuel economy baseline and accumulated volume before this fill. A full fill establishes a new baseline immediately. A partial fill leaves the baseline unset until the next full fill. A reset does not imply a particular cause.';
COMMENT ON COLUMN public.fuel_fills.station IS 'Station name recorded at the time of the fill. Preserve it when grouping visits or when a station changes names.';
COMMENT ON COLUMN public.fuel_fills.latitude IS 'Latitude of this fill in WGS 84 decimal degrees, positive north. Record both coordinates together and leave both null if unknown.';
COMMENT ON COLUMN public.fuel_fills.longitude IS 'Longitude of this fill in WGS 84 decimal degrees, positive east. Preserve the observed point when grouping visits.';
COMMENT ON COLUMN public.fuel_fills.location_accuracy_m IS 'Reported horizontal uncertainty radius in meters. Leave null if the source gives no accuracy.';
COMMENT ON COLUMN public.fuel_fills.location_source IS 'Source of the coordinates, such as device, photo, manual or import. Leave null if unknown.';
COMMENT ON COLUMN public.fuel_fills.time_zone IS 'Original IANA time zone when known, otherwise the recorded UTC offset as +HH:MM or -HH:MM. Leave null if unavailable. Interpret numeric offsets as ISO offsets. Never infer the source zone from the viewer.';
COMMENT ON COLUMN public.fuel_fills.temperature_c IS 'Ambient air temperature at the time and place of the fill, in degrees Celsius. Leave null if unknown.';
COMMENT ON COLUMN public.fuel_fills.elevation_m IS 'Elevation at the fill in meters above sea level. Negative values indicate locations below sea level.';
COMMENT ON COLUMN public.fuel_fills.brand IS 'Fuel brand observed at this fill, when known. A later change in branding leaves this observation intact.';
COMMENT ON COLUMN public.fuel_fills.payment_source IS 'Label for the account or tender used, such as a card nickname or cash. Preserve the recorded label when presets change. Omit account numbers.';
COMMENT ON COLUMN public.fuel_fills.payment_wallet IS 'Digital wallet used, such as Apple Pay or Google Pay, when known. A contactless payment alone does not identify a wallet.';
COMMENT ON COLUMN public.fuel_fills.card_present IS 'True for a known card-present transaction, false for a known card-not-present transaction. Leave null when unknown or inapplicable. A wallet alone does not establish card presence.';
COMMENT ON COLUMN public.fuel_fills.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.fuel_fills.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.registrations (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    jurisdiction text,
    registration_class text,
    plate text,
    issued_on date,
    starts_on date,
    expires_on date,
    remind_on date,
    cost numeric(14,4),
    currency text,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    payment_source text,
    payment_wallet text,
    card_present boolean,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT registrations_pkey PRIMARY KEY (id)
);

CREATE INDEX registrations_vehicle_date_idx ON public.registrations USING btree (vehicle_id, starts_on DESC, id DESC) WHERE (deleted IS NULL);
CREATE TRIGGER registrations_stamp_record BEFORE INSERT OR UPDATE ON public.registrations FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.registrations IS 'One confirmed registration term per row. Add a row for each completed renewal. A notice can document the existing term, but its proposed extension requires confirmation.';
COMMENT ON COLUMN public.registrations.jurisdiction IS 'Issuing jurisdiction. Use a country or subdivision code when known.';
COMMENT ON COLUMN public.registrations.plate IS 'Plate recorded for this term. Leave null when the source omits it, even if the current plate is known.';
COMMENT ON COLUMN public.registrations.issued_on IS 'Date the registration was issued, which may precede the start of a renewal by months.';
COMMENT ON COLUMN public.registrations.starts_on IS 'First effective day. Leave null if only the expiration is known.';
COMMENT ON COLUMN public.registrations.expires_on IS 'Last day of this registration, inclusive. This date drives renewal reminders for both windshield and plate stickers. Leave it null if unknown.';
COMMENT ON COLUMN public.registrations.remind_on IS 'Optional date to start prompting for renewal of this term. Leave null to use a caller-selected lead time.';
COMMENT ON COLUMN public.registrations.cost IS 'Total paid in major units of the original currency. Leave null for an unknown cost.';
COMMENT ON COLUMN public.registrations.currency IS 'Uppercase ISO 4217 code of the original transaction currency, when known.';
COMMENT ON COLUMN public.registrations.payment_source IS 'Label for the account or tender used, such as a card nickname or cash. Preserve the recorded label when presets change. Omit account numbers.';
COMMENT ON COLUMN public.registrations.payment_wallet IS 'Digital wallet used, such as Apple Pay or Google Pay, when known. A contactless payment alone does not identify a wallet.';
COMMENT ON COLUMN public.registrations.card_present IS 'True for a known card-present transaction, false for a known card-not-present transaction. Leave null when unknown or inapplicable. A wallet alone does not establish card presence.';
COMMENT ON COLUMN public.registrations.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.registrations.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.events (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    planned_start_on date,
    planned_finish_on date,
    started_on date,
    finished_on date,
    odometer_in_id uuid,
    odometer_out_id uuid,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT events_pkey PRIMARY KEY (id),
    CONSTRAINT events_vehicle_id_id_key UNIQUE (vehicle_id, id)
);

CREATE INDEX events_vehicle_started_idx ON public.events USING btree (vehicle_id, started_on) WHERE (deleted IS NULL);
CREATE TRIGGER events_stamp_record BEFORE INSERT OR UPDATE ON public.events FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.events IS 'A planned or historical activity for one vehicle. Keep plans separate from actual dates. Filing, rescheduling, finishing or withdrawing an event does not create or close work requests.';
COMMENT ON COLUMN public.events.kind IS 'Activity such as road_trip or track_day.';
COMMENT ON COLUMN public.events.planned_start_on IS 'Expected first day. Retain the plan when recording the actual start.';
COMMENT ON COLUMN public.events.planned_finish_on IS 'Expected last day, when known. This may be the same day as the planned start.';
COMMENT ON COLUMN public.events.started_on IS 'Actual first local calendar day. Use actual dates for timeline overlap, never substitute planned dates.';
COMMENT ON COLUMN public.events.finished_on IS 'Actual last local calendar day, inclusive. A single-day event can start and finish on the same date.';
COMMENT ON COLUMN public.events.odometer_in_id IS 'Vehicle reading at the start, when recorded.';
COMMENT ON COLUMN public.events.odometer_out_id IS 'Vehicle reading at the finish, when recorded.';
COMMENT ON COLUMN public.events.changed IS 'PostgreSQL records the transaction time of the last actual change.';
COMMENT ON COLUMN public.events.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.events.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.logbook_entries (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    occurred_on date NOT NULL,
    occurred_at timestamp with time zone,
    time_zone text,
    odometer_reading_id uuid,
    event_id uuid,
    author_id uuid,
    title text,
    body text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT logbook_entries_pkey PRIMARY KEY (id)
);

CREATE INDEX logbook_entries_event_idx ON public.logbook_entries USING btree (event_id) WHERE ((event_id IS NOT NULL) AND (deleted IS NULL));
CREATE INDEX logbook_entries_vehicle_date_idx ON public.logbook_entries USING btree (vehicle_id, occurred_on DESC, occurred_at DESC NULLS LAST, id DESC) WHERE (deleted IS NULL);
CREATE TRIGGER logbook_entries_stamp_record BEFORE INSERT OR UPDATE ON public.logbook_entries FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.logbook_entries IS 'A dated contribution to one vehicle’s history. Entries may stand alone or accompany an event. They confer no service credit and make no change to vehicle status.';
COMMENT ON COLUMN public.logbook_entries.occurred_on IS 'Local day represented in the vehicle history. May predate acquisition. Describe estimates and sources in the entry. Filing time is recorded in added.';
COMMENT ON COLUMN public.logbook_entries.occurred_at IS 'Exact instant when known. Leave null for a date-only entry.';
COMMENT ON COLUMN public.logbook_entries.time_zone IS 'Original IANA time zone when known, otherwise the recorded UTC offset as +HH:MM or -HH:MM. Leave null if unavailable.';
COMMENT ON COLUMN public.logbook_entries.odometer_reading_id IS 'Optional same-vehicle observation. Reuse an existing reading when it describes the same checkpoint.';
COMMENT ON COLUMN public.logbook_entries.event_id IS 'Optional explicit association with an event on this vehicle. Overlapping dates alone do not establish this link.';
COMMENT ON COLUMN public.logbook_entries.author_id IS 'Optional account credited with the contribution, independent of who filed or edited it. A null author is unattributed.';
COMMENT ON COLUMN public.logbook_entries.title IS 'Optional headline. Short notes and photos need no title.';
COMMENT ON COLUMN public.logbook_entries.body IS 'Markdown text. The entry can consist entirely of attached media and their captions.';
COMMENT ON COLUMN public.logbook_entries.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.logbook_entries.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.expenses (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    event_id uuid,
    incurred_on date NOT NULL,
    description text NOT NULL,
    category text,
    expected boolean,
    vendor text,
    cost numeric(14,4),
    currency text,
    payment_source text,
    payment_wallet text,
    card_present boolean,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT expenses_pkey PRIMARY KEY (id)
);

CREATE INDEX expenses_event_idx ON public.expenses USING btree (event_id) WHERE ((event_id IS NOT NULL) AND (deleted IS NULL));
CREATE INDEX expenses_vehicle_date_idx ON public.expenses USING btree (vehicle_id, incurred_on DESC, id DESC) WHERE (deleted IS NULL);
CREATE TRIGGER expenses_stamp_record BEFORE INSERT OR UPDATE ON public.expenses FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.expenses IS 'Standalone vehicle costs such as an extended warranty purchase. Record each cost once. Fuel, work and registration costs stay on their original records.';
COMMENT ON COLUMN public.expenses.event_id IS 'Optional explicit association with an event on the same vehicle.';
COMMENT ON COLUMN public.expenses.incurred_on IS 'Local date of the transaction. A coverage period may start on another day.';
COMMENT ON COLUMN public.expenses.category IS 'Optional reporting label chosen by the garage, such as Extended warranty.';
COMMENT ON COLUMN public.expenses.expected IS 'Whether the owner anticipated the expense. Leave null when unknown.';
COMMENT ON COLUMN public.expenses.cost IS 'Owner cost in major units of the original currency. Zero means no charge. Leave null if unknown.';
COMMENT ON COLUMN public.expenses.currency IS 'Uppercase ISO 4217 code for the original transaction currency, when known.';
COMMENT ON COLUMN public.expenses.payment_source IS 'Account or tender label as recorded at purchase. Omit account numbers.';
COMMENT ON COLUMN public.expenses.payment_wallet IS 'Digital wallet used, when known. A contactless payment alone does not identify a wallet.';
COMMENT ON COLUMN public.expenses.card_present IS 'True for a known card-present transaction, false for a known card-not-present transaction. Leave null when unknown or inapplicable.';
COMMENT ON COLUMN public.expenses.changed IS 'PostgreSQL records the transaction time of the last actual change.';
COMMENT ON COLUMN public.expenses.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.expenses.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

-- Service history and planning

CREATE TABLE public.services (
    id uuid DEFAULT uuidv7() NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT services_pkey PRIMARY KEY (id)
);

CREATE TRIGGER services_stamp_record BEFORE INSERT OR UPDATE ON public.services FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.services IS 'Services the garage defines and shares across its vehicles. Each service has a stable identity independent of its name or any maintenance schedule.';
COMMENT ON COLUMN public.services.deleted IS 'When the garage retired this service. Keep its past completions visible in vehicle history.';
COMMENT ON COLUMN public.services.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.services.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.service_guides (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    service_id uuid NOT NULL,
    tools text[] DEFAULT '{}'::text[] NOT NULL,
    parts text[] DEFAULT '{}'::text[] NOT NULL,
    instructions text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT service_guides_pkey PRIMARY KEY (id),
    CONSTRAINT service_guides_vehicle_id_service_id_key UNIQUE (vehicle_id, service_id)
);

CREATE TRIGGER service_guides_stamp_record BEFORE INSERT OR UPDATE ON public.service_guides FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.service_guides IS 'Current guidance for one service on one vehicle. It can precede any work or schedule. Restore a withdrawn guide in place to keep its links.';
COMMENT ON COLUMN public.service_guides.tools IS 'Ordered free-form tool descriptions. An empty list means no tools have been listed.';
COMMENT ON COLUMN public.service_guides.parts IS 'Ordered free-form parts and consumable suggestions. The list records no purchase, installation or inventory movement.';
COMMENT ON COLUMN public.service_guides.instructions IS 'Markdown procedure, references and advice for the next job. Editing this text leaves the record of earlier work intact.';
COMMENT ON COLUMN public.service_guides.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.service_guides.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.service_schedules (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    service_id uuid NOT NULL,
    source text NOT NULL,
    schedule_kind text NOT NULL,
    first_months integer,
    first_distance numeric(14,4),
    interval_months integer,
    interval_distance numeric(14,4),
    distance_unit text,
    anchor_on date,
    enabled boolean DEFAULT false NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT service_schedules_pkey PRIMARY KEY (id),
    CONSTRAINT service_schedules_service_id_id_key UNIQUE (service_id, id),
    CONSTRAINT service_schedules_vehicle_id_id_key UNIQUE (vehicle_id, id)
);

CREATE INDEX service_schedules_active_idx ON public.service_schedules USING btree (vehicle_id, service_id) WHERE (enabled AND (deleted IS NULL));
CREATE TRIGGER service_schedules_stamp_record BEFORE INSERT OR UPDATE ON public.service_schedules FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.service_schedules IS 'One service expectation for one vehicle. Retain published alternatives and owner choices separately. Choose the applicable rules explicitly. Compute due points from the rule and completed work.';
COMMENT ON COLUMN public.service_schedules.source IS 'Who specifies the rule, manufacturer or owner. Neither source takes precedence automatically. Attach the original schedule and use notes for a page or section.';
COMMENT ON COLUMN public.service_schedules.schedule_kind IS 'Rolling intervals restart with qualifying work. Fixed milestones advance from the original targets even when performed early or late. A one_time milestone has only its initial targets. Store rolling, fixed or one_time.';
COMMENT ON COLUMN public.service_schedules.first_months IS 'Calendar months to the first target. When both initial limits are absent, use the regular intervals. If only one initial limit is set, the other does not apply to the first target.';
COMMENT ON COLUMN public.service_schedules.first_distance IS 'First odometer target in distance_unit. A first interval may differ from all later intervals. Unknown service history does not establish that a vehicle is on its first interval.';
COMMENT ON COLUMN public.service_schedules.interval_months IS 'Calendar months between recurring services. A known time or distance limit suffices when reached. Leave null for no recurring time limit.';
COMMENT ON COLUMN public.service_schedules.interval_distance IS 'Distance between recurring services in distance_unit. Leave null for no recurring distance limit. One-time schedules have neither recurring limit.';
COMMENT ON COLUMN public.service_schedules.distance_unit IS 'Unit specified by this schedule, mi or km. Preserve the selected manual column even if the vehicle display or another schedule uses a different unit.';
COMMENT ON COLUMN public.service_schedules.anchor_on IS 'Explicit calendar origin for the first target and fixed repetitions. Otherwise use first_in_service_on when applicable. Never infer service from acquisition.';
COMMENT ON COLUMN public.service_schedules.enabled IS 'Opt in to reminders. Disabling a rule retains its terms, evidence and milestone links. Enable an owner alternative and disable the corresponding factory rule together.';
COMMENT ON COLUMN public.service_schedules.notes IS 'Applicability, exceptions, references or reasons for an owner-selected interval.';
COMMENT ON COLUMN public.service_schedules.changed IS 'PostgreSQL records the transaction time of the last actual change. Preserve the meaning of occurrences already credited when changing policy.';
COMMENT ON COLUMN public.service_schedules.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.service_schedules.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.workshops (
    id uuid DEFAULT uuidv7() NOT NULL,
    name text NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT workshops_pkey PRIMARY KEY (id)
);

CREATE TRIGGER workshops_stamp_record BEFORE INSERT OR UPDATE ON public.workshops FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.workshops IS 'External workshops. A squawk can name the planned shop and a work record can identify the shop that performed the work.';
COMMENT ON COLUMN public.workshops.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.workshops.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.squawks (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    reported_by uuid NOT NULL,
    observed_at timestamp with time zone,
    odometer_reading_id uuid,
    origin text DEFAULT 'operator'::text NOT NULL,
    summary text NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    impact text DEFAULT 'advisory'::text NOT NULL,
    restriction text DEFAULT ''::text NOT NULL,
    released timestamp with time zone,
    released_by uuid,
    status text DEFAULT 'reported'::text NOT NULL,
    assigned_to uuid,
    workshop_id uuid,
    scheduled_for date,
    review_on date,
    review_odometer numeric(14,4),
    review_unit text,
    disposition text,
    closed timestamp with time zone,
    closed_by uuid,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    event_id uuid,
    event_phase text,
    added_by uuid,
    changed_by uuid,
    observed_on date,
    time_zone text,
    due_on date,
    CONSTRAINT squawks_pkey PRIMARY KEY (id),
    CONSTRAINT squawks_vehicle_id_id_key UNIQUE (vehicle_id, id)
);

CREATE INDEX squawks_event_idx ON public.squawks USING btree (event_id, event_phase) WHERE ((event_id IS NOT NULL) AND (deleted IS NULL));
CREATE INDEX squawks_vehicle_open_idx ON public.squawks USING btree (vehicle_id, added DESC, id DESC) WHERE ((deleted IS NULL) AND (closed IS NULL));
CREATE TRIGGER squawks_stamp_record BEFORE INSERT OR UPDATE ON public.squawks FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.squawks IS 'One concern about one vehicle. Keep the original report alongside the current plan and disposition. A service coming due does not by itself create a squawk.';
COMMENT ON COLUMN public.squawks.observed_at IS 'Exact instant of observation when known. Supply observed_on with an instant. Leave null when only the day is known.';
COMMENT ON COLUMN public.squawks.origin IS 'Use operator for a driver observation, vehicle for a dashboard indication, maintenance for a finding, and schedule for an explicit request prompted by an interval.';
COMMENT ON COLUMN public.squawks.notes IS 'Original symptoms and circumstances. Record later observations and decisions in squawk_updates.';
COMMENT ON COLUMN public.squawks.impact IS 'Use advisory, restricted, or grounded for operational impact. Keep the last impact on release. A new restriction needs a fresh release.';
COMMENT ON COLUMN public.squawks.restriction IS 'Limits on vehicle use or the reason for grounding.';
COMMENT ON COLUMN public.squawks.released IS 'Explicit release of this restriction, independent of closing the squawk. Set with released_by and clear both on a new restriction.';
COMMENT ON COLUMN public.squawks.released_by IS 'User who authorized lifting this restriction. Record the decision and reason in squawk_updates.';
COMMENT ON COLUMN public.squawks.status IS 'Track progress as reported, accepted, scheduled, in_progress, deferred, monitoring, or closed. A completed visit does not close the request.';
COMMENT ON COLUMN public.squawks.assigned_to IS 'Site user responsible for follow-up, independent of who performs the work.';
COMMENT ON COLUMN public.squawks.workshop_id IS 'Planned external workshop, when known. Each work record identifies the actual provider.';
COMMENT ON COLUMN public.squawks.scheduled_for IS 'Planned work date. Actual dates belong to work_records.';
COMMENT ON COLUMN public.squawks.review_on IS 'Review a deferred or monitored concern on this date or at the meter threshold, whichever comes first. Record the reason in squawk_updates.';
COMMENT ON COLUMN public.squawks.review_odometer IS 'Absolute meter threshold in review_unit. This is a target, independent of observed readings.';
COMMENT ON COLUMN public.squawks.disposition IS 'Final outcome, such as repaired, service_performed, no_fault_found, normal_operation, duplicate, or withdrawn. Closing a squawk grants no service credit.';
COMMENT ON COLUMN public.squawks.closed IS 'When the request was closed. Set with closed_by and disposition. Preserve prior decisions in squawk_updates if reopened.';
COMMENT ON COLUMN public.squawks.event_id IS 'Optional event on this vehicle that prompted the request. The squawk retains its own scheduling, disposition and release decisions.';
COMMENT ON COLUMN public.squawks.event_phase IS 'Use pre for preparation or post for follow-up. Leave null for an unphased concern or when no event is linked. This describes intent, independent of filing and completion dates.';
COMMENT ON COLUMN public.squawks.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.squawks.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';
COMMENT ON COLUMN public.squawks.observed_on IS 'Local day the reporter noticed the condition. Leave both observation fields null when the day is unknown. Filing time is recorded in added.';
COMMENT ON COLUMN public.squawks.time_zone IS 'Original IANA time zone when known, otherwise the recorded UTC offset as +HH:MM or -HH:MM. Leave null if unavailable. Interpret numeric offsets as ISO offsets. Never infer the source zone from the viewer.';
COMMENT ON COLUMN public.squawks.due_on IS 'Last local calendar day by which the requested work should be complete. Null means no deadline recorded. Independent of review_on and scheduled_for. Passing this date does not change status or grant a release.';

CREATE TABLE public.squawk_updates (
    id uuid DEFAULT uuidv7() NOT NULL,
    squawk_id uuid NOT NULL,
    user_id uuid NOT NULL,
    kind text DEFAULT 'observation'::text NOT NULL,
    notes text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT squawk_updates_pkey PRIMARY KEY (id)
);

CREATE INDEX squawk_updates_squawk_idx ON public.squawk_updates USING btree (squawk_id, added, id);
CREATE TRIGGER squawk_updates_stamp_record BEFORE INSERT OR UPDATE ON public.squawk_updates FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.squawk_updates IS 'Dated observations, findings and decisions on a squawk. Add a new entry for each decision in the same transaction as the change to the squawk.';
COMMENT ON COLUMN public.squawk_updates.kind IS 'What the author recorded, for example observation, finding, assignment, scheduling, deferral, grounding, release, closure or reopening.';
COMMENT ON COLUMN public.squawk_updates.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.squawk_updates.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.work_records (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    odometer_in_id uuid,
    workshop_id uuid,
    completed_on date,
    provider_kind text NOT NULL,
    summary text NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    started_on date,
    odometer_out_id uuid,
    invoice_number text,
    cost numeric(14,4),
    currency text,
    payment_source text,
    payment_wallet text,
    card_present boolean,
    work_kind text,
    expected boolean,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT work_records_pkey PRIMARY KEY (id),
    CONSTRAINT work_records_vehicle_id_id_key UNIQUE (vehicle_id, id)
);

CREATE INDEX work_records_vehicle_date_idx ON public.work_records USING btree (vehicle_id, completed_on DESC, id DESC) WHERE (deleted IS NULL);
CREATE TRIGGER work_records_stamp_record BEFORE INSERT OR UPDATE ON public.work_records FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.work_records IS 'One in-house job or outside visit for one vehicle. A record stays open until it has a completion date. Several documents can describe the same work.';
COMMENT ON COLUMN public.work_records.odometer_in_id IS 'Reading at the start of the job or visit, when recorded.';
COMMENT ON COLUMN public.work_records.workshop_id IS 'External workshop, when known. Older records may identify external work without naming the shop.';
COMMENT ON COLUMN public.work_records.completed_on IS 'Day work finished or the shop returned the vehicle. Leave this null while work is in progress.';
COMMENT ON COLUMN public.work_records.provider_kind IS 'Who performed the work: in_house, external, or unknown.';
COMMENT ON COLUMN public.work_records.deleted IS 'Withdrawing a visit excludes its cost and service credit. Keep the service links, readings and evidence so the visit can be restored without undoing independent withdrawals.';
COMMENT ON COLUMN public.work_records.started_on IS 'Day work began or the vehicle arrived at the shop. Older paperwork may omit it.';
COMMENT ON COLUMN public.work_records.odometer_out_id IS 'Reading at the end of the job or visit. Leave this null if the only reading was at intake.';
COMMENT ON COLUMN public.work_records.invoice_number IS 'Invoice identifier as printed, including letters, punctuation and leading zeros. Different workshops may reuse a number.';
COMMENT ON COLUMN public.work_records.cost IS 'Total borne by the owner for this job or visit in major units of the original currency. Zero means no cost to the owner. Leave null if unknown.';
COMMENT ON COLUMN public.work_records.currency IS 'Uppercase ISO 4217 code for the original transaction currency, when known.';
COMMENT ON COLUMN public.work_records.payment_source IS 'Label for the account or tender used, such as a card nickname or cash. Preserve the recorded label when presets change. Omit account numbers.';
COMMENT ON COLUMN public.work_records.payment_wallet IS 'Digital wallet used, such as Apple Pay or Google Pay, when known. A contactless payment alone does not identify a wallet.';
COMMENT ON COLUMN public.work_records.card_present IS 'True for a known card-present transaction, false for a known card-not-present transaction. Leave null when unknown or inapplicable. A wallet alone does not establish card presence.';
COMMENT ON COLUMN public.work_records.work_kind IS 'Purpose of the visit for cost reporting. Use maintenance, repair, modification or mixed. Leave null when unknown. Only performed service tags count toward schedules.';
COMMENT ON COLUMN public.work_records.expected IS 'Whether the owner anticipated the need for the work before it arose. Booking an appointment later does not make a surprise expected. Leave null if unknown or if expectations differ across the visit.';
COMMENT ON COLUMN public.work_records.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.work_records.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.work_record_services (
    id uuid DEFAULT uuidv7() NOT NULL,
    work_record_id uuid NOT NULL,
    service_id uuid NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    service_schedule_id uuid,
    occurrence integer,
    schedule_vehicle_id uuid,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT work_record_services_pkey PRIMARY KEY (id),
    CONSTRAINT work_record_services_work_record_id_service_id_key UNIQUE (work_record_id, service_id)
);

CREATE INDEX work_record_services_schedule_idx ON public.work_record_services USING btree (service_schedule_id, occurrence) WHERE ((service_schedule_id IS NOT NULL) AND (deleted IS NULL));
CREATE INDEX work_record_services_service_idx ON public.work_record_services USING btree (service_id);
CREATE TRIGGER work_record_services_stamp_record BEFORE INSERT OR UPDATE ON public.work_record_services FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.work_record_services IS 'A service performed during a job or visit. For maintenance intervals, use completed work only. Use the completion date and the outgoing reading when available, otherwise the intake reading. Recommendations and skipped work do not count.';
COMMENT ON COLUMN public.work_record_services.deleted IS 'When this completion was withdrawn. Restore the same link to reinstate it.';
COMMENT ON COLUMN public.work_record_services.service_schedule_id IS 'Explicit attribution of a completed service to a fixed or one-time schedule. Rolling rules use matching performed services on this vehicle without requiring an explicit link.';
COMMENT ON COLUMN public.work_record_services.occurrence IS 'One-based milestone number within the linked schedule. One-time work uses 1. Leave null without an explicit milestone. Never infer a milestone from the number of records on file.';
COMMENT ON COLUMN public.work_record_services.schedule_vehicle_id IS 'Supply the work vehicle with an explicit schedule link so both parents must name the same vehicle. Leave null for an ordinary service tag.';
COMMENT ON COLUMN public.work_record_services.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.work_record_services.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.work_record_squawks (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    work_record_id uuid NOT NULL,
    squawk_id uuid NOT NULL,
    outcome text,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT work_record_squawks_pkey PRIMARY KEY (id),
    CONSTRAINT work_record_squawks_work_record_id_squawk_id_key UNIQUE (work_record_id, squawk_id)
);

CREATE INDEX work_record_squawks_squawk_idx ON public.work_record_squawks USING btree (squawk_id);
CREATE TRIGGER work_record_squawks_stamp_record BEFORE INSERT OR UPDATE ON public.work_record_squawks FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.work_record_squawks IS 'One attempt to address a squawk during a job or visit. A visit may address several squawks and one squawk may span several visits.';
COMMENT ON COLUMN public.work_record_squawks.vehicle_id IS 'Shared by both foreign keys so a visit cannot address a different vehicle''s squawk.';
COMMENT ON COLUMN public.work_record_squawks.outcome IS 'What this attempt established or accomplished, when known. A failed attempt remains part of the history.';
COMMENT ON COLUMN public.work_record_squawks.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.work_record_squawks.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.work_record_technicians (
    id uuid DEFAULT uuidv7() NOT NULL,
    work_record_id uuid NOT NULL,
    user_id uuid NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT work_record_technicians_pkey PRIMARY KEY (id),
    CONSTRAINT work_record_technicians_work_record_id_user_id_key UNIQUE (work_record_id, user_id)
);

CREATE INDEX work_record_technicians_user_idx ON public.work_record_technicians USING btree (user_id);
CREATE TRIGGER work_record_technicians_stamp_record BEFORE INSERT OR UPDATE ON public.work_record_technicians FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.work_record_technicians IS 'One participant in an in-house job. Entering or editing the work record does not confer technician credit. Keep past participation visible when an account is disabled.';
COMMENT ON COLUMN public.work_record_technicians.deleted IS 'When this attribution was withdrawn. Restore the same link to reinstate it.';
COMMENT ON COLUMN public.work_record_technicians.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.work_record_technicians.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.work_record_splits (
    id uuid DEFAULT uuidv7() NOT NULL,
    work_record_id uuid NOT NULL,
    amount numeric(14,4) NOT NULL,
    work_kind text,
    expected boolean,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT work_record_splits_pkey PRIMARY KEY (id)
);

CREATE INDEX work_record_splits_work_idx ON public.work_record_splits USING btree (work_record_id);
CREATE TRIGGER work_record_splits_stamp_record BEFORE INSERT OR UPDATE ON public.work_record_splits FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.work_record_splits IS 'Optional allocations of one visit total for reporting. Enter the complete split together when the amounts are known. The visit retains the invoice, payment and services.';
COMMENT ON COLUMN public.work_record_splits.amount IS 'Share of the owner cost in the currency of the visit. Active shares should sum to work_records.cost. Use work_costs to report each amount once.';
COMMENT ON COLUMN public.work_record_splits.work_kind IS 'Purpose of this share, such as maintenance, repair or modification. Leave null if unknown.';
COMMENT ON COLUMN public.work_record_splits.expected IS 'Whether the owner anticipated this part of the work. Null means unknown.';
COMMENT ON COLUMN public.work_record_splits.changed IS 'PostgreSQL records the transaction time of the last actual change.';
COMMENT ON COLUMN public.work_record_splits.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.work_record_splits.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

-- Wheels and tires

CREATE TABLE public.wheel_sets (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid,
    name text NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT wheel_sets_pkey PRIMARY KEY (id)
);

CREATE TRIGGER wheel_sets_stamp_record BEFORE INSERT OR UPDATE ON public.wheel_sets FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.wheel_sets IS 'A named collection of wheels such as rain, track or street. The optional vehicle is the usual car. Actual use comes from wheel_installations.';
COMMENT ON COLUMN public.wheel_sets.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.wheel_sets.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.wheels (
    id uuid DEFAULT uuidv7() NOT NULL,
    wheel_set_id uuid,
    name text NOT NULL,
    make text,
    model text,
    size_designation text,
    serial_number text,
    retired_on date,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT wheels_pkey PRIMARY KEY (id)
);

CREATE INDEX wheels_set_idx ON public.wheels USING btree (wheel_set_id) WHERE (deleted IS NULL);
CREATE TRIGGER wheels_stamp_record BEFORE INSERT OR UPDATE ON public.wheels FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.wheels IS 'One physical wheel. Retire it when taken out of service. Keep its identity through tire changes, storage and changes of vehicle.';
COMMENT ON COLUMN public.wheels.wheel_set_id IS 'Current grouping for selecting wheels together. Changing the group leaves past installations intact.';
COMMENT ON COLUMN public.wheels.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.wheels.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.tires (
    id uuid DEFAULT uuidv7() NOT NULL,
    name text NOT NULL,
    make text,
    model text,
    size_designation text,
    tin text,
    retired_on date,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT tires_pkey PRIMARY KEY (id)
);

CREATE TRIGGER tires_stamp_record BEFORE INSERT OR UPDATE ON public.tires FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.tires IS 'One physical tire. A replacement gets its own identity even if the make, size, wheel and vehicle position are unchanged.';
COMMENT ON COLUMN public.tires.tin IS 'Tire identification number as marked, if known. Multiple tires can share it.';
COMMENT ON COLUMN public.tires.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.tires.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.tire_mountings (
    id uuid DEFAULT uuidv7() NOT NULL,
    wheel_id uuid NOT NULL,
    tire_id uuid NOT NULL,
    work_record_service_id uuid,
    mounted_on date,
    dismounted_on date,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT tire_mountings_pkey PRIMARY KEY (id),
    CONSTRAINT tire_mountings_wheel_id_id_key UNIQUE (wheel_id, id)
);

CREATE UNIQUE INDEX tire_mountings_current_tire_idx ON public.tire_mountings USING btree (tire_id) WHERE ((dismounted_on IS NULL) AND (deleted IS NULL));
CREATE UNIQUE INDEX tire_mountings_current_wheel_idx ON public.tire_mountings USING btree (wheel_id) WHERE ((dismounted_on IS NULL) AND (deleted IS NULL));
CREATE INDEX tire_mountings_tire_idx ON public.tire_mountings USING btree (tire_id, mounted_on);
CREATE TRIGGER tire_mountings_stamp_record BEFORE INSERT OR UPDATE ON public.tire_mountings FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.tire_mountings IS 'One tire on one wheel, including time off the car. End the pairing on dismount. Reinstalling that wheel on a car reuses the same pairing until the tire changes.';
COMMENT ON COLUMN public.tire_mountings.work_record_service_id IS 'Service that mounted this tire, if recorded. A shop receipt can cover several mountings or identify a specific replacement.';
COMMENT ON COLUMN public.tire_mountings.dismounted_on IS 'Last day of the pairing. Null while mounted, including in storage.';
COMMENT ON COLUMN public.tire_mountings.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.tire_mountings.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.wheel_changes (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    work_record_id uuid,
    service_id uuid,
    wheel_set_id uuid,
    performed_on date NOT NULL,
    performed_at timestamp with time zone,
    odometer_reading_id uuid,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    time_zone text,
    CONSTRAINT wheel_changes_pkey PRIMARY KEY (id),
    CONSTRAINT wheel_changes_vehicle_id_id_key UNIQUE (vehicle_id, id)
);

CREATE INDEX wheel_changes_service_idx ON public.wheel_changes USING btree (work_record_id, service_id);
CREATE INDEX wheel_changes_vehicle_date_idx ON public.wheel_changes USING btree (vehicle_id, performed_on, id) WHERE (deleted IS NULL);
CREATE TRIGGER wheel_changes_stamp_record BEFORE INSERT OR UPDATE ON public.wheel_changes FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.wheel_changes IS 'One checkpoint for all positions changed together. One performed service can have several checkpoints. Leave both work and service null for history without a corresponding job.';
COMMENT ON COLUMN public.wheel_changes.wheel_set_id IS 'Incoming set when a set was selected. Installation rows record the individual wheels actually fitted.';
COMMENT ON COLUMN public.wheel_changes.performed_on IS 'Local calendar date of the change. Use this day when an exact instant is unavailable.';
COMMENT ON COLUMN public.wheel_changes.performed_at IS 'Time of the change when known. The local calendar date is performed_on.';
COMMENT ON COLUMN public.wheel_changes.odometer_reading_id IS 'Same-vehicle reading at this change, shared by outgoing and incoming installations. Leave unknown readings null.';
COMMENT ON COLUMN public.wheel_changes.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.wheel_changes.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';
COMMENT ON COLUMN public.wheel_changes.time_zone IS 'Original IANA time zone when known, otherwise the recorded UTC offset as +HH:MM or -HH:MM. Leave null if unavailable. Interpret numeric offsets as ISO offsets. Never infer the source zone from the viewer.';

CREATE TABLE public.wheel_installations (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    "position" text NOT NULL,
    wheel_id uuid NOT NULL,
    tire_mounting_id uuid,
    installed_change_id uuid NOT NULL,
    removed_change_id uuid,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT wheel_installations_pkey PRIMARY KEY (id)
);

CREATE UNIQUE INDEX wheel_installations_current_position_idx ON public.wheel_installations USING btree (vehicle_id, "position") WHERE ((removed_change_id IS NULL) AND (deleted IS NULL));
CREATE UNIQUE INDEX wheel_installations_current_wheel_idx ON public.wheel_installations USING btree (wheel_id) WHERE ((removed_change_id IS NULL) AND (deleted IS NULL));
CREATE INDEX wheel_installations_mounting_idx ON public.wheel_installations USING btree (tire_mounting_id);
CREATE UNIQUE INDEX wheel_installations_start_position_idx ON public.wheel_installations USING btree (installed_change_id, "position") WHERE (deleted IS NULL);
CREATE UNIQUE INDEX wheel_installations_start_wheel_idx ON public.wheel_installations USING btree (installed_change_id, wheel_id) WHERE (deleted IS NULL);
CREATE TRIGGER wheel_installations_stamp_record BEFORE INSERT OR UPDATE ON public.wheel_installations FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.wheel_installations IS 'One wheel at one vehicle position for one uninterrupted period with the same tire. Close affected rows and open their replacements at the same checkpoint in one transaction. Leave other positions alone.';
COMMENT ON COLUMN public.wheel_installations."position" IS 'Vehicle position during this installation, for example left_front. A rotation starts a new period for each affected position.';
COMMENT ON COLUMN public.wheel_installations.tire_mounting_id IS 'Pairing in use for this period. Leave null if the historical tire is unknown. Replacing a tire starts a new period even on the same wheel.';
COMMENT ON COLUMN public.wheel_installations.removed_change_id IS 'First change that ends this period. Null while installed.';
COMMENT ON COLUMN public.wheel_installations.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.wheel_installations.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

-- Observations and evidence

CREATE TABLE public.metrics (
    id uuid DEFAULT uuidv7() NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    result_kind text DEFAULT 'numeric'::text NOT NULL,
    CONSTRAINT metrics_pkey PRIMARY KEY (id)
);

CREATE TRIGGER metrics_stamp_record BEFORE INSERT OR UPDATE ON public.metrics FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.metrics IS 'Site-defined quantities and yes/no conditions. A rename preserves the identity of the metric.';
COMMENT ON COLUMN public.metrics.changed IS 'PostgreSQL records the transaction time of the last actual change.';
COMMENT ON COLUMN public.metrics.deleted IS 'Retire a metric without removing its readings from history.';
COMMENT ON COLUMN public.metrics.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.metrics.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';
COMMENT ON COLUMN public.metrics.result_kind IS 'Use numeric for quantities and boolean for observed conditions. The writer validates incoming readings against this kind. Use a new metric to change the meaning of recorded history.';

CREATE TABLE public.measurement_sets (
    id uuid DEFAULT uuidv7() NOT NULL,
    vehicle_id uuid NOT NULL,
    observed_on date NOT NULL,
    observed_at timestamp with time zone,
    time_zone text,
    odometer_reading_id uuid,
    event_id uuid,
    work_record_id uuid,
    squawk_id uuid,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT measurement_sets_pkey PRIMARY KEY (id)
);

CREATE INDEX measurement_sets_event_idx ON public.measurement_sets USING btree (event_id) WHERE ((event_id IS NOT NULL) AND (deleted IS NULL));
CREATE INDEX measurement_sets_vehicle_idx ON public.measurement_sets USING btree (vehicle_id, observed_on, observed_at) WHERE (deleted IS NULL);
CREATE TRIGGER measurement_sets_stamp_record BEFORE INSERT OR UPDATE ON public.measurement_sets FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.measurement_sets IS 'Shared context for one or more readings. Keep observation time independent of an associated event and of filing time.';
COMMENT ON COLUMN public.measurement_sets.vehicle_id IS 'Vehicle whose history includes the reading. Required even when measuring tires in storage.';
COMMENT ON COLUMN public.measurement_sets.observed_on IS 'Local date of observation or sample collection. Filing and publication can occur later.';
COMMENT ON COLUMN public.measurement_sets.observed_at IS 'Exact observed instant when known. Keep date-only reports date-only.';
COMMENT ON COLUMN public.measurement_sets.time_zone IS 'Original IANA time zone when known, otherwise the recorded UTC offset as +HH:MM or -HH:MM. Leave null if unavailable. Interpret numeric offsets as ISO offsets. Never infer the source zone from the viewer.';
COMMENT ON COLUMN public.measurement_sets.odometer_reading_id IS 'A contemporaneous reading from the same vehicle. Leave null if unrecorded.';
COMMENT ON COLUMN public.measurement_sets.event_id IS 'Explicit association with an event on this vehicle. Preparation and follow-up may fall outside the event dates. Leave null for independent readings.';
COMMENT ON COLUMN public.measurement_sets.work_record_id IS 'Confirmed connection only. A date overlap suggests context but does not establish it.';
COMMENT ON COLUMN public.measurement_sets.squawk_id IS 'Optional concern on the same vehicle. A new countdown reading preserves earlier observations and does not change the review threshold or release a restriction.';
COMMENT ON COLUMN public.measurement_sets.notes IS 'Context shared by all readings in this observation. Record individual findings on their readings.';
COMMENT ON COLUMN public.measurement_sets.changed IS 'PostgreSQL records the transaction time of the last actual change to this observation context. Each reading has its own change timestamp.';
COMMENT ON COLUMN public.measurement_sets.deleted IS 'Withdrawing the set hides its results together. Restore it without reviving individually withdrawn results.';
COMMENT ON COLUMN public.measurement_sets.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.measurement_sets.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.measurements (
    id uuid DEFAULT uuidv7() NOT NULL,
    metric_id uuid NOT NULL,
    value numeric,
    unit text,
    qualifier text,
    "position" text,
    point text,
    tire_id uuid,
    notes text DEFAULT ''::text NOT NULL,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    measurement_set_id uuid NOT NULL,
    boolean_value boolean,
    CONSTRAINT measurements_pkey PRIMARY KEY (id)
);

CREATE INDEX measurements_set_metric_idx ON public.measurements USING btree (measurement_set_id, metric_id) WHERE (deleted IS NULL);
CREATE INDEX measurements_tire_idx ON public.measurements USING btree (tire_id, metric_id) WHERE ((deleted IS NULL) AND (tire_id IS NOT NULL));
CREATE TRIGGER measurements_stamp_record BEFORE INSERT OR UPDATE ON public.measurements FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.measurements IS 'One result within an observation. The writer checks its type against the site metric. A missing result records no observation.';
COMMENT ON COLUMN public.measurements.value IS 'Exact finite decimal magnitude or limit in the original unit. Variable scale preserves the precision of the source, including small laboratory values. Keep comparison qualifiers separate.';
COMMENT ON COLUMN public.measurements.unit IS 'Original unit for a numeric result, such as mm, ppm or Shore A. Leave null for a boolean result.';
COMMENT ON COLUMN public.measurements.qualifier IS 'Null for an unqualified value. Preserve comparisons such as < separately from the stated bound.';
COMMENT ON COLUMN public.measurements."position" IS 'Vehicle position when known, such as left_front. The position can be known without identifying the tire.';
COMMENT ON COLUMN public.measurements.point IS 'Point on the component, for example the inner pad or center tread groove.';
COMMENT ON COLUMN public.measurements.tire_id IS 'Physical tire when known. No current installation or vehicle position is required. Tire identity survives rotation and remounting.';
COMMENT ON COLUMN public.measurements.changed IS 'PostgreSQL records the transaction time of the last actual change. A later observation is a new measurement.';
COMMENT ON COLUMN public.measurements.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.measurements.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';
COMMENT ON COLUMN public.measurements.measurement_set_id IS 'Shared observation for this reading. A single measurement uses a set of one. Recording measurements does not confer service credit.';
COMMENT ON COLUMN public.measurements.boolean_value IS 'A false result means the condition was checked and absent. No unit or comparison applies.';

CREATE TABLE public.media (
    id uuid DEFAULT uuidv7() NOT NULL,
    content bytea NOT NULL,
    sha256 bytea GENERATED ALWAYS AS (sha256(content)) STORED,
    byte_size integer GENERATED ALWAYS AS (octet_length(content)) STORED,
    content_type text NOT NULL,
    original_filename text,
    source text,
    source_reference text,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    added_by uuid,
    changed_by uuid,
    CONSTRAINT media_pkey PRIMARY KEY (id)
);

CREATE TRIGGER media_stamp_record BEFORE INSERT OR UPDATE ON public.media FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.media IS 'Uploads retained in Shadetree, including uploads awaiting attachment. Separate uploads may contain identical bytes.';
COMMENT ON COLUMN public.media.content IS 'Original bytes received. PostgreSQL derives the digest and byte size from this value.';
COMMENT ON COLUMN public.media.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.media.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';

CREATE TABLE public.media_attachments (
    id uuid DEFAULT uuidv7() NOT NULL,
    media_id uuid NOT NULL,
    vehicle_id uuid,
    fuel_fill_id uuid,
    odometer_reading_id uuid,
    added timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamp with time zone,
    work_record_id uuid,
    squawk_id uuid,
    tire_id uuid,
    tire_mounting_id uuid,
    registration_id uuid,
    service_schedule_id uuid,
    measurement_id uuid,
    event_id uuid,
    expense_id uuid,
    added_by uuid,
    changed_by uuid,
    service_guide_id uuid,
    caption text DEFAULT ''::text NOT NULL,
    logbook_entry_id uuid,
    measurement_set_id uuid,
    CONSTRAINT media_attachments_one_target_check CHECK ((num_nonnulls(vehicle_id, fuel_fill_id, odometer_reading_id, work_record_id, squawk_id, tire_id, tire_mounting_id, registration_id, service_schedule_id, measurement_id, event_id, expense_id, service_guide_id, logbook_entry_id, measurement_set_id) = 1)),
    CONSTRAINT media_attachments_media_target_key UNIQUE NULLS NOT DISTINCT (media_id, vehicle_id, fuel_fill_id, odometer_reading_id, work_record_id, squawk_id, tire_id, tire_mounting_id, registration_id, service_schedule_id, measurement_id, event_id, expense_id, service_guide_id, logbook_entry_id, measurement_set_id),
    CONSTRAINT media_attachments_pkey PRIMARY KEY (id)
);

CREATE INDEX media_attachments_event_idx ON public.media_attachments USING btree (event_id) WHERE (event_id IS NOT NULL);
CREATE INDEX media_attachments_expense_idx ON public.media_attachments USING btree (expense_id) WHERE (expense_id IS NOT NULL);
CREATE INDEX media_attachments_guide_idx ON public.media_attachments USING btree (service_guide_id) WHERE (service_guide_id IS NOT NULL);
CREATE INDEX media_attachments_logbook_idx ON public.media_attachments USING btree (logbook_entry_id) WHERE (logbook_entry_id IS NOT NULL);
CREATE INDEX media_attachments_measurement_idx ON public.media_attachments USING btree (measurement_id) WHERE (measurement_id IS NOT NULL);
CREATE INDEX media_attachments_measurement_set_idx ON public.media_attachments USING btree (measurement_set_id) WHERE (measurement_set_id IS NOT NULL);
CREATE INDEX media_attachments_schedule_idx ON public.media_attachments USING btree (service_schedule_id) WHERE (service_schedule_id IS NOT NULL);
CREATE INDEX media_attachments_work_idx ON public.media_attachments USING btree (work_record_id) WHERE (work_record_id IS NOT NULL);
CREATE TRIGGER media_attachments_stamp_record BEFORE INSERT OR UPDATE ON public.media_attachments FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

COMMENT ON TABLE public.media_attachments IS 'One link from a media item to exactly one garage record. Reattaching can restore a soft-deleted link.';
COMMENT ON COLUMN public.media_attachments.tire_id IS 'Evidence for a particular tire, such as a purchase receipt from a supplier before installation.';
COMMENT ON COLUMN public.media_attachments.tire_mounting_id IS 'Evidence for a specific mounting or replacement. The same media can also be linked to the whole visit or to other mountings.';
COMMENT ON COLUMN public.media_attachments.registration_id IS 'Attach a renewal notice to the expiring term and a receipt or certificate to the term it confirms.';
COMMENT ON COLUMN public.media_attachments.service_schedule_id IS 'Source evidence for a schedule. A single handbook may support several schedules, one attachment per target.';
COMMENT ON COLUMN public.media_attachments.measurement_id IS 'Evidence for an individual result. Use measurement_set_id when a report supports the entire observation.';
COMMENT ON COLUMN public.media_attachments.event_id IS 'Media associated with the event as a whole, such as photos, a GPS track or a data logger export.';
COMMENT ON COLUMN public.media_attachments.expense_id IS 'Paperwork for a standalone expense, such as the receipt and agreement for a warranty purchase.';
COMMENT ON COLUMN public.media_attachments.added_by IS 'Shadetree account that created this row. Null when unattributed. Preserved on edits.';
COMMENT ON COLUMN public.media_attachments.changed_by IS 'Shadetree account responsible for the latest change, including creation. Null when unattributed.';
COMMENT ON COLUMN public.media_attachments.service_guide_id IS 'Reference material selected for a guide. An additional link can reuse the original upload from a visit.';
COMMENT ON COLUMN public.media_attachments.caption IS 'Description of this media item in the context of this particular link. Other uses of the same upload can have their own captions.';
COMMENT ON COLUMN public.media_attachments.logbook_entry_id IS 'Photograph, correspondence or other evidence for an entry. Each link has its own caption even when the original also belongs to another record.';
COMMENT ON COLUMN public.media_attachments.measurement_set_id IS 'Evidence shared by the whole observation, such as one lab report for a panel of results. Use measurement_id for evidence of an individual reading.';

-- Add references after creating both sides of the relationships.

ALTER TABLE public.users
    ADD CONSTRAINT users_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT users_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.site_settings
    ADD CONSTRAINT site_settings_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT site_settings_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.api_tokens
    ADD CONSTRAINT api_tokens_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT api_tokens_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT api_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);

ALTER TABLE public.api_writes
    ADD CONSTRAINT api_writes_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);

ALTER TABLE public.vehicles
    ADD CONSTRAINT vehicles_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT vehicles_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT vehicles_odometer_in_fkey FOREIGN KEY (id, odometer_in_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT vehicles_odometer_out_fkey FOREIGN KEY (id, odometer_out_id) REFERENCES public.odometer_readings(vehicle_id, id);

ALTER TABLE public.odometer_readings
    ADD CONSTRAINT odometer_readings_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT odometer_readings_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT odometer_readings_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id);

ALTER TABLE public.fuel_fills
    ADD CONSTRAINT fuel_fills_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT fuel_fills_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT fuel_fills_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT fuel_fills_vehicle_reading_fkey FOREIGN KEY (vehicle_id, odometer_reading_id) REFERENCES public.odometer_readings(vehicle_id, id);

ALTER TABLE public.registrations
    ADD CONSTRAINT registrations_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT registrations_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT registrations_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id);

ALTER TABLE public.events
    ADD CONSTRAINT events_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT events_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT events_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT events_vehicle_odometer_in_fkey FOREIGN KEY (vehicle_id, odometer_in_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT events_vehicle_odometer_out_fkey FOREIGN KEY (vehicle_id, odometer_out_id) REFERENCES public.odometer_readings(vehicle_id, id);

ALTER TABLE public.logbook_entries
    ADD CONSTRAINT logbook_entries_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT logbook_entries_author_id_fkey FOREIGN KEY (author_id) REFERENCES public.users(id),
    ADD CONSTRAINT logbook_entries_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT logbook_entries_vehicle_event_fkey FOREIGN KEY (vehicle_id, event_id) REFERENCES public.events(vehicle_id, id),
    ADD CONSTRAINT logbook_entries_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT logbook_entries_vehicle_odometer_fkey FOREIGN KEY (vehicle_id, odometer_reading_id) REFERENCES public.odometer_readings(vehicle_id, id);

ALTER TABLE public.expenses
    ADD CONSTRAINT expenses_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT expenses_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT expenses_vehicle_event_fkey FOREIGN KEY (vehicle_id, event_id) REFERENCES public.events(vehicle_id, id),
    ADD CONSTRAINT expenses_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id);

ALTER TABLE public.services
    ADD CONSTRAINT services_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT services_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.service_guides
    ADD CONSTRAINT service_guides_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT service_guides_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT service_guides_service_id_fkey FOREIGN KEY (service_id) REFERENCES public.services(id),
    ADD CONSTRAINT service_guides_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id);

ALTER TABLE public.service_schedules
    ADD CONSTRAINT service_schedules_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT service_schedules_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT service_schedules_service_id_fkey FOREIGN KEY (service_id) REFERENCES public.services(id),
    ADD CONSTRAINT service_schedules_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id);

ALTER TABLE public.workshops
    ADD CONSTRAINT workshops_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT workshops_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.squawks
    ADD CONSTRAINT squawks_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawks_assigned_to_fkey FOREIGN KEY (assigned_to) REFERENCES public.users(id),
    ADD CONSTRAINT squawks_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawks_closed_by_fkey FOREIGN KEY (closed_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawks_released_by_fkey FOREIGN KEY (released_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawks_reported_by_fkey FOREIGN KEY (reported_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawks_vehicle_event_fkey FOREIGN KEY (vehicle_id, event_id) REFERENCES public.events(vehicle_id, id),
    ADD CONSTRAINT squawks_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT squawks_vehicle_reading_fkey FOREIGN KEY (vehicle_id, odometer_reading_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT squawks_workshop_id_fkey FOREIGN KEY (workshop_id) REFERENCES public.workshops(id);

ALTER TABLE public.squawk_updates
    ADD CONSTRAINT squawk_updates_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawk_updates_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT squawk_updates_squawk_id_fkey FOREIGN KEY (squawk_id) REFERENCES public.squawks(id),
    ADD CONSTRAINT squawk_updates_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);

ALTER TABLE public.work_records
    ADD CONSTRAINT work_records_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_records_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_records_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT work_records_vehicle_odometer_in_fkey FOREIGN KEY (vehicle_id, odometer_in_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT work_records_vehicle_odometer_out_fkey FOREIGN KEY (vehicle_id, odometer_out_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT work_records_workshop_id_fkey FOREIGN KEY (workshop_id) REFERENCES public.workshops(id);

ALTER TABLE public.work_record_services
    ADD CONSTRAINT work_record_services_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_services_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_services_schedule_service_fkey FOREIGN KEY (service_id, service_schedule_id) REFERENCES public.service_schedules(service_id, id),
    ADD CONSTRAINT work_record_services_schedule_vehicle_fkey FOREIGN KEY (schedule_vehicle_id, service_schedule_id) REFERENCES public.service_schedules(vehicle_id, id) MATCH FULL,
    ADD CONSTRAINT work_record_services_schedule_work_fkey FOREIGN KEY (schedule_vehicle_id, work_record_id) REFERENCES public.work_records(vehicle_id, id),
    ADD CONSTRAINT work_record_services_service_id_fkey FOREIGN KEY (service_id) REFERENCES public.services(id),
    ADD CONSTRAINT work_record_services_work_record_id_fkey FOREIGN KEY (work_record_id) REFERENCES public.work_records(id);

ALTER TABLE public.work_record_squawks
    ADD CONSTRAINT work_record_squawks_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_squawks_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_squawks_vehicle_squawk_fkey FOREIGN KEY (vehicle_id, squawk_id) REFERENCES public.squawks(vehicle_id, id),
    ADD CONSTRAINT work_record_squawks_vehicle_work_fkey FOREIGN KEY (vehicle_id, work_record_id) REFERENCES public.work_records(vehicle_id, id);

ALTER TABLE public.work_record_technicians
    ADD CONSTRAINT work_record_technicians_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_technicians_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_technicians_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_technicians_work_record_id_fkey FOREIGN KEY (work_record_id) REFERENCES public.work_records(id);

ALTER TABLE public.work_record_splits
    ADD CONSTRAINT work_record_splits_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_splits_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT work_record_splits_work_record_id_fkey FOREIGN KEY (work_record_id) REFERENCES public.work_records(id);

ALTER TABLE public.wheel_sets
    ADD CONSTRAINT wheel_sets_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheel_sets_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheel_sets_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id);

ALTER TABLE public.wheels
    ADD CONSTRAINT wheels_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheels_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheels_wheel_set_id_fkey FOREIGN KEY (wheel_set_id) REFERENCES public.wheel_sets(id);

ALTER TABLE public.tires
    ADD CONSTRAINT tires_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT tires_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.tire_mountings
    ADD CONSTRAINT tire_mountings_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT tire_mountings_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT tire_mountings_tire_id_fkey FOREIGN KEY (tire_id) REFERENCES public.tires(id),
    ADD CONSTRAINT tire_mountings_wheel_id_fkey FOREIGN KEY (wheel_id) REFERENCES public.wheels(id),
    ADD CONSTRAINT tire_mountings_work_record_service_id_fkey FOREIGN KEY (work_record_service_id) REFERENCES public.work_record_services(id);

ALTER TABLE public.wheel_changes
    ADD CONSTRAINT wheel_changes_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheel_changes_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheel_changes_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT wheel_changes_vehicle_reading_fkey FOREIGN KEY (vehicle_id, odometer_reading_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT wheel_changes_vehicle_work_fkey FOREIGN KEY (vehicle_id, work_record_id) REFERENCES public.work_records(vehicle_id, id),
    ADD CONSTRAINT wheel_changes_wheel_set_id_fkey FOREIGN KEY (wheel_set_id) REFERENCES public.wheel_sets(id),
    ADD CONSTRAINT wheel_changes_work_service_fkey FOREIGN KEY (work_record_id, service_id) REFERENCES public.work_record_services(work_record_id, service_id) MATCH FULL;

ALTER TABLE public.wheel_installations
    ADD CONSTRAINT wheel_installations_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheel_installations_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT wheel_installations_end_fkey FOREIGN KEY (vehicle_id, removed_change_id) REFERENCES public.wheel_changes(vehicle_id, id),
    ADD CONSTRAINT wheel_installations_start_fkey FOREIGN KEY (vehicle_id, installed_change_id) REFERENCES public.wheel_changes(vehicle_id, id),
    ADD CONSTRAINT wheel_installations_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT wheel_installations_wheel_id_fkey FOREIGN KEY (wheel_id) REFERENCES public.wheels(id),
    ADD CONSTRAINT wheel_installations_wheel_mounting_fkey FOREIGN KEY (wheel_id, tire_mounting_id) REFERENCES public.tire_mountings(wheel_id, id);

ALTER TABLE public.metrics
    ADD CONSTRAINT metrics_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT metrics_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.measurement_sets
    ADD CONSTRAINT measurement_sets_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT measurement_sets_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT measurement_sets_vehicle_id_event_id_fkey FOREIGN KEY (vehicle_id, event_id) REFERENCES public.events(vehicle_id, id),
    ADD CONSTRAINT measurement_sets_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT measurement_sets_vehicle_id_odometer_reading_id_fkey FOREIGN KEY (vehicle_id, odometer_reading_id) REFERENCES public.odometer_readings(vehicle_id, id),
    ADD CONSTRAINT measurement_sets_vehicle_id_squawk_id_fkey FOREIGN KEY (vehicle_id, squawk_id) REFERENCES public.squawks(vehicle_id, id),
    ADD CONSTRAINT measurement_sets_vehicle_id_work_record_id_fkey FOREIGN KEY (vehicle_id, work_record_id) REFERENCES public.work_records(vehicle_id, id);

ALTER TABLE public.measurements
    ADD CONSTRAINT measurements_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT measurements_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT measurements_measurement_set_id_fkey FOREIGN KEY (measurement_set_id) REFERENCES public.measurement_sets(id),
    ADD CONSTRAINT measurements_metric_id_fkey FOREIGN KEY (metric_id) REFERENCES public.metrics(id),
    ADD CONSTRAINT measurements_tire_id_fkey FOREIGN KEY (tire_id) REFERENCES public.tires(id);

ALTER TABLE public.media
    ADD CONSTRAINT media_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT media_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id);

ALTER TABLE public.media_attachments
    ADD CONSTRAINT media_attachments_added_by_fkey FOREIGN KEY (added_by) REFERENCES public.users(id),
    ADD CONSTRAINT media_attachments_changed_by_fkey FOREIGN KEY (changed_by) REFERENCES public.users(id),
    ADD CONSTRAINT media_attachments_event_id_fkey FOREIGN KEY (event_id) REFERENCES public.events(id),
    ADD CONSTRAINT media_attachments_expense_id_fkey FOREIGN KEY (expense_id) REFERENCES public.expenses(id),
    ADD CONSTRAINT media_attachments_fuel_fill_id_fkey FOREIGN KEY (fuel_fill_id) REFERENCES public.fuel_fills(id),
    ADD CONSTRAINT media_attachments_logbook_entry_id_fkey FOREIGN KEY (logbook_entry_id) REFERENCES public.logbook_entries(id),
    ADD CONSTRAINT media_attachments_measurement_id_fkey FOREIGN KEY (measurement_id) REFERENCES public.measurements(id),
    ADD CONSTRAINT media_attachments_measurement_set_id_fkey FOREIGN KEY (measurement_set_id) REFERENCES public.measurement_sets(id),
    ADD CONSTRAINT media_attachments_media_id_fkey FOREIGN KEY (media_id) REFERENCES public.media(id),
    ADD CONSTRAINT media_attachments_odometer_reading_id_fkey FOREIGN KEY (odometer_reading_id) REFERENCES public.odometer_readings(id),
    ADD CONSTRAINT media_attachments_registration_id_fkey FOREIGN KEY (registration_id) REFERENCES public.registrations(id),
    ADD CONSTRAINT media_attachments_service_guide_id_fkey FOREIGN KEY (service_guide_id) REFERENCES public.service_guides(id),
    ADD CONSTRAINT media_attachments_service_schedule_id_fkey FOREIGN KEY (service_schedule_id) REFERENCES public.service_schedules(id),
    ADD CONSTRAINT media_attachments_squawk_id_fkey FOREIGN KEY (squawk_id) REFERENCES public.squawks(id),
    ADD CONSTRAINT media_attachments_tire_id_fkey FOREIGN KEY (tire_id) REFERENCES public.tires(id),
    ADD CONSTRAINT media_attachments_tire_mounting_id_fkey FOREIGN KEY (tire_mounting_id) REFERENCES public.tire_mountings(id),
    ADD CONSTRAINT media_attachments_vehicle_id_fkey FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD CONSTRAINT media_attachments_work_record_id_fkey FOREIGN KEY (work_record_id) REFERENCES public.work_records(id);

-- Reporting views

CREATE VIEW public.fuel_fill_prices AS
 SELECT id AS fuel_fill_id,
    vehicle_id,
    filled_on,
    volume,
    volume_unit,
    currency,
    cost,
    (
        CASE
            WHEN (volume > (0)::numeric) THEN round((cost / volume), 4)
            ELSE NULL::numeric
        END)::numeric(18,4) AS unit_price
   FROM public.fuel_fills f
  WHERE ((deleted IS NULL) AND (EXISTS ( SELECT
           FROM public.vehicles v
          WHERE ((v.id = f.vehicle_id) AND (v.deleted IS NULL)))));

COMMENT ON VIEW public.fuel_fill_prices IS 'Effective prices for active fills in the original currency and volume unit. Include retired vehicles and exclude withdrawn vehicles.';
COMMENT ON COLUMN public.fuel_fill_prices.unit_price IS 'Cost divided by purchased volume, rounded to four decimal places. Null for an unknown total or nonpositive volume.';

CREATE VIEW public.registration_renewals AS
 WITH terms AS (
         SELECT registrations.id,
            registrations.vehicle_id,
            registrations.starts_on,
            registrations.expires_on,
            registrations.issued_on,
            registrations.remind_on
           FROM public.registrations
          WHERE (registrations.deleted IS NULL)
        ), periods AS (
         SELECT terms.vehicle_id,
            unnest(range_agg(daterange(terms.starts_on, terms.expires_on, '[]'::text))) AS span
           FROM terms
          WHERE (terms.starts_on <= terms.expires_on)
          GROUP BY terms.vehicle_id
        )
 SELECT v.id AS vehicle_id,
    v.display_name,
    v.plate,
        CASE
            WHEN (due.id IS NULL) THEN 'no_record'::text
            WHEN (active.id IS NOT NULL) THEN 'current'::text
            WHEN (due.expires_on < CURRENT_DATE) THEN 'expired'::text
            WHEN (due.starts_on > CURRENT_DATE) THEN 'upcoming'::text
            ELSE 'unknown'::text
        END AS coverage_status,
    active.id AS current_registration_id,
    active.expires_on AS current_expires_on,
    upcoming.starts_on AS next_starts_on,
    due.id AS renewal_registration_id,
    due.expires_on AS renew_by,
    (due.expires_on - CURRENT_DATE) AS days_until_renewal,
    due.remind_on
   FROM ((((public.vehicles v
     LEFT JOIN periods p ON (((p.vehicle_id = v.id) AND (p.span @> CURRENT_DATE))))
     LEFT JOIN LATERAL ( SELECT t.id,
            t.expires_on
           FROM terms t
          WHERE ((t.vehicle_id = v.id) AND ((CURRENT_DATE >= t.starts_on) AND (CURRENT_DATE <= t.expires_on)))
          ORDER BY t.starts_on DESC, t.id DESC
         LIMIT 1) active ON (true))
     LEFT JOIN LATERAL ( SELECT min(t.starts_on) AS starts_on
           FROM terms t
          WHERE ((t.vehicle_id = v.id) AND (t.starts_on > CURRENT_DATE))) upcoming ON (true))
     LEFT JOIN LATERAL ( SELECT t.id,
            t.vehicle_id,
            t.starts_on,
            t.expires_on,
            t.issued_on,
            t.remind_on
           FROM terms t
          WHERE (t.vehicle_id = v.id)
          ORDER BY
                CASE
                    WHEN ((p.span @> t.starts_on) AND (t.expires_on = (upper(p.span) - 1))) THEN 0
                    WHEN (t.starts_on > CURRENT_DATE) THEN 2
                    ELSE 1
                END, COALESCE(t.starts_on, t.expires_on, t.issued_on) DESC NULLS LAST, t.id DESC
         LIMIT 1) due ON (true))
  WHERE ((v.deleted IS NULL) AND ((v.retired_on IS NULL) OR (v.retired_on > CURRENT_DATE)));

COMMENT ON VIEW public.registration_renewals IS 'One row per active vehicle as of the session calendar date. An early renewal extends the deadline only across consecutive or overlapping dated terms. Missing paperwork gives no evidence of a lapse.';
COMMENT ON COLUMN public.registration_renewals.coverage_status IS 'Current means a dated term covers today. Expired and upcoming describe the records on file. Unknown means incomplete dates. No_record means there is no registration on file.';
COMMENT ON COLUMN public.registration_renewals.current_registration_id IS 'Most recently started term covering today. A future renewal leaves this unchanged until it takes effect.';
COMMENT ON COLUMN public.registration_renewals.next_starts_on IS 'First recorded start after today. Compare this with the current expiration to spot a gap.';
COMMENT ON COLUMN public.registration_renewals.renew_by IS 'Inclusive end of continuous recorded coverage from today, or the last known deadline if coverage cannot be established. Check coverage_status alongside it.';
COMMENT ON COLUMN public.registration_renewals.days_until_renewal IS 'Calendar days to renew_by. Zero means the final day and negative values show how many days have elapsed since expiration.';

CREATE VIEW public.wheel_installation_distances AS
 WITH bounds AS (
         SELECT odometer_readings.vehicle_id,
            max(odometer_readings.observed_at) AS last_instant,
            max(odometer_readings.observed_on) FILTER (WHERE (odometer_readings.observed_at IS NULL)) AS last_untimed_day,
            max(odometer_readings.observed_on) FILTER (WHERE (odometer_readings.observed_at IS NOT NULL)) AS last_timed_day
           FROM public.odometer_readings
          WHERE (odometer_readings.deleted IS NULL)
          GROUP BY odometer_readings.vehicle_id
        ), latest AS (
         SELECT r.vehicle_id,
            (array_agg(r.id))[1] AS id
           FROM (public.odometer_readings r
             JOIN bounds b ON ((b.vehicle_id = r.vehicle_id)))
          WHERE ((r.deleted IS NULL) AND (((r.observed_at = b.last_instant) AND ((b.last_untimed_day IS NULL) OR (r.observed_on > b.last_untimed_day))) OR ((r.observed_at IS NULL) AND (r.observed_on = b.last_untimed_day) AND ((b.last_timed_day IS NULL) OR (r.observed_on > b.last_timed_day)))))
          GROUP BY r.vehicle_id
         HAVING (count(*) = 1)
        ), endpoints AS (
         SELECT i.id AS wheel_installation_id,
            i.vehicle_id,
            i."position",
            i.wheel_id,
            m.tire_id,
            (i.removed_change_id IS NULL) AS installed,
            a.id AS from_reading_id,
            b.id AS through_reading_id,
                CASE a.unit
                    WHEN 'km'::text THEN a.reading
                    WHEN 'mi'::text THEN (a.reading * 1.609344)
                    ELSE NULL::numeric
                END AS start_km,
                CASE b.unit
                    WHEN 'km'::text THEN b.reading
                    WHEN 'mi'::text THEN (b.reading * 1.609344)
                    ELSE NULL::numeric
                END AS end_km,
                CASE
                    WHEN ((a.observed_at IS NOT NULL) AND (b.observed_at IS NOT NULL)) THEN (b.observed_at >= a.observed_at)
                    ELSE (b.observed_on >= a.observed_on)
                END AS in_order
           FROM (((((((public.wheel_installations i
             JOIN public.vehicles v ON (((v.id = i.vehicle_id) AND (v.deleted IS NULL))))
             LEFT JOIN public.tire_mountings m ON (((m.id = i.tire_mounting_id) AND (m.deleted IS NULL))))
             LEFT JOIN public.wheel_changes first_change ON (((first_change.id = i.installed_change_id) AND (first_change.deleted IS NULL))))
             LEFT JOIN public.wheel_changes last_change ON (((last_change.id = i.removed_change_id) AND (last_change.deleted IS NULL))))
             LEFT JOIN public.odometer_readings a ON (((a.id = first_change.odometer_reading_id) AND (a.deleted IS NULL))))
             LEFT JOIN latest ON (((latest.vehicle_id = i.vehicle_id) AND (i.removed_change_id IS NULL) AND (latest.id <> a.id))))
             LEFT JOIN public.odometer_readings b ON (((b.id =
                CASE
                    WHEN (i.removed_change_id IS NULL) THEN latest.id
                    ELSE last_change.odometer_reading_id
                END) AND (b.deleted IS NULL))))
          WHERE (i.deleted IS NULL)
        )
 SELECT wheel_installation_id,
    vehicle_id,
    "position",
    wheel_id,
    tire_id,
    installed,
    from_reading_id,
    through_reading_id,
    (
        CASE
            WHEN (in_order AND (end_km >= start_km)) THEN (end_km - start_km)
            ELSE NULL::numeric
        END)::numeric(21,10) AS distance_km
   FROM endpoints;

COMMENT ON VIEW public.wheel_installation_distances IS 'One distance per installation on a retained vehicle. Explicit install and removal links order same-day checkpoints with missing times. Open periods require a unique later observation. Missing, ambiguous, reversed or unsupported readings leave distance unknown.';
COMMENT ON COLUMN public.wheel_installation_distances.through_reading_id IS 'Removal reading or the unambiguous latest later reading for an open installation. The insertion order of records never decides chronology.';
COMMENT ON COLUMN public.wheel_installation_distances.distance_km IS 'Keep ten decimal places through aggregation. Four-place mile readings times 1.609344 can need all ten. Round only the final tire totals.';

CREATE VIEW public.tire_mileage AS
 SELECT t.id AS tire_id,
    (round((sum(d.distance_km) / 1.609344), 4))::numeric(18,4) AS known_miles,
    (round(sum(d.distance_km), 4))::numeric(18,4) AS known_km,
    bool_or((d.distance_km IS NULL)) AS incomplete,
    COALESCE(bool_or(d.installed), false) AS installed
   FROM (public.tires t
     LEFT JOIN public.wheel_installation_distances d ON ((d.tire_id = t.id)))
  WHERE (t.deleted IS NULL)
  GROUP BY t.id;

COMMENT ON VIEW public.tire_mileage IS 'Distance supported by recorded installations for each tire, across rotations, wheel changes and storage. Totals are null without any measured periods. Round once to four places after summation.';
COMMENT ON COLUMN public.tire_mileage.incomplete IS 'True when no installation is recorded or a recorded period lacks a usable distance. Unrecorded use cannot be detected.';
COMMENT ON COLUMN public.tire_mileage.installed IS 'True when the tire has an open installation on a vehicle. Only distance through the most recent available observation counts.';

CREATE VIEW public.vehicle_restrictions AS
 SELECT vehicle_id,
        CASE
            WHEN bool_or((impact = 'grounded'::text)) THEN 'grounded'::text
            ELSE 'restricted'::text
        END AS impact
   FROM public.squawks
  WHERE ((impact = ANY (ARRAY['grounded'::text, 'restricted'::text])) AND ((released IS NULL) OR (released_by IS NULL)))
  GROUP BY vehicle_id;

COMMENT ON VIEW public.vehicle_restrictions IS 'Strongest outstanding restriction per vehicle. Neither closure nor soft deletion releases a hold. A release needs both a user and a timestamp. Absence of a row says only that no restriction is recorded.';

CREATE VIEW public.work_costs AS
 WITH totals AS (
         SELECT work_record_splits.work_record_id,
            sum(work_record_splits.amount) AS total
           FROM public.work_record_splits
          WHERE (work_record_splits.deleted IS NULL)
          GROUP BY work_record_splits.work_record_id
        )
 SELECT w.id AS work_record_id,
    w.vehicle_id,
    w.completed_on,
    w.currency,
        CASE
            WHEN (s.id IS NULL) THEN w.work_kind
            ELSE s.work_kind
        END AS work_kind,
        CASE
            WHEN (s.id IS NULL) THEN w.expected
            ELSE s.expected
        END AS expected,
    COALESCE(s.amount, w.cost) AS cost,
        CASE
            WHEN (t.work_record_id IS NULL) THEN 'unsplit'::text
            WHEN (s.id IS NULL) THEN 'unbalanced'::text
            ELSE 'split'::text
        END AS split_status
   FROM ((public.work_records w
     LEFT JOIN totals t ON ((t.work_record_id = w.id)))
     LEFT JOIN public.work_record_splits s ON (((s.work_record_id = w.id) AND (s.deleted IS NULL) AND (t.total = w.cost))))
  WHERE ((w.deleted IS NULL) AND (EXISTS ( SELECT
           FROM public.vehicles v
          WHERE ((v.id = w.vehicle_id) AND (v.deleted IS NULL)))));

COMMENT ON VIEW public.work_costs IS 'One row per active visit or one per balanced share. Include retired vehicles and exclude withdrawn vehicles. Sum cost within each currency. Count distinct work_record_id for visits. Filter on completed_on for finished work.';
COMMENT ON COLUMN public.work_costs.split_status IS 'Unsplit visits use their own cost and classification. Balanced splits replace the visit in reports. Unbalanced splits, including those with an unknown visit total, fall back to one visit row for review.';

-- An unconfigured installation inherits application defaults.
INSERT INTO public.site_settings DEFAULT VALUES;

-- Starter services for a new installation. PostgreSQL records the installation time.
INSERT INTO public.services (name, description) VALUES
    ('Wheel Change', 'Install or remove wheels on a vehicle. Record each swap and its odometer reading in wheel_changes.');
INSERT INTO public.services (name, description) VALUES
    ('Tire Mounting', 'Mount or replace tires on wheels. Record the tire and wheel pairing even when the wheels are off the vehicle.');
INSERT INTO public.services (name, description) VALUES
    ('Tire Rotation', 'Move existing wheels or tires to different positions. Preserve each tire’s accumulated distance.');
