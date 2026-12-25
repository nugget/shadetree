-- Keep the event ID and its evidence even when no vehicle is known yet.
ALTER TABLE public.events ADD COLUMN location text;
COMMENT ON TABLE public.events IS 'A planned or historical fleet activity. Participation can be recorded later.';
COMMENT ON COLUMN public.events.location IS 'Venue or location as recorded by the source.';

CREATE TABLE public.event_vehicles (
    event_id uuid NOT NULL REFERENCES public.events(id),
    vehicle_id uuid NOT NULL REFERENCES public.vehicles(id),
    planned boolean,
    attended boolean,
    odometer_in_id uuid,
    odometer_out_id uuid,
    notes text DEFAULT '' NOT NULL,
    added timestamptz DEFAULT CURRENT_TIMESTAMP NOT NULL,
    changed timestamptz DEFAULT CURRENT_TIMESTAMP NOT NULL,
    deleted timestamptz,
    added_by uuid REFERENCES public.users(id),
    changed_by uuid REFERENCES public.users(id),
    PRIMARY KEY (event_id, vehicle_id),
    FOREIGN KEY (vehicle_id, odometer_in_id) REFERENCES public.odometer_readings(vehicle_id, id),
    FOREIGN KEY (vehicle_id, odometer_out_id) REFERENCES public.odometer_readings(vehicle_id, id)
);
CREATE INDEX event_vehicles_vehicle_idx ON public.event_vehicles (vehicle_id, event_id) WHERE deleted IS NULL;
COMMENT ON TABLE public.event_vehicles IS 'One vehicle participating in an event. Unlinking preserves the pair for withdrawn records.';
COMMENT ON COLUMN public.event_vehicles.planned IS 'Was this vehicle expected to go? Null for an unknown plan.';
COMMENT ON COLUMN public.event_vehicles.attended IS 'Did this vehicle go? Null until known, even after the event.';
COMMENT ON COLUMN public.event_vehicles.odometer_in_id IS 'Reading at the start of participation for this vehicle, when recorded.';
COMMENT ON COLUMN public.event_vehicles.odometer_out_id IS 'Reading at the end of participation for this vehicle, when recorded.';

-- Copy original attribution before installing the stamp trigger. The parent
-- retains its own withdrawal date and continues to hide all children.
INSERT INTO public.event_vehicles (event_id,vehicle_id,odometer_in_id,odometer_out_id,added,changed,added_by,changed_by)
SELECT id,vehicle_id,odometer_in_id,odometer_out_id,added,changed,added_by,changed_by FROM public.events;
CREATE TRIGGER event_vehicles_stamp_record BEFORE INSERT OR UPDATE ON public.event_vehicles
    FOR EACH ROW EXECUTE FUNCTION public.stamp_record();

ALTER TABLE public.logbook_entries DROP CONSTRAINT logbook_entries_vehicle_event_fkey,
    ADD FOREIGN KEY (event_id,vehicle_id) REFERENCES public.event_vehicles(event_id,vehicle_id);
ALTER TABLE public.expenses DROP CONSTRAINT expenses_vehicle_event_fkey,
    ADD FOREIGN KEY (event_id,vehicle_id) REFERENCES public.event_vehicles(event_id,vehicle_id);
ALTER TABLE public.squawks DROP CONSTRAINT squawks_vehicle_event_fkey,
    ADD FOREIGN KEY (event_id,vehicle_id) REFERENCES public.event_vehicles(event_id,vehicle_id);
ALTER TABLE public.measurement_sets DROP CONSTRAINT measurement_sets_vehicle_id_event_id_fkey,
    ADD FOREIGN KEY (event_id,vehicle_id) REFERENCES public.event_vehicles(event_id,vehicle_id);

-- One vehicle's active reference blocks its removal and event withdrawal,
-- but never prevents another vehicle from leaving the same event.
CREATE OR REPLACE VIEW public.active_event_references (event_id,vehicle_id) AS
    SELECT event_id,vehicle_id FROM public.logbook_entries WHERE deleted IS NULL
    UNION ALL SELECT event_id,vehicle_id FROM public.squawks WHERE deleted IS NULL
    UNION ALL SELECT event_id,vehicle_id FROM public.measurement_sets WHERE deleted IS NULL
    UNION ALL SELECT event_id,vehicle_id FROM public.expenses WHERE deleted IS NULL;

