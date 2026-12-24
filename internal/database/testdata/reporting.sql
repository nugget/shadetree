DO $test$
DECLARE
    today date := (SELECT evaluated_on FROM workshop_calendar);
    car uuid;
    visit uuid;
    fill uuid;
BEGIN
    INSERT INTO vehicles(display_name) VALUES ('Example car') RETURNING id INTO car;
    INSERT INTO fuel_fills(vehicle_id, filled_on, volume, volume_unit, currency, cost)
        VALUES (car, '2026-01-01', 25.0000, 'L', 'CAD', 42.50) RETURNING id INTO fill;
    ASSERT (SELECT unit_price = 1.70 AND currency = 'CAD' AND volume_unit = 'L'
            FROM fuel_fill_prices WHERE fuel_fill_id = fill);
    ASSERT (SELECT NOT partial AND NOT fuel_economy_reset FROM fuel_fills WHERE id = fill);
    UPDATE fuel_fills SET deleted = now() WHERE id = fill;
    ASSERT NOT EXISTS (SELECT FROM fuel_fill_prices WHERE fuel_fill_id = fill);

    -- Buying the next term early extends coverage through a continuous run only.
    INSERT INTO registrations(vehicle_id, starts_on, expires_on) VALUES
        (car, today - 30, today),
        (car, today + 1, today + 365),
        (car, today + 367, today + 730);
    ASSERT (SELECT coverage_status = 'current' AND current_expires_on = today
            AND renew_by = today + 365 FROM registration_renewals WHERE vehicle_id = car);

    -- A partially entered split must never inflate or hide the visit total.
    INSERT INTO work_records(vehicle_id, provider_kind, summary, cost, currency)
        VALUES (car, 'external', 'Example visit', 100, 'USD') RETURNING id INTO visit;
    INSERT INTO work_record_splits(work_record_id, work_kind, amount, expected)
        VALUES (visit, 'maintenance', 70, true);
    ASSERT (SELECT split_status = 'unbalanced' AND cost = 100 FROM work_costs WHERE work_record_id = visit);
    INSERT INTO work_record_splits(work_record_id, work_kind, amount, expected)
        VALUES (visit, 'repair', 30, false);
    ASSERT (SELECT count(*) = 2 AND sum(cost) = 100 AND bool_and(split_status = 'split')
            FROM work_costs WHERE work_record_id = visit);
END
$test$;
