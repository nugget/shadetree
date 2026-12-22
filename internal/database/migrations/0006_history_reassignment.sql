-- A correction changes only the vehicle. Existing foreign keys still
-- require a reading and each record that uses it to agree on the vehicle.
GRANT UPDATE (vehicle_id) ON public.odometer_readings, public.fuel_fills TO SESSION_USER;
