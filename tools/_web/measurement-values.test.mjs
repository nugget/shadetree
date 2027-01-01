import assert from 'node:assert/strict';
import test from 'node:test';
import {
  correctedReadings, correctionMetric, decimalToken, distanceToken, measurementChoices, odometerValue, oilAnalysis,
  pressureIn, withinHundred, workshopCheck
} from '../../internal/api/app/measurement-values.js';

test('corrections use the recorded metric and keep each reading ID with its original wheel', () => {
  const metric = {name: 'Tread depth', id: 'depth', result_kind: 'numeric', inactive: true};
  const metrics = new Map([[metric.id, metric]]);
  const front = {metric_id: metric.id, id: 'first', position: 'front', unit: 'mm', value: '4.00'};
  const rear = {...front, id: 'second', position: 'rear', value: '0'};
  const grid = correctionMetric(metrics, [rear, front]);
  assert.equal(grid.key, 'tread');
  assert.equal(grid.id, metric.id);
  assert.deepEqual(correctedReadings([rear, front], [
    {position: 'front', value: '4.10'}, {position: 'rear', value: '0'}
  ]), [rear, {...front, value: '4.10'}]);
  assert.throws(() => correctedReadings([rear, front], [rear]), /Missing saved position/);
  for (const other of [
    {position: 'front'}, {point: 'Outer'}, {tire_id: 'linked'}, {unit: 'in'}, {notes: 'Inner edge'},
    {qualifier: '<'}, {qualifier: 'trace', value: undefined}, {metric_id: 'another'}
  ]) assert.equal(correctionMetric(metrics, [front, {...rear, ...other}]), undefined);
});

test('convert the cold pressure reference from its original unit to the gauge unit', () => {
  for (const [value, from, to, expected] of [
    [32, 'psi', 'bar', 2.20632], [32, 'psi', 'kPa', 220.63223],
    [2.50, 'bar', 'psi', 36.25943], [2.50, 'bar', 'kPa', 250],
    [225, 'kPa', 'bar', 2.25], [225, 'kPa', 'psi', 32.63349]
  ]) {
    assert.equal(Number(pressureIn(value, from, to).toFixed(5)), expected);
  }
});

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
    assert.ok(pads.every(item => item.complete && !item.tire && item.unit === 'mm' && item.name === 'Brake pad thickness'));
  }
});

test('tire checks share layouts and reuse active workshop definitions', () => {
  const metric = name => ({id: name, name, result_kind: 'numeric'});
  const catalog = ['Tire pressure', 'Tire hardness', ' Tread  Depth '].map(metric);
  const choices = measurementChoices(catalog).filter(item => item.tire);
  assert.deepEqual(choices.map(item => [item.id, !!item.complete]), [
    ['Tire pressure', true], ['Tire hardness', false], [' Tread  Depth ', false]
  ]);
  const tread = metrics => measurementChoices(metrics).filter(item => /tread/i.test(item.name)).map(item => item.id);
  assert.deepEqual(tread([]), [undefined]);
  assert.deepEqual(tread([...catalog, metric('Tire tread depth')]), ['Tire tread depth']);
  assert.deepEqual(tread([{...catalog[2], inactive: true}]), []);
});

test('one DEF choice keeps ranges, levels and confirmations distinct', () => {
  const {reports} = measurementChoices([]).find(item => item.key === 'def');
  assert.deepEqual(reports.map(item => [item.def_report, item.result_kind, item.unit]), [
    ['empty', 'numeric', undefined], ['restriction', 'numeric', undefined], ['level', 'numeric', '%'],
    ['warning', 'boolean', undefined], ['refill', 'boolean', undefined], ['cleared', 'boolean', undefined]
  ]);
  for (const item of reports) assert.equal(workshopCheck(item.name).key, 'def');
});

test('DEF reuses compatible definitions and leaves unrelated workshop readings alone', () => {
  const choices = measurementChoices([
    {id: 'old', name: 'DEF range to empty', result_kind: 'numeric', inactive: true},
    {id: 'range', name: ' DEF Range  TO EMPTY ', result_kind: 'numeric'},
    {id: 'retired', name: 'DEF level', result_kind: 'numeric', inactive: true},
    {id: 'liters', name: 'DEF refill', result_kind: 'numeric'},
    {id: 'clear', name: 'DEF warning cleared', result_kind: 'boolean'},
    {id: 'test', name: 'DEF concentration', result_kind: 'numeric'}
  ]);
  const {reports} = choices.find(item => item.key === 'def');
  assert.equal(reports.find(item => item.def_report === 'empty').id, 'range');
  assert.equal(reports.find(item => item.def_report === 'cleared').id, 'clear');
  assert.ok(!reports.some(item => ['level', 'refill'].includes(item.def_report)));
  assert.deepEqual(choices.filter(item => item.id).map(item => item.id), ['liters', 'test']);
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
  assert.ok(choices.some(item => item.id === 'Tire Pressure' && item.complete && item.tire));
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

test('DEF preserves the reported scale within the odometer precision limits', () => {
  assert.equal(distanceToken('0.0000'), '0.0000');
  assert.equal(distanceToken('00500.20'), '500.20');
  assert.equal(odometerValue('0'), 0);
  assert.equal(odometerValue('00012.0500'), 12.05);
  assert.equal(odometerValue('9999999999.9999'), 9999999999.9999);
  for (const input of ['', '10000000000', '-1', '0.00001', '1e2']) {
    assert.equal(distanceToken(input), null);
    assert.equal(odometerValue(input), null);
  }
});
