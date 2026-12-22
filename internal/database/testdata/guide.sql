CREATE FUNCTION pg_temp.guide(uuid,uuid)
RETURNS TABLE (id uuid, tools text[], parts text[], instructions text, changed timestamptz, changed_by uuid, media_ids uuid[])
LANGUAGE sql AS $sql$
-- Bind vehicle and service UUIDs. Zero rows means no current guide.
SELECT g.id, g.tools, g.parts, g.instructions, g.changed, g.changed_by,
       ARRAY(SELECT m.id FROM public.media_attachments a
             JOIN public.media m ON m.id = a.media_id AND m.deleted IS NULL
             WHERE a.service_guide_id = g.id AND a.deleted IS NULL
             ORDER BY a.added, a.id) AS media_ids
FROM public.service_guides g
JOIN public.vehicles v ON v.id = g.vehicle_id AND v.deleted IS NULL
JOIN public.services s ON s.id = g.service_id AND s.deleted IS NULL
WHERE g.vehicle_id = $1 AND g.service_id = $2 AND g.deleted IS NULL;
$sql$;

CREATE FUNCTION pg_temp.history(uuid,uuid)
RETURNS TABLE (work_record_id uuid,completed_on date,provider_kind text,workshop_id uuid,summary text,service_notes text,reading numeric,unit text,visit_media_ids uuid[])
LANGUAGE sql AS $sql$
-- Bind the same vehicle and service UUIDs, even when no guide exists.
-- A visit may include other work. Preserve the scope of its attachments.
SELECT w.id AS work_record_id, w.completed_on, w.provider_kind, w.workshop_id, w.summary,
       t.notes AS service_notes, COALESCE(o.reading,i.reading) AS reading,
       COALESCE(o.unit,i.unit) AS unit,
       ARRAY(SELECT m.id FROM public.media_attachments a
             JOIN public.media m ON m.id = a.media_id AND m.deleted IS NULL
             WHERE a.work_record_id = w.id AND a.deleted IS NULL
             ORDER BY a.added, a.id) AS visit_media_ids
FROM public.work_records w
JOIN public.vehicles v ON v.id = w.vehicle_id AND v.deleted IS NULL
JOIN public.work_record_services t ON t.work_record_id = w.id AND t.deleted IS NULL
LEFT JOIN public.odometer_readings o ON o.id = w.odometer_out_id AND o.deleted IS NULL
LEFT JOIN public.odometer_readings i ON i.id = w.odometer_in_id AND i.deleted IS NULL
WHERE w.vehicle_id = $1 AND t.service_id = $2 AND w.deleted IS NULL
  AND w.completed_on IS NOT NULL
ORDER BY w.completed_on DESC, w.id DESC;
$sql$;

CREATE FUNCTION pg_temp.gallery(uuid,uuid)
RETURNS TABLE (media_id uuid, featured boolean,caption text,visits jsonb)
LANGUAGE sql AS $sql$
-- Bind vehicle and service UUIDs. Return the guide selections first, then photos
-- from matching visits. A multi-service visit can include unrelated images.
WITH eligible AS (
    SELECT a.media_id, g.id AS service_guide_id, NULL::uuid AS work_record_id,
           NULL::date AS completed_on, a.caption, a.added, a.id
    FROM public.service_guides g
    JOIN public.vehicles v ON v.id = g.vehicle_id AND v.deleted IS NULL
    JOIN public.services s ON s.id = g.service_id AND s.deleted IS NULL
    JOIN public.media_attachments a ON a.service_guide_id = g.id AND a.deleted IS NULL
    WHERE g.vehicle_id = $1 AND g.service_id = $2 AND g.deleted IS NULL
    UNION ALL
    SELECT a.media_id, NULL::uuid, w.id, w.completed_on, a.caption, a.added, a.id
    FROM public.work_records w
    JOIN public.vehicles v ON v.id = w.vehicle_id AND v.deleted IS NULL
    JOIN public.work_record_services t ON t.work_record_id = w.id AND t.deleted IS NULL
    JOIN public.media_attachments a ON a.work_record_id = w.id AND a.deleted IS NULL
    WHERE w.vehicle_id = $1 AND t.service_id = $2 AND w.deleted IS NULL
      AND w.completed_on IS NOT NULL
)
SELECT e.media_id, bool_or(e.service_guide_id IS NOT NULL) AS featured,
       coalesce(max(nullif(e.caption,'')) FILTER (WHERE e.service_guide_id IS NOT NULL),
           (array_agg(e.caption ORDER BY e.completed_on DESC, e.added, e.id)
            FILTER (WHERE e.work_record_id IS NOT NULL AND e.caption <> ''))[1], '') AS caption,
       coalesce(jsonb_agg(jsonb_build_object('work_record_id',e.work_record_id,
           'completed_on',e.completed_on,'caption',e.caption)
           ORDER BY e.completed_on DESC, e.added, e.id)
           FILTER (WHERE e.work_record_id IS NOT NULL), '[]'::jsonb) AS visits
