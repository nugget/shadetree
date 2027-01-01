import assert from 'node:assert/strict';
import test from 'node:test';
import {decimalToken, measurementChoices, odometerValue, oilAnalysis, withinHundred} from '../../internal/api/app/measurement-values.js';

test('moisture and Shore A readings include both ends of the scale', () => {
  for (const token of ['0', '0.5', '60', '99.9999', '100.000']) assert.ok(withinHundred(token));
  for (const token of ['-1', '100.00000000000000001', '101']) assert.equal(withinHundred(token), false);
});

test('the pad control prefers an active thickness definition and reuses depth otherwise', () => {
  const depth = {name: 'Brake Pad Depth', id: 'depth', result_kind: 'numeric'};
  const thickness = {name: ' Brake Pad  Thickness ', id: 'thickness', result_kind: 'numeric'};
  const retired = {...thickness, inactive: true};
  for (const [catalog, expected] of [
    [[], [undefined]], [[depth], ['depth']], [[thickness], ['thickness']],
    [[depth, thickness], ['thickness']], [[retired, depth], ['depth']], [[retired], []]
  ]) {
    const pads = measurementChoices(catalog).filter(item => /pad/i.test(item.name));
    assert.deepEqual(pads.map(item => item.id), expected);
    assert.ok(pads.every(item => item.four && item.unit === 'mm' && item.name === 'Brake pad thickness'));
  }
});

test('exclude lab values from entry and keep distinct workshop checks', () => {
  for (const name of ['Engine Oil Copper', 'Engine Oil Viscosity at 100 °C', 'Engine oil total base number', 'Engine Oil Water']) {
    assert.ok(oilAnalysis(name));
  }
  const catalog = ['Engine Oil Copper', 'Engine oil pressure', 'Tire Pressure', 'Durometer', 'Brake fluid water content', 'Copper']
    .map(name => ({id: name, result_kind: 'numeric', name}));
  const choices = measurementChoices(catalog);
  assert.equal(choices.some(item => item.id === 'Engine Oil Copper'), false);
  assert.ok(choices.some(item => item.id === 'Engine oil pressure'));
  assert.ok(choices.some(item => item.id === 'Copper'));
  assert.ok(choices.some(item => item.id === 'Tire Pressure' && item.four && item.unit === 'psi'));
  assert.ok(choices.some(item => item.id === 'Durometer' && item.unit === 'Shore A'));
  assert.ok(choices.some(item => item.id === 'Brake fluid water content' && item.unit === '%'));
  assert.ok(choices.some(item => item.key === 'copper' && item.unit === 'ppm' && !item.id));
});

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
