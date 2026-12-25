INSERT INTO public.users(id,username) VALUES ('00000000-0000-0000-0000-000000000001','example');
INSERT INTO public.vehicles(id,display_name) VALUES ('00000000-0000-0000-0000-000000000002','Test car'),('00000000-0000-0000-0000-000000000003','Other car');
INSERT INTO public.events(id,kind,name,started_on,finished_on)
 VALUES('00000000-0000-0000-0000-000000000004','track_day','Synthetic weekend','2026-05-02','2026-05-03');
INSERT INTO public.event_vehicles(event_id,vehicle_id)
 VALUES('00000000-0000-0000-0000-000000000004','00000000-0000-0000-0000-000000000002');
INSERT INTO public.metrics(id,name,result_kind) VALUES
 ('00000000-0000-0000-0000-000000000010','Pad thickness','numeric'),
 ('00000000-0000-0000-0000-000000000011','Crack connecting holes or reaching the edge observed','boolean'),
 ('00000000-0000-0000-0000-000000000012','Iron','numeric'),
 ('00000000-0000-0000-0000-000000000013','Copper','numeric'),
 ('00000000-0000-0000-0000-000000000014','Fluid water content','numeric');