FROM eligible e JOIN public.media m ON m.id = e.media_id AND m.deleted IS NULL
WHERE m.content_type LIKE 'image/%'
GROUP BY e.media_id
ORDER BY featured DESC, max(e.completed_on) DESC NULLS LAST, min(e.added), e.media_id;
$sql$;

DO $trial$
DECLARE
    tech uuid; editor uuid; car uuid; other_car uuid; oil uuid; brakes uuid; guide uuid;
    prior uuid; recent uuid; ongoing uuid; unrelated uuid; different uuid;
    photo uuid; extra uuid; doc uuid; hidden uuid; link uuid; sample record;
BEGIN
    INSERT INTO users(username) VALUES('tech') RETURNING id INTO tech;
    INSERT INTO users(username) VALUES('editor') RETURNING id INTO editor;
    PERFORM set_config('shadetree.user_id',tech::text,true);
    INSERT INTO vehicles(display_name) VALUES('Example car') RETURNING id INTO car;
    INSERT INTO vehicles(display_name) VALUES('Second car') RETURNING id INTO other_car;
    INSERT INTO services(name) VALUES('Oil change') RETURNING id INTO oil;
    INSERT INTO services(name) VALUES('Brakes') RETURNING id INTO brakes;
    INSERT INTO service_guides(vehicle_id,service_id,tools,parts)
        VALUES(car,oil,ARRAY['Undertray socket','Extension'],ARRAY['Filter','Washer']) RETURNING id INTO guide;
    ASSERT (SELECT tools[2]='Extension' AND parts[1]='Filter' AND cardinality(media_ids)=0 FROM pg_temp.guide(car,oil));
    ASSERT NOT EXISTS(SELECT FROM pg_temp.history(car,oil));
    ASSERT NOT EXISTS(SELECT FROM service_schedules);
    BEGIN
        INSERT INTO service_guides(vehicle_id,service_id) VALUES(car,oil);
        RAISE EXCEPTION 'Second guide accepted';
    EXCEPTION WHEN unique_violation THEN NULL; END;
    INSERT INTO work_records(vehicle_id,provider_kind,summary,completed_on) VALUES
        (car,'external','Test outside service','2025-03-18') RETURNING id INTO prior;
    INSERT INTO work_records(vehicle_id,provider_kind,summary,completed_on) VALUES
        (car,'in_house','Test oil and brakes','2026-03-18') RETURNING id INTO recent;
    INSERT INTO work_records(vehicle_id,provider_kind,summary) VALUES
        (car,'in_house','Test open work') RETURNING id INTO ongoing;
    INSERT INTO work_records(vehicle_id,provider_kind,summary,completed_on) VALUES
        (car,'in_house','Test brakes','2025-05-05') RETURNING id INTO unrelated;
    INSERT INTO work_records(vehicle_id,provider_kind,summary,completed_on) VALUES
        (other_car,'in_house','Test other car','2025-01-01') RETURNING id INTO different;
    INSERT INTO work_record_services(work_record_id,service_id) VALUES
        (prior,oil),(recent,oil),(recent,brakes),(ongoing,oil),(unrelated,brakes),(different,oil);
    -- Content placeholders exercise media references only. No image decoding.
    INSERT INTO media(content_type,content) VALUES ('image/jpeg','example1') RETURNING id INTO photo;
    INSERT INTO media(content_type,content) VALUES ('image/jpeg','example2') RETURNING id INTO extra;
    INSERT INTO media(content_type,content) VALUES ('application/pdf','invoice') RETURNING id INTO doc;
    INSERT INTO media(content_type,content) VALUES ('image/jpeg','example3') RETURNING id INTO hidden;
    INSERT INTO media_attachments(media_id,work_record_id,caption) VALUES
        (photo,recent,'Before removal'),(extra,prior,'Previous job'),(doc,recent,'Invoice'),
        (hidden,unrelated,'Other service'),(hidden,ongoing,'In progress'),(hidden,different,'Other car');
    ASSERT (SELECT count(*)=2 FROM pg_temp.history(car,oil));
    ASSERT (SELECT cardinality(visit_media_ids)=2 FROM pg_temp.history(car,oil) WHERE work_record_id=recent);
    ASSERT (SELECT count(*)=2 AND bool_and(media_id IN(photo,extra)) AND NOT bool_or(featured) FROM pg_temp.gallery(car,oil));
    ASSERT (SELECT count(*)=2 FROM pg_temp.history(car,brakes));
    ASSERT NOT EXISTS (SELECT FROM pg_temp.guide(car,brakes));
    PERFORM set_config('shadetree.user_id',editor::text,true);
    INSERT INTO media_attachments(media_id,service_guide_id,caption)
        VALUES(photo,guide,'Fastener locations') RETURNING id INTO link;
    UPDATE service_guides SET instructions='See the undertray photo.' WHERE id=guide;
    ASSERT (SELECT added_by=tech AND changed_by=editor FROM service_guides WHERE id=guide);
    ASSERT (SELECT count(*)=2 AND count(*) FILTER(WHERE featured)=1 FROM pg_temp.gallery(car,oil));
    SELECT * INTO STRICT sample FROM pg_temp.gallery(car,oil) WHERE featured;
    ASSERT sample.media_id=photo AND sample.caption='Fastener locations'
        AND sample.visits->0->>'caption'='Before removal' AND sample.visits->0->>'work_record_id'=recent::text;
    ASSERT (SELECT count(*)=2 FROM media_attachments WHERE media_id=photo);
    ASSERT (SELECT count(*)=4 FROM media);
    ASSERT NOT EXISTS (SELECT FROM pg_temp.gallery(car,brakes) WHERE featured);
    BEGIN
        INSERT INTO media_attachments(media_id,service_guide_id) VALUES(photo,guide);
        RAISE EXCEPTION 'Duplicate photo accepted';
    EXCEPTION WHEN unique_violation THEN NULL; END;
    BEGIN
        INSERT INTO media_attachments(media_id,service_guide_id,work_record_id) VALUES(extra,guide,recent);
        RAISE EXCEPTION 'Two targets accepted';
    EXCEPTION WHEN check_violation THEN NULL; END;
    UPDATE media_attachments SET deleted=now() WHERE id=link;
    ASSERT (SELECT caption='Before removal' AND NOT featured FROM pg_temp.gallery(car,oil) WHERE media_id=photo);
    UPDATE media_attachments SET deleted=NULL WHERE id=link;
    UPDATE work_records SET deleted=now() WHERE id=recent;
    ASSERT (SELECT jsonb_array_length(visits)=0 AND featured FROM pg_temp.gallery(car,oil) WHERE media_id=photo);
    UPDATE work_records SET deleted=NULL WHERE id=recent;
    UPDATE service_guides SET deleted=now() WHERE id=guide;
    ASSERT (SELECT count(*)=2 AND NOT bool_or(featured) FROM pg_temp.gallery(car,oil));
    UPDATE service_guides SET deleted=NULL WHERE id=guide;
    UPDATE media SET deleted=now() WHERE id=photo;
    ASSERT NOT EXISTS(SELECT FROM pg_temp.gallery(car,oil) WHERE media_id=photo);
    ASSERT (SELECT cardinality(media_ids)=0 FROM pg_temp.guide(car,oil));
    UPDATE media SET deleted=NULL WHERE id=photo;
    ASSERT (SELECT featured AND jsonb_array_length(visits)=1 FROM pg_temp.gallery(car,oil) WHERE media_id=photo);
END $trial$;
