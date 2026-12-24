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
