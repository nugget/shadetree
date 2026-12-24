import assert from 'node:assert/strict';
import test from 'node:test';
import {mergeOrder, sortVehicles} from '../../internal/api/app/vehicle-order.js';

test('sort modes rank visible vehicles, leaving the rest in name order', () => {
  const fleet = Object.freeze([
    {id: 'a', display_name: 'Van'}, {id: 'b', display_name: 'Coupe'}, {id: 'c', display_name: 'Roadster'}
  ]);
  const history = Object.freeze(['missing', 'c', 'a']);
  const vehicle_order = Object.freeze(['a', 'retired']);
  for (const [vehicle_sort, expected] of [
    ['custom', ['a', 'b', 'c']], ['recent', ['c', 'a', 'b']], ['alphabetical', ['b', 'c', 'a']]
  ]) {
    const sorted = sortVehicles(fleet, {vehicle_sort, vehicle_order}, history);
    assert.deepEqual(sorted.map(v => v.id), expected);
    assert.deepEqual(sortVehicles(fleet, {vehicle_sort, vehicle_order: []}).map(v => v.id), ['b', 'c', 'a']);
  }
});

test('reordering keeps hidden positions and appends remaining active vehicles', () => {
  const saved = Object.freeze(['retired', 'a', 'missing', 'b']);
  assert.deepEqual(mergeOrder(saved, ['c', 'b', 'a']), ['retired', 'c', 'missing', 'b', 'a']);
  assert.deepEqual(mergeOrder(saved, []), saved);
  assert.deepEqual(mergeOrder([], ['a', 'b']), ['a', 'b']);
});
