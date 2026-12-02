-- A registration period starts on a day of its own. A renewal paid ahead of
-- time is issued months before its period starts, and a renewal notice kept
-- without its receipt gives the period but not the day it was paid.

-- The first day of the period. Every period has one; a row from before this
-- column takes its issue date, the nearest day it holds.
ALTER TABLE registrations ADD COLUMN starts_on date;
UPDATE registrations SET starts_on = issued_on;
ALTER TABLE registrations ALTER COLUMN starts_on SET NOT NULL;

-- When it was issued or renewed, or NULL when nothing records the day.
ALTER TABLE registrations ALTER COLUMN issued_on DROP NOT NULL;

-- The current registration is now the one whose period starts last, so
-- lists and that lookup order by the start.
DROP INDEX registrations_vehicle;
CREATE INDEX registrations_vehicle ON registrations (vehicle_id, starts_on);
