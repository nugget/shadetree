-- Keep the original vehicle and both parents as evidence after unlinking.
-- Only a live attempt requires both parents to stay on that vehicle.
ALTER TABLE public.work_record_squawks
    ADD COLUMN active_vehicle_id uuid GENERATED ALWAYS AS
        (CASE WHEN deleted IS NULL THEN vehicle_id END) STORED,
    DROP CONSTRAINT work_record_squawks_vehicle_squawk_fkey,
    DROP CONSTRAINT work_record_squawks_vehicle_work_fkey,
    DROP CONSTRAINT work_record_squawks_work_record_id_squawk_id_key,
    ADD FOREIGN KEY (vehicle_id) REFERENCES public.vehicles(id),
    ADD FOREIGN KEY (work_record_id) REFERENCES public.work_records(id),
    ADD FOREIGN KEY (squawk_id) REFERENCES public.squawks(id),
    ADD FOREIGN KEY (active_vehicle_id,work_record_id) REFERENCES public.work_records(vehicle_id,id),
    ADD FOREIGN KEY (active_vehicle_id,squawk_id) REFERENCES public.squawks(vehicle_id,id),
    ADD UNIQUE (work_record_id,squawk_id,vehicle_id);

COMMENT ON COLUMN public.work_record_squawks.vehicle_id IS
    'Vehicle at the time of the attempt. Relinking on another vehicle creates a separate attempt.';
COMMENT ON COLUMN public.work_record_squawks.active_vehicle_id IS
    'Enforces matching vehicles while linked. Null after removal so either parent can move.';

-- An active attempt has a stored active_vehicle_id in OLD but no computed
-- value yet in NEW. Compare only the underlying data to detect real edits.
CREATE OR REPLACE FUNCTION public.stamp_record() RETURNS trigger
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
        -- Generated columns are computed after BEFORE triggers.
        IF TG_TABLE_NAME='media' THEN
            IF ROW(NEW.id,NEW.content_type,NEW.original_filename,NEW.source,NEW.source_reference,NEW.deleted,NEW.content)
                IS NOT DISTINCT FROM
               ROW(OLD.id,OLD.content_type,OLD.original_filename,OLD.source,OLD.source_reference,OLD.deleted,OLD.content)
            THEN RETURN NEW; END IF;
        ELSIF TG_TABLE_NAME='work_record_squawks' THEN
            IF ROW(NEW.id,NEW.vehicle_id,NEW.work_record_id,NEW.squawk_id,NEW.outcome,NEW.deleted)
                IS NOT DISTINCT FROM
               ROW(OLD.id,OLD.vehicle_id,OLD.work_record_id,OLD.squawk_id,OLD.outcome,OLD.deleted)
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
