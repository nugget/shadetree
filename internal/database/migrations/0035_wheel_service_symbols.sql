-- The starter IDs are generated. Their creation time matches the 0001
-- transaction, so even a later unattributed copy keeps its own symbol.
UPDATE public.services
SET indicator = 'tires'
WHERE added = (SELECT applied_at FROM public.schema_migrations WHERE version = 1)
  AND changed = added AND added_by IS NULL AND changed_by IS NULL
  AND deleted IS NULL AND indicator IS NULL AND indicator_png IS NULL
  AND (name, description) IN (
      ('Wheel Change', 'Install or remove wheels on a vehicle. Record each swap and its odometer reading in wheel_changes.'),
      ('Tire Mounting', 'Mount or replace tires on wheels. Record the tire and wheel pairing even when the wheels are off the vehicle.'),
      ('Tire Rotation', 'Move existing wheels or tires to different positions. Preserve each tire’s accumulated distance.')
  );
