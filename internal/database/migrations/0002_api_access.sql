-- The database owner runs migrations. SESSION_USER is the login that
-- started the migration, even after SET LOCAL ROLE. Keep account and
-- credential changes, migration history and attribution fields protected.
GRANT USAGE ON SCHEMA public TO SESSION_USER;
GRANT SELECT (version, name) ON public.schema_migrations TO SESSION_USER;
GRANT SELECT (id, is_admin, disabled) ON public.users TO SESSION_USER;
GRANT SELECT (token_hash, user_id, revoked, expires)
    ON public.api_tokens TO SESSION_USER;
GRANT SELECT, INSERT (user_id, request_key, request_hash)
    ON public.api_writes TO SESSION_USER;
GRANT SELECT, INSERT (id, display_name, vehicle_type, make, model, "trim",
    model_year, vin, manufacturer_serial, first_in_service_on, notes, acquired_on,
    odometer_in_id, retired_on, odometer_out_id, plate, odometer_unit),
    UPDATE (display_name, vehicle_type, make, model, "trim", model_year, vin,
    manufacturer_serial, first_in_service_on, notes, acquired_on,
    odometer_in_id, retired_on, odometer_out_id, plate, odometer_unit)
    ON public.vehicles TO SESSION_USER;
