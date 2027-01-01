import assert from 'node:assert/strict';
import test from 'node:test';
import {calendar, count, duration, fileSize, instant, meter, money, monthHeading, quantity, rangeLabel,
  roles, sourceInstant, wallTime, unitPrice, vehicleDescriptions, volume} from '../../internal/api/app/format.js';

test('vehicle descriptions shed whole fields in order of importance', () => {
  const vehicle = {display_name: 'Shop truck', model_year: 2021, make: 'Example', model: 'Long Bed',
    trim: 'Crew Cab', generation_code: 'X2'};
  assert.deepEqual(vehicleDescriptions(vehicle), [
    '2021 Example Long Bed Crew Cab · X2', '2021 Example Long Bed Crew Cab',
    '2021 Example Long Bed', 'Example Long Bed', 'Long Bed'
  ]);
  for (const [fields, choices] of [
    [{display_name: 'Shop truck'}, []],
    [{model_year: 2021}, ['2021']],
    [{generation_code: ' X2 '}, ['X2']],
    [{make: 'Example', model: 'Long Bed', generation_code: ' X2 '}, ['Example Long Bed · X2', 'Example Long Bed', 'Long Bed']],
    [{display_name: 'Shop X2', model: 'Example', generation_code: 'x2'}, ['Example']],
    [{model: 'Example X2', generation_code: 'X2'}, ['Example X2']],
    [{model: 'Example X20', generation_code: 'X2'}, ['Example X20 · X2', 'Example X20']],
    [{display_name: 'Long bed', make: 'Example', model: 'Long Bed'}, ['Example Long Bed']],
    [{display_name: ' EXAMPLE  Long Bed ', make: 'Example', model: 'Long Bed'}, []]
  ]) assert.deepEqual(vehicleDescriptions(fields), choices);
});

test('zero is known and optional values stay absent', () => {
  assert.equal(meter({reading: 0, unit: 'mi'}), '0 mi');
  assert.equal(meter({}), '');
  assert.equal(meter({reading: 0, unit: 'mi', origin: 'observed'}), '0 mi');
  assert.equal(meter({reading: 0, unit: 'mi', origin: 'reported'}), '0 mi (reported)');
  assert.equal(meter({reading: 100, unit: 'km', reading_origin: 'synthetic'}), '100 km (synthetic)');
  assert.equal(volume({volume: 0, volume_unit: 'gal_us'}), '0 US gal');
  assert.equal(volume({}), '');
  assert.equal(money(0, 'USD'), '0.00 USD');
  assert.equal(money(null, 'USD'), '');
  assert.equal(unitPrice(null, 'USD', 'L'), '');
  assert.equal(calendar(null), 'Undated');
  assert.equal(sourceInstant(undefined), '');
});

test('display precision, units, labels and counts', () => {
  assert.equal(quantity(12000.5, 'km'), '12,000.5 km');
  assert.equal(money(12.5), '12.50');
  assert.equal(unitPrice(1.2345, 'GBP', 'gal_imperial'), '1.2345 GBP/imp gal');
  assert.equal(fileSize(1), '1 byte');
  assert.equal(fileSize(1000), '1,000 bytes');
  assert.equal(count(0, 'record'), '0 records');
  assert.equal(count(1, 'record'), '1 record');
  assert.equal(rangeLabel(951, 1000, 1010), '951–1,000 of 1,010');
  assert.equal(roles.admin, 'Administrator');
});

test('filing times follow the browser, source dates and offsets follow the record', () => {
  const midnight = '2026-01-01T00:15:00Z';
  assert.equal(calendar('2026-01-01'), 'Jan 1, 2026');
  assert.equal(monthHeading('2026-01-01', false), 'January 2026');
  assert.equal(monthHeading(midnight, true), 'December 2025');
  assert.match(instant(midnight), /Dec 31, 2025/);
  assert.match(sourceInstant(midnight, '-06:00'), /Dec 31, 2025.*6:15:00.*UTC-06:00/);
  assert.match(sourceInstant(midnight, '+05:30'), /Jan 1, 2026.*5:45:00.*UTC\+05:30/);
  assert.match(sourceInstant(midnight, 'America/Chicago'), /Dec 31, 2025.*GMT-06:00/);
  assert.match(sourceInstant('2026-07-01T00:15:00Z', 'America/Chicago'), /Jun 30, 2026.*GMT-05:00/);
  assert.match(sourceInstant(midnight, 'Unknown/Zone'), /Jan 1, 2026.*UTC/);
  assert.match(wallTime('2026-01-01', '2026-01-01T00:15:00+08:00'), /Jan 1, 2026.*12:15/);
});

test('uptime shows its two largest units', () => {
  assert.equal(duration(null), '');
  assert.equal(duration(0), 'less than a minute');
  assert.equal(duration(59), 'less than a minute');
  assert.equal(duration(60), '1 minute');
  assert.equal(duration(3600), '1 hour');
  assert.equal(duration(3 * 3600 + 120 + 5), '3 hours, 2 minutes');
  assert.equal(duration(86400 + 59), '1 day');
  assert.equal(duration(2 * 86400 + 3600 + 61), '2 days, 1 hour');
});
