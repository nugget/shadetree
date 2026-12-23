-- A change owns all installation endpoints. An edit never moves a
-- checkpoint to another vehicle or rewrites an existing tire pairing.
GRANT SELECT, INSERT (id,vehicle_id,name,notes), UPDATE (vehicle_id,name,notes,deleted)
    ON public.wheel_sets TO SESSION_USER;
GRANT SELECT, INSERT (id,wheel_set_id,name,make,model,size_designation,serial_number,retired_on,notes),
    UPDATE (wheel_set_id,name,make,model,size_designation,serial_number,retired_on,notes,deleted)
    ON public.wheels TO SESSION_USER;
GRANT SELECT, INSERT (id,name,make,model,size_designation,tin,retired_on,notes),
    UPDATE (name,make,model,size_designation,tin,retired_on,notes,deleted)
    ON public.tires TO SESSION_USER;
GRANT SELECT, INSERT (id,wheel_id,tire_id,work_record_service_id,mounted_on,dismounted_on,notes),
    UPDATE (work_record_service_id,mounted_on,dismounted_on,notes,deleted)
    ON public.tire_mountings TO SESSION_USER;
GRANT SELECT, INSERT (id,vehicle_id,work_record_id,service_id,wheel_set_id,performed_on,performed_at,time_zone,odometer_reading_id,notes),
    UPDATE (work_record_id,service_id,wheel_set_id,performed_on,performed_at,time_zone,odometer_reading_id,notes,deleted)
    ON public.wheel_changes TO SESSION_USER;
GRANT SELECT, INSERT (vehicle_id,position,wheel_id,tire_mounting_id,installed_change_id),
    UPDATE (removed_change_id,deleted) ON public.wheel_installations TO SESSION_USER;
GRANT SELECT ON public.wheel_installation_distances, public.tire_mileage TO SESSION_USER;
GRANT SELECT (tire_id,tire_mounting_id), INSERT (tire_id,tire_mounting_id)
    ON public.media_attachments TO SESSION_USER;