CREATE OR REPLACE VIEW public.active_reading_references (reading_id) AS
    SELECT odometer_in_id FROM public.vehicles WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.vehicles WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.fuel_fills WHERE deleted IS NULL
    UNION ALL SELECT p.odometer_in_id FROM public.event_vehicles p JOIN public.events e ON e.id=p.event_id
        WHERE p.deleted IS NULL AND e.deleted IS NULL
    UNION ALL SELECT p.odometer_out_id FROM public.event_vehicles p JOIN public.events e ON e.id=p.event_id
        WHERE p.deleted IS NULL AND e.deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.logbook_entries WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.squawks WHERE deleted IS NULL
    UNION ALL SELECT odometer_in_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL SELECT odometer_out_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.wheel_changes WHERE deleted IS NULL
    UNION ALL SELECT odometer_reading_id FROM public.measurement_sets WHERE deleted IS NULL;

-- Known instants order timed readings, even across source time zones.
-- An observation without a time can only compete on its local day.
CREATE OR REPLACE VIEW public.latest_odometer AS
WITH readings AS (
    SELECT id, vehicle_id, observed_on, observed_at, reading, unit,
           max(observed_at) OVER (PARTITION BY vehicle_id) AS last_instant
    FROM public.odometer_readings
    WHERE deleted IS NULL AND observed_on <= (SELECT evaluated_on FROM public.workshop_calendar)
), meters AS (
    -- An earlier instant can have a later local date across the date line.
    -- Only the last instant supplies a source day for comparison.
    SELECT *, max(observed_on) FILTER (WHERE observed_at IS NOT NULL)
        OVER (PARTITION BY vehicle_id) AS timed_day
    FROM readings WHERE observed_at IS NULL OR observed_at=last_instant
), checkpoints AS (
    SELECT odometer_in_id, odometer_out_id FROM public.work_records WHERE deleted IS NULL
    UNION ALL
    SELECT p.odometer_in_id, p.odometer_out_id FROM public.event_vehicles p
        JOIN public.events e ON e.id=p.event_id WHERE p.deleted IS NULL AND e.deleted IS NULL
), ordered AS (
    -- A date-only intake precedes its checkout even if another instant
    -- has since superseded that checkout on an earlier local day.
    SELECT m.*, max(m.observed_on) FILTER (WHERE m.observed_at IS NULL)
        OVER (PARTITION BY m.vehicle_id) AS untimed_day
    FROM meters m
    WHERE NOT EXISTS (
        SELECT FROM checkpoints pair JOIN public.odometer_readings outgoing ON outgoing.id=pair.odometer_out_id
        WHERE pair.odometer_in_id=m.id AND outgoing.id<>m.id AND outgoing.deleted IS NULL
            AND outgoing.observed_on=m.observed_on
            -- The same instant can appear on two source days. A date-only
            -- checkout on the earlier day cannot displace either reading.
            AND (m.observed_at IS NULL OR outgoing.observed_at=m.observed_at
                 OR (outgoing.observed_at IS NULL AND outgoing.observed_on=m.timed_day))
    )
), remaining AS (
    SELECT *, max(reading) OVER (PARTITION BY vehicle_id) AS highest
    FROM ordered
    WHERE (observed_at IS NOT NULL AND (untimed_day IS NULL OR timed_day>=untimed_day))
       OR (observed_at IS NULL AND observed_on=untimed_day AND (timed_day IS NULL OR observed_on>=timed_day))
)
-- Only date-only readings in one unit can be ordered by value. Retain
-- all evidence for the winning value so an installation cannot use its
-- own reading twice. The ID tie-breaker only selects a stable citation.
SELECT vehicle_id, max(observed_on) AS observed_on, max(reading)::numeric(14,4) AS reading, max(unit) AS unit,
       array_agg(id ORDER BY observed_on DESC, observed_at DESC NULLS LAST, id)
           FILTER (WHERE reading=highest) AS evidence_ids
FROM remaining GROUP BY vehicle_id
HAVING min(unit)=max(unit) AND (count(observed_at)=0 OR min(reading)=max(reading));

ALTER TABLE public.events DROP COLUMN vehicle_id, DROP COLUMN odometer_in_id, DROP COLUMN odometer_out_id;
CREATE INDEX events_history_idx ON public.events
    (coalesce(started_on,finished_on,planned_start_on,planned_finish_on) DESC NULLS LAST, id DESC)
    WHERE deleted IS NULL;

GRANT INSERT (location), UPDATE (location) ON public.events TO SESSION_USER;
GRANT SELECT,
    INSERT (event_id,vehicle_id,planned,attended,odometer_in_id,odometer_out_id,notes),
    UPDATE (planned,attended,odometer_in_id,odometer_out_id,notes,deleted)
    ON public.event_vehicles TO SESSION_USER;
