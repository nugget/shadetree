-- Existing vehicles need a set to manage even when their layout and
-- installation history are unknown. Keep all existing equipment intact.
INSERT INTO public.wheel_sets (vehicle_id, name)
SELECT v.id, 'Road wheels'
FROM public.vehicles v
WHERE v.deleted IS NULL
  AND NOT EXISTS (
      SELECT FROM public.wheel_sets s
      WHERE s.vehicle_id = v.id AND s.deleted IS NULL AND s.disposed_on IS NULL
  );
