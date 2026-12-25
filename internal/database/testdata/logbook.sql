CREATE FUNCTION pg_temp.entries(uuid,uuid)
RETURNS TABLE (id uuid, occurred_on date, occurred_at timestamptz, time_zone text, title text, body text, author_id uuid, event_id uuid, odometer_reading_id uuid, reading numeric, unit text, attachments jsonb)
LANGUAGE sql AS $sql$
-- Private logbook for vehicle $1. Optional $2 filters to one explicitly linked event.
-- Date-only entries on the same day are grouped after timed entries by convention.
SELECT l.id, l.occurred_on, l.occurred_at, l.time_zone, l.title, l.body,
       l.author_id, e.id AS event_id, o.id AS odometer_reading_id, o.reading, o.unit,
       coalesce((
           SELECT jsonb_agg(jsonb_build_object('attachment_id',a.id,'media_id',m.id,'caption',a.caption)
                            ORDER BY a.added,a.id)
           FROM public.media_attachments a
           JOIN public.media m ON m.id=a.media_id AND m.deleted IS NULL
           WHERE a.logbook_entry_id=l.id AND a.deleted IS NULL
       ),'[]'::jsonb) AS attachments
FROM public.logbook_entries l
JOIN public.vehicles v ON v.id=l.vehicle_id AND v.deleted IS NULL
LEFT JOIN public.events e ON e.id=l.event_id AND e.deleted IS NULL
LEFT JOIN public.odometer_readings o ON o.id=l.odometer_reading_id AND o.deleted IS NULL
WHERE l.vehicle_id=$1 AND l.deleted IS NULL AND ($2::uuid IS NULL OR e.id=$2)
ORDER BY l.occurred_on DESC,l.occurred_at DESC NULLS LAST,l.id DESC;
$sql$;

DO $trial$
DECLARE
    filer uuid; writer uuid; car uuid; other_car uuid; trip uuid; checkpoint uuid;
    story uuid; photo_entry uuid; photo uuid; link uuid; entry record;
