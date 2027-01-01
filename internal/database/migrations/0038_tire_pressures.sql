-- Keep the manufacturer's unit and decimal scale. An unknown axle stays null.
ALTER TABLE public.vehicles
    ADD COLUMN front_tire_pressure numeric
        CHECK (front_tire_pressure > 0 AND front_tire_pressure < 10000 AND scale(front_tire_pressure) <= 4),
    ADD COLUMN rear_tire_pressure numeric
        CHECK (rear_tire_pressure > 0 AND rear_tire_pressure < 10000 AND scale(rear_tire_pressure) <= 4),
    ADD COLUMN tire_pressure_unit text CHECK (tire_pressure_unit IN ('psi', 'bar', 'kPa')),
    ADD COLUMN tire_pressure_source text,
    ADD CONSTRAINT vehicles_tire_pressures_check CHECK (
        (tire_pressure_unit IS NOT NULL) = (front_tire_pressure IS NOT NULL OR rear_tire_pressure IS NOT NULL)
        AND (tire_pressure_source IS NULL OR tire_pressure_unit IS NOT NULL)
    );

COMMENT ON COLUMN public.vehicles.front_tire_pressure IS
    'Manufacturer recommended cold pressure for the front tires, in tire_pressure_unit.';
COMMENT ON COLUMN public.vehicles.rear_tire_pressure IS
    'Manufacturer recommended cold pressure for the rear tires, in tire_pressure_unit.';
COMMENT ON COLUMN public.vehicles.tire_pressure_unit IS
    'Original pressure unit shared by the front and rear recommendations.';
COMMENT ON COLUMN public.vehicles.tire_pressure_source IS
    'Label or manual reference and conditions for the recommended pressures.';

GRANT INSERT (front_tire_pressure, rear_tire_pressure, tire_pressure_unit, tire_pressure_source),
      UPDATE (front_tire_pressure, rear_tire_pressure, tire_pressure_unit, tire_pressure_source)
    ON public.vehicles TO SESSION_USER;
