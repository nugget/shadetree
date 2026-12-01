-- A line's unit is text like every other free-text column: '' when
-- unrecorded, so Go reads it as a plain string. Before this, NULL and '' both
-- meant "no unit".
UPDATE work_record_lines SET unit = '' WHERE unit IS NULL;
ALTER TABLE work_record_lines ALTER COLUMN unit SET DEFAULT '', ALTER COLUMN unit SET NOT NULL;

-- Every read of a record's lines filters and orders by these columns, and
-- deleting a record cascades through them; PostgreSQL does not index a
-- foreign key on its own.
CREATE INDEX work_record_lines_record ON work_record_lines (work_record_id, id);

-- A part's quantity in job_types.parts and vehicle_jobs.parts is a JSON
-- number, {"quantity": 1.5}, as work_record_lines.quantity is a number;
-- 0001 showed the string "1".
