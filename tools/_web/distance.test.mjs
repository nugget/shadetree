import assert from 'node:assert/strict';
import test from 'node:test';
import {distanceUnit, setDistanceUnit} from '../../internal/api/app/distance.js';

test('suggest a distance unit from the vehicle, then account, then current odometer', () => {
  for (const [vehicle, account, latest, expected] of [
    ['km', 'mi', 'mi', 'km'],
    ['mi', 'km', 'km', 'mi'],
    [undefined, 'mi', 'km', 'mi'],
    [undefined, 'km', undefined, 'km'],
    [undefined, undefined, 'km', 'km'],
    [undefined, undefined, undefined, '']
  ]) {
    assert.equal(distanceUnit({odometer_unit: vehicle}, {distance_unit: account}, latest && {unit: latest}), expected);
  }
});

test('reopening an editor without a default clears both segments', () => {
  const choices = [{value: 'mi'}, {value: 'km'}];
  for (const unit of ['mi', 'km', '']) {
    setDistanceUnit(choices, unit);
    assert.deepEqual(choices.filter(item => item.checked).map(item => item.value), unit ? [unit] : []);
  }
});
