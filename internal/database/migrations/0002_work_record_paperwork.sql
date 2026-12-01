-- Work records carry what shop paperwork holds. A work record holds one
-- invoice, so a visit billed on two, such as a no-charge maintenance-plan
-- invoice and a customer-pay one, is two records with the same date and
-- odometer reading.

-- The shop's invoice or repair order number, such as '16749C', or empty. Two
-- scans of one invoice share it, which is how a second copy is found.
ALTER TABLE work_records ADD COLUMN invoice_number text NOT NULL DEFAULT '';

-- What else the paperwork says, while its shape settles: the shop's jobs with
-- their own totals and who paid for each, and work it recommended:
-- {"jobs": [{"job": "B", "description": "…", "total_cents": 88800,
-- "paid_by": "customer"}], "recommendations": ["…"]}.
ALTER TABLE work_records ADD COLUMN details jsonb NOT NULL DEFAULT '{}';

-- The shop's label for the job a line belongs to, such as 'B' on a repair
-- order that letters its jobs, or empty. Lines may now also be 'tax' or
-- 'discount'; Go validates the kinds.
ALTER TABLE work_record_lines ADD COLUMN job text NOT NULL DEFAULT '';
