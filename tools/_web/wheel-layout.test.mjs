import assert from 'node:assert/strict';
import test from 'node:test';
import {axle, destinations, equipmentGroups, layoutOf, layouts, tireMileage} from '../../internal/api/app/wheel-layout.js';

test('positions identify a layout even after a rotation', () => {
  for (const [name, positions] of Object.entries(layouts)) {
    const previous = positions.toReversed();
    const wheels = previous.map(last_position => ({last_position}));
    const fitted = positions.map(position => ({position}));
    assert.equal(layoutOf(previous), name);
    assert.deepEqual(destinations(wheels, fitted), {positions: previous, reuse: true});
    assert.deepEqual(destinations(wheels.map(() => ({})), fitted), {positions, reuse: false});
  }
  assert.equal(axle('right_rear_outer'), 'rear');
  assert.equal(axle('front'), 'front');
  assert.equal(axle('axle_2'), undefined);
  const custom = ['front', 'rear', 'sidecar'];
  assert.equal(layoutOf(custom), undefined);
  assert.deepEqual(destinations(custom.map(preferred_position => ({preferred_position})), []),
    {positions: custom, reuse: false});
  const wheels = ['front', 'rear', 'rear'].map(last_position => ({last_position}));
  assert.deepEqual(destinations(wheels, custom.map(position => ({position}))), {positions: custom, reuse: false});
});

test('a spare, a split set and a wheel elsewhere never become a complete stored set', () => {
  const road = {wheel_set_id: 'road', set_name: 'Road'};
  const front = {...road, position: 'front'};
  const rear = {...road, position: 'rear'};
  const rain = {wheel_set_id: 'rain', set_name: 'Rain'};
  const away = {wheel_set_id: 'other', elsewhere: true};
  const full = equipmentGroups([front, rear, rain, away]);
  assert.equal(full.name, 'Road');
  assert.deepEqual(full.stored, [[rain]]);
  assert.deepEqual(full.split, [[away]]);
  const spare = {position: 'rear'};
  const mixed = equipmentGroups([front, road, spare, rain]);
  assert.equal(mixed.name, 'Mixed fitment');
  assert.deepEqual(mixed.fitted, [front, spare]);
  assert.deepEqual(mixed.split, [[front, road]]);
  assert.deepEqual(equipmentGroups([]).stored, []);
});

test('mileage preserves zero, partial totals and the range across tires', () => {
  const old = {known_miles: 1200, known_km: 1931.2128};
  const fresh = {known_miles: 0};
  assert.equal(tireMileage([old, old], 'mi'), '1,200 mi per tire');
  assert.equal(tireMileage([old, fresh], 'mi'), '0–1,200 mi per tire');
  assert.equal(tireMileage([fresh], 'mi'), '0 mi on tire');
  assert.equal(tireMileage([{}, old], 'mi'), '1,200 mi recorded · partial · 1 tire unknown');
  assert.equal(tireMileage([{...old, incomplete: true}], 'km'), '1,931.2128 km recorded · partial');
  assert.equal(tireMileage([{}], 'mi'), 'Mileage unknown');
});
