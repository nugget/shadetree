import assert from 'node:assert/strict';
import test from 'node:test';
import {movePoint, neighbors, offset} from '../../internal/api/app/fill-distance.js';
import {tripCheck} from '../../internal/api/app/fill-trip.js';

test('nearby stops require usable fixes and a distance within 100 meters before rounding', () => {
  const center = {latitude: 0, longitude: 0};
  const close = {...movePoint(center, 0, 99.9), location_accuracy_m: 100};
  const loose = {...center, location_accuracy_m: 101};
  const stops = [close, {}, loose, movePoint(center, 100.1, 0), center];
  assert.deepEqual(neighbors(stops, center), [{fill: close, distance: 100}, {fill: center, distance: 0}]);
  assert.deepEqual(neighbors(stops, loose), []);
  assert.deepEqual(neighbors(stops, {}), []);
});

test('pin edits and nearby stops use the short distance across the date line', () => {
  const start = {latitude: 60, longitude: 179.9999};
  const point = movePoint(start, 40, -30);
  assert.ok(point.longitude < 0);
  assert.deepEqual(offset(start, point).map(Math.round), [40, -30]);
  assert.equal(neighbors([point], start)[0].distance, 50);
});

function fill(day, reading, time) {
  const filled_on = '2026-01-0' + day;
  return {filled_on, filled_at: time && filled_on + 'T' + time,
    odometer_reading: {observed_on: filled_on, unit: 'mi', reading}};
}

test('trip comparisons require an earlier fill and a reading from that day', () => {
  const date = fill(2, 0, '10:00:00Z');
  const earlier = fill(2, 100, '08:00:00Z');
  const later = fill(2, 130, '11:00:00Z');
  assert.equal(tripCheck([later, earlier], date, 'km', 170.9344).trip, '10 km');
  for (const records of [[later], [date], [fill(2, 90)], [{...earlier, odometer_reading: null}, earlier],
    [{...earlier, odometer_reading: {...earlier.odometer_reading, origin: 'synthetic'}}],
    [{...earlier, odometer_reading: fill(1, 50).odometer_reading}]]) {
    assert.equal(tripCheck(records, date, 'mi', 150).trip, undefined);
  }
});

const recent = [fill(7, 650), fill(6, 550), fill(5, 450), fill(4, 350)];
const check = (fills, value = 800, gap, typing) => tripCheck(fills, {filled_on: '2026-01-08'}, 'mi', value, gap, typing);

test('tied instants exclude both neighboring trips without bridging the gap', () => {
  const tied = [fill(3, 340, '08:00:00Z'), fill(3, 330, '02:00:00-06:00')];
  const timed = [fill(3, 250, '08:00:00Z'), fill(3, 150, '07:00:00Z')];
  const result = check([...recent, ...tied, fill(2, 320)]);
  assert.equal(result.warning, '');
  assert.match(result.baseline, /Typical trip 100 mi/);
  assert.doesNotMatch(check([...recent.slice(1), ...tied, fill(2, 320)]).baseline, /Typical trip/);
  assert.match(check([recent[3], ...timed, fill(2, 50)]).baseline, /Typical trip 100 mi/);
  assert.equal(check(tied).trip, undefined);
});

test('trip warnings distinguish gaps, incomplete digits, rollbacks and zero', () => {
  assert.match(check(recent, 900).warning, /long trip/);
  assert.equal(check(recent, 900, true).warning, '');
  assert.match(check(recent, 655).warning, /short trip/);
  assert.equal(check(recent, 6, false, true).warning, undefined);
  assert.match(check(recent, 6).warning, /Below/);
  assert.match(check([fill(7, 0)], 0).warning, /duplicate/);
  for (const flag of ['partial', 'fuel_economy_reset']) {
    assert.doesNotMatch(check([{...recent[0], [flag]: true}, ...recent.slice(1)]).baseline, /Typical trip/);
  }
});
