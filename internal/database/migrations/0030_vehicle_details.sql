-- Existing names and notes remain as imported. Fill in build details from evidence.
ALTER TABLE public.vehicles
    ADD COLUMN generation_code text,
    ADD COLUMN body_style text,
    ADD COLUMN original_market text,
    ADD COLUMN build_year smallint,
    ADD COLUMN build_month smallint,
    ADD COLUMN steering_position text,
    ADD COLUMN brake_package text,
    ADD COLUMN option_codes text,
    ADD COLUMN engine text,
    ADD COLUMN engine_code text,
    ADD COLUMN engine_serial text,
    ADD COLUMN displacement_cc integer,
    ADD COLUMN fuel_type text,
    ADD COLUMN transmission text,
    ADD COLUMN transmission_code text,
    ADD COLUMN transmission_serial text,
    ADD COLUMN drive_type text,
    ADD COLUMN axle_code text,
    ADD COLUMN paint_name text,
    ADD COLUMN paint_code text,
    ADD COLUMN interior_trim text,
    ADD COLUMN interior_trim_code text,
    ADD COLUMN roof_color text,
    ADD COLUMN roof_code text;

COMMENT ON COLUMN public.vehicles.generation_code IS
    'Manufacturer designation for the generation or chassis series.';
COMMENT ON COLUMN public.vehicles.body_style IS
    'Factory body style.';
COMMENT ON COLUMN public.vehicles.original_market IS
    'Market for which the vehicle was built.';
COMMENT ON COLUMN public.vehicles.build_year IS
    'Calendar year of manufacture, independent of model year.';
COMMENT ON COLUMN public.vehicles.build_month IS
    'Month of manufacture, from 1 to 12 when the build year is known.';
COMMENT ON COLUMN public.vehicles.steering_position IS
    'Original steering position.';
COMMENT ON COLUMN public.vehicles.brake_package IS
    'Factory brake package.';
COMMENT ON COLUMN public.vehicles.option_codes IS
    'Factory option codes as printed, including leading zeros and line breaks.';
COMMENT ON COLUMN public.vehicles.engine IS
    'Factory engine description or family.';
COMMENT ON COLUMN public.vehicles.engine_code IS
    'Factory engine type code.';
COMMENT ON COLUMN public.vehicles.engine_serial IS
    'Original engine serial number.';
COMMENT ON COLUMN public.vehicles.displacement_cc IS
    'Total factory engine displacement in cubic centimeters.';
COMMENT ON COLUMN public.vehicles.fuel_type IS
    'Original fuel or energy source.';
COMMENT ON COLUMN public.vehicles.transmission IS
    'Factory transmission description.';
COMMENT ON COLUMN public.vehicles.transmission_code IS
    'Factory transmission type code.';
COMMENT ON COLUMN public.vehicles.transmission_serial IS
    'Original transmission serial number.';
COMMENT ON COLUMN public.vehicles.drive_type IS
    'Original drive layout.';
COMMENT ON COLUMN public.vehicles.axle_code IS
    'Factory axle or differential code.';
COMMENT ON COLUMN public.vehicles.paint_name IS
    'Factory exterior paint name, independent of display color.';
COMMENT ON COLUMN public.vehicles.paint_code IS
    'Factory exterior paint code.';
COMMENT ON COLUMN public.vehicles.interior_trim IS
    'Factory interior trim.';
COMMENT ON COLUMN public.vehicles.interior_trim_code IS
    'Factory interior trim code.';
COMMENT ON COLUMN public.vehicles.roof_color IS
    'Original roof or convertible top color.';
COMMENT ON COLUMN public.vehicles.roof_code IS
    'Factory roof or convertible top code.';

GRANT INSERT (
    generation_code, body_style, original_market, build_year, build_month,
    steering_position, brake_package, option_codes, engine, engine_code,
    engine_serial, displacement_cc, fuel_type, transmission,
    transmission_code, transmission_serial, drive_type, axle_code, paint_name,
    paint_code, interior_trim, interior_trim_code, roof_color, roof_code),
    UPDATE (
    generation_code, body_style, original_market, build_year, build_month,
    steering_position, brake_package, option_codes, engine, engine_code,
    engine_serial, displacement_cc, fuel_type, transmission,
    transmission_code, transmission_serial, drive_type, axle_code, paint_name,
    paint_code, interior_trim, interior_trim_code, roof_color, roof_code)
    ON public.vehicles TO SESSION_USER;
