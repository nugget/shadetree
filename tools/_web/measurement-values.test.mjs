import assert from 'node:assert/strict';
import test from 'node:test';
import {decimalToken, odometerValue} from '../../internal/api/app/measurement-values.js';

test('measurements keep all significant digits and fractional places', () => {
  for (const [input, expected] of [
    ['0', '0'], ['.50', '0.50'], ['  +001.200 ', '1.200'], ['-.0250', '-0.0250'],
    ['9007199254740993.000', '9007199254740993.000'], ['-002', '-2']
  ]) assert.equal(decimalToken(input), expected);
  for (const input of ['', ' ', '.', '-.', 'NaN', 'Infinity', '1e5', '3,5', '4mm', '1.2.3']) {
    assert.equal(decimalToken(input), null);
  }
});

test('odometer input respects the stored whole and fractional limits', () => {
  assert.equal(odometerValue('0'), 0);
  assert.equal(odometerValue('00012.0500'), 12.05);
  assert.equal(odometerValue('9999999999.9999'), 9999999999.9999);
  for (const input of ['', '10000000000', '-1', '0.00001', '1e2']) assert.equal(odometerValue(input), null);
});