BEGIN
    INSERT INTO public.users(username) VALUES('example_filer') RETURNING id INTO filer;
    INSERT INTO public.users(username) VALUES('example_writer') RETURNING id INTO writer;
    PERFORM set_config('shadetree.user_id',filer::text,true);
    INSERT INTO public.vehicles(display_name,acquired_on) VALUES('Test car','2020-01-01') RETURNING id INTO car;
    INSERT INTO public.vehicles(display_name) VALUES('Second car') RETURNING id INTO other_car;
    INSERT INTO public.events(kind,name,started_on) VALUES('road_trip','Test trip','2025-06-02') RETURNING id INTO trip;
    INSERT INTO public.event_vehicles(event_id,vehicle_id) VALUES(trip,car);
    INSERT INTO public.odometer_readings(vehicle_id,observed_on,reading,unit) VALUES(car,'2025-06-02',15000,'mi') RETURNING id INTO checkpoint;
    INSERT INTO public.logbook_entries(vehicle_id,occurred_on,body,author_id)
        VALUES(car,'1980-04-10','Family history',writer) RETURNING id INTO story;
    SELECT * INTO STRICT entry FROM pg_temp.entries(car,NULL);
    ASSERT entry.author_id=writer AND entry.occurred_on='1980-04-10' AND entry.occurred_at IS NULL
        AND entry.title IS NULL AND entry.reading IS NULL AND entry.event_id IS NULL;
    ASSERT (SELECT added_by=filer AND changed_by=filer FROM public.logbook_entries WHERE id=story);
    PERFORM set_config('shadetree.user_id',writer::text,true);
    UPDATE public.logbook_entries SET body=body WHERE id=story;
    ASSERT (SELECT changed_by=filer FROM public.logbook_entries WHERE id=story);
    UPDATE public.logbook_entries SET title='Early years' WHERE id=story;
    ASSERT (SELECT added_by=filer AND changed_by=writer AND author_id=writer FROM public.logbook_entries WHERE id=story);
    INSERT INTO public.logbook_entries(vehicle_id,occurred_on,occurred_at,time_zone,event_id,odometer_reading_id)
        VALUES(car,'2025-06-02','2025-06-03 01:00+00','America/Chicago',trip,checkpoint) RETURNING id INTO photo_entry;
    INSERT INTO public.logbook_entries(vehicle_id,occurred_on,body) VALUES(car,'2025-06-02','Separate same-day note');
    INSERT INTO public.media(content_type,content) VALUES('image/jpeg','synthetic placeholder') RETURNING id INTO photo;
    INSERT INTO public.media_attachments(media_id,event_id,caption) VALUES(photo,trip,'Event caption');
    INSERT INTO public.media_attachments(media_id,logbook_entry_id,caption)
        VALUES(photo,photo_entry,'Logbook caption') RETURNING id INTO link;
    SELECT * INTO STRICT entry FROM pg_temp.entries(car,trip);
    ASSERT entry.event_id=trip AND entry.odometer_reading_id=checkpoint AND entry.reading=15000 AND entry.unit='mi'
        AND entry.body='' AND entry.title IS NULL AND entry.author_id IS NULL
        AND entry.occurred_on=(entry.occurred_at AT TIME ZONE entry.time_zone)::date
        AND jsonb_array_length(entry.attachments)=1 AND entry.attachments->0->>'caption'='Logbook caption';
    ASSERT (SELECT count(*)=3 FROM pg_temp.entries(car,NULL));
    ASSERT NOT EXISTS (SELECT FROM pg_temp.entries(other_car,NULL));
    ASSERT NOT EXISTS (SELECT FROM public.work_record_services);
    BEGIN
        INSERT INTO public.logbook_entries(vehicle_id,occurred_on,event_id) VALUES(other_car,'2025-06-02',trip);
        RAISE EXCEPTION 'Accepted event on another vehicle';
    EXCEPTION WHEN foreign_key_violation THEN NULL; END;
    BEGIN
        INSERT INTO public.logbook_entries(vehicle_id,occurred_on,odometer_reading_id) VALUES(other_car,'2025-06-02',checkpoint);
        RAISE EXCEPTION 'Accepted odometer on another vehicle';
    EXCEPTION WHEN foreign_key_violation THEN NULL; END;
    BEGIN
        INSERT INTO public.media_attachments(media_id,logbook_entry_id) VALUES(photo,photo_entry);
        RAISE EXCEPTION 'Accepted duplicate link';
    EXCEPTION WHEN unique_violation THEN NULL; END;
    BEGIN
        INSERT INTO public.media_attachments(media_id,vehicle_id,logbook_entry_id) VALUES(photo,car,photo_entry);
        RAISE EXCEPTION 'Accepted two targets';
    EXCEPTION WHEN check_violation THEN NULL; END;
    UPDATE public.media_attachments SET deleted=now() WHERE id=link;
    ASSERT (SELECT attachments='[]'::jsonb FROM pg_temp.entries(car,trip));
    UPDATE public.media_attachments SET deleted=NULL WHERE id=link;
    UPDATE public.logbook_entries SET deleted=now() WHERE id=photo_entry;
    ASSERT NOT EXISTS(SELECT FROM pg_temp.entries(car,trip));
    ASSERT (SELECT count(*)=1 FROM public.media_attachments WHERE event_id=trip AND deleted IS NULL);
    UPDATE public.logbook_entries SET deleted=NULL WHERE id=photo_entry;
    UPDATE public.vehicles SET retired_on='2026-01-01' WHERE id=car;
    ASSERT (SELECT attachments->0->>'caption'='Logbook caption' FROM pg_temp.entries(car,trip));
    UPDATE public.vehicles SET deleted=now() WHERE id=car;
    ASSERT NOT EXISTS(SELECT FROM pg_temp.entries(car,NULL));
END $trial$;
