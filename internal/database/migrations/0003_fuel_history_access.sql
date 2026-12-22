-- Keep the original vehicle, record ID, withdrawal and attribution fields
-- out of corrections. Retry receipts supply IDs for standalone records.
GRANT SELECT, INSERT (id, vehicle_id, observed_on, observed_at, time_zone, reading, unit),
    UPDATE (observed_on, observed_at, time_zone, reading, unit)
    ON public.odometer_readings TO SESSION_USER;

GRANT SELECT, INSERT (id, vehicle_id, odometer_reading_id, filled_on, filled_at,
    time_zone, volume, volume_unit, cost, currency, partial, fuel_economy_reset,
    fuel_grade, station, brand, latitude, longitude, location_accuracy_m,
    location_source, temperature_c, elevation_m, payment_source, payment_wallet,
    card_present, notes),
    UPDATE (odometer_reading_id, filled_on, filled_at, time_zone, volume, volume_unit,
    cost, currency, partial, fuel_economy_reset, fuel_grade, station, brand,
    latitude, longitude, location_accuracy_m, location_source, temperature_c,
    elevation_m, payment_source, payment_wallet, card_present, notes)
    ON public.fuel_fills TO SESSION_USER;

GRANT SELECT ON public.fuel_fill_prices TO SESSION_USER;
