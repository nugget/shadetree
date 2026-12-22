-- Withdrawing a panel hides all results. Restoring it must respect
-- earlier withdrawals of individual readings and preserve original evidence.
BEGIN;
CREATE TEMP VIEW history AS
SELECT s.id AS measurement_set_id, s.observed_on, s.observed_at, s.time_zone,
       s.odometer_reading_id, s.event_id, s.work_record_id, s.squawk_id, s.notes AS set_notes,
       m.id AS measurement_id, m.metric_id, k.name, m.position, m.point, m.tire_id,
       m.qualifier, m.value, m.unit, m.boolean_value, m.notes
FROM public.measurement_sets s
JOIN public.vehicles v ON v.id = s.vehicle_id
JOIN public.measurements m ON m.measurement_set_id = s.id
JOIN public.metrics k ON k.id = m.metric_id
WHERE s.vehicle_id = '00000000-0000-0000-0000-000000000002'::uuid
  AND v.deleted IS NULL AND s.deleted IS NULL AND m.deleted IS NULL
ORDER BY s.observed_on, s.observed_at NULLS LAST, s.id, m.id;

DO $trial$
DECLARE
    panel uuid;
    result uuid;
    original uuid;
BEGIN
    SELECT measurement_set_id, media_id INTO STRICT panel, original
    FROM media_attachments WHERE measurement_set_id IS NOT NULL;
    SELECT id INTO STRICT result FROM measurements
    WHERE measurement_set_id=panel AND metric_id='00000000-0000-0000-0000-000000000012';
    INSERT INTO media_attachments(media_id,measurement_id,caption)
    VALUES(original,result,'Individual result');
    BEGIN
        INSERT INTO media_attachments(media_id,measurement_set_id,measurement_id) VALUES(original,panel,result);
        RAISE EXCEPTION 'Accepted more than one target';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO media_attachments(media_id,measurement_set_id) VALUES(original,panel);
        RAISE EXCEPTION 'Accepted duplicate panel link';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    UPDATE measurements SET deleted=now() WHERE id=result;
    UPDATE measurement_sets SET deleted=now() WHERE id=panel;
    IF EXISTS(SELECT FROM history WHERE measurement_set_id=panel) THEN
        RAISE EXCEPTION 'Withdrawn panel leaked into history';
    END IF;
    UPDATE measurement_sets SET deleted=NULL WHERE id=panel;
    IF (SELECT count(*) FROM history WHERE measurement_set_id=panel)<>1
       OR EXISTS(SELECT FROM history WHERE measurement_id=result)
       OR (SELECT count(*) FROM media_attachments WHERE media_id=original)<>2 THEN
        RAISE EXCEPTION 'Panel restoration changed an individual result or evidence';
    END IF;
END $trial$;
ROLLBACK;
