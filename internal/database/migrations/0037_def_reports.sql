-- Metric names are editable. Only a reading explicitly identified as a
-- dashboard report can change the vehicle's DEF warning.
ALTER TABLE public.measurements ADD COLUMN def_report text
    CHECK (def_report IN ('empty','restriction','level','warning','refill','cleared'));
COMMENT ON COLUMN public.measurements.def_report IS
    'Diesel exhaust fluid observation. A distance to empty or to a restriction, a level warning, an unquantified warning, a confirmed refill or a cleared message.';
CREATE UNIQUE INDEX measurements_def_report_idx ON public.measurements (measurement_set_id)
    WHERE def_report IS NOT NULL AND deleted IS NULL;
GRANT INSERT (def_report), UPDATE (def_report) ON public.measurements TO SESSION_USER;
