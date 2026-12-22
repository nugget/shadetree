CREATE FUNCTION pg_temp.deadlines(uuid,date)
RETURNS TABLE (id uuid,summary text,due_on date,review_on date,scheduled_for date,status text,impact text)
LANGUAGE sql AS $sql$
-- Bind $1 to a vehicle UUID and $2 to an inclusive local date chosen by the caller,
-- for example the end of the warning window or the last day of a planned event.
-- Includes overdue items. A deadline can matter even without an explicit event link.
-- Read vehicle_restrictions independently on every display. This is only the
-- deadline portion of the work list. Reviews and scheduled work have their own dates.
SELECT q.id, q.summary, q.due_on, q.review_on, q.scheduled_for, q.status, q.impact
FROM public.squawks q
JOIN public.vehicles v ON v.id=q.vehicle_id AND v.deleted IS NULL
WHERE q.vehicle_id=$1 AND q.deleted IS NULL AND q.closed IS NULL
  AND q.due_on <= $2::date
ORDER BY q.due_on, q.id;
$sql$;

DO $trial$
DECLARE
    tech uuid; editor uuid; car uuid; other_car uuid; driver uuid; passenger uuid;
    extinguisher uuid; visit uuid; hold uuid; item uuid; weekend_end date;
BEGIN
    INSERT INTO public.users(username) VALUES('technician') RETURNING id INTO tech;
    INSERT INTO public.users(username) VALUES('editor') RETURNING id INTO editor;
    PERFORM set_config('shadetree.user_id',tech::text,true);
    INSERT INTO public.vehicles(display_name) VALUES('Test track car') RETURNING id INTO car;
    INSERT INTO public.vehicles(display_name) VALUES('Other vehicle') RETURNING id INTO other_car;
    INSERT INTO public.events(vehicle_id,kind,name,planned_start_on,planned_finish_on)
        VALUES(car,'track_day','Sample weekend','2029-12-30','2030-01-01') RETURNING planned_finish_on INTO weekend_end;
    INSERT INTO public.squawks(vehicle_id,reported_by,summary,origin,status,due_on)
        VALUES(car,tech,'Driver harness','maintenance','monitoring','2029-12-31') RETURNING id INTO driver;
    INSERT INTO public.squawks(vehicle_id,reported_by,summary,origin,status,due_on)
        VALUES(car,tech,'Passenger harness','maintenance','monitoring','2030-06-30') RETURNING id INTO passenger;
    INSERT INTO public.squawks(vehicle_id,reported_by,summary,origin,status,due_on)
        VALUES(car,tech,'Extinguisher','maintenance','monitoring','2030-09-30') RETURNING id INTO extinguisher;
    INSERT INTO public.squawks(vehicle_id,reported_by,summary,due_on)
        VALUES(other_car,tech,'Other car deadline','2028-01-01');
    INSERT INTO public.squawks(vehicle_id,reported_by,summary)
        VALUES(car,tech,'No deadline');
    ASSERT NOT EXISTS (SELECT FROM pg_temp.deadlines(car,'2029-06-01'::date+90));
    ASSERT (SELECT array_agg(id)=ARRAY[driver] FROM pg_temp.deadlines(car,weekend_end));
    ASSERT (SELECT count(*)=0 FROM pg_temp.deadlines(car,'2029-12-30'));
    ASSERT (SELECT count(*)=1 FROM pg_temp.deadlines(car,'2029-12-31'));
    ASSERT (SELECT count(*)=2 FROM pg_temp.deadlines(car,'2030-06-30'));
    ASSERT NOT EXISTS (SELECT FROM public.vehicle_restrictions WHERE vehicle_id=car);
    PERFORM set_config('shadetree.user_id',editor::text,true);
    UPDATE public.squawks SET review_on='2029-10-01', scheduled_for='2029-11-15' WHERE id=driver;
    ASSERT (SELECT due_on='2029-12-31' AND changed_by=editor AND added_by=tech FROM public.squawks WHERE id=driver);
    UPDATE public.squawks SET due_on='2029-12-15' WHERE id=driver;
    ASSERT (SELECT review_on='2029-10-01' AND scheduled_for='2029-11-15' AND status='monitoring' FROM public.squawks WHERE id=driver);
    UPDATE public.squawks SET due_on=NULL WHERE id=driver;
    ASSERT NOT EXISTS (SELECT FROM pg_temp.deadlines(car,weekend_end));
    UPDATE public.squawks SET due_on='2029-12-31' WHERE id=driver;
    INSERT INTO public.work_records(vehicle_id,provider_kind,summary,completed_on)
        VALUES(car,'in_house','Both harnesses replaced','2029-11-15') RETURNING id INTO visit;
    INSERT INTO public.work_record_squawks(vehicle_id,work_record_id,squawk_id,outcome)
        VALUES(car,visit,driver,'Replaced'),(car,visit,passenger,'Replaced early');
    ASSERT (SELECT count(*)=2 FROM public.work_record_squawks WHERE work_record_id=visit);
    ASSERT (SELECT count(*)=3 FROM pg_temp.deadlines(car,'2030-09-30'));
    FOREACH item IN ARRAY ARRAY[driver,passenger] LOOP
        UPDATE public.squawks SET status='closed',closed=now(),closed_by=editor,disposition='service_performed' WHERE id=item;
        INSERT INTO public.squawk_updates(squawk_id,user_id,kind,notes) VALUES(item,editor,'closure','Replacement verified');
    END LOOP;
    ASSERT (SELECT array_agg(id)=ARRAY[extinguisher] FROM pg_temp.deadlines(car,'2030-09-30'));
    ASSERT (SELECT count(*)=2 FROM public.squawks WHERE id IN(driver,passenger) AND due_on IS NOT NULL);
    ASSERT NOT EXISTS(SELECT FROM public.service_schedules WHERE vehicle_id=car);
    INSERT INTO public.squawks(vehicle_id,reported_by,summary,impact,restriction,due_on)
        VALUES(car,tech,'Separate hold','restricted','Road use only','2031-01-01') RETURNING id INTO hold;
    ASSERT NOT EXISTS(SELECT FROM pg_temp.deadlines(car,weekend_end));
    ASSERT EXISTS(SELECT FROM public.vehicle_restrictions WHERE vehicle_id=car AND impact='restricted');
    UPDATE public.squawks SET deleted=now() WHERE id=hold;
    ASSERT NOT EXISTS(SELECT FROM pg_temp.deadlines(car,'2032-01-01') WHERE id=hold);
    ASSERT EXISTS(SELECT FROM public.vehicle_restrictions WHERE vehicle_id=car AND impact='restricted');
END $trial$;
