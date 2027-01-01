import assert from 'node:assert/strict';
import test from 'node:test';
import {vehicleInstruments} from '../../internal/api/app/indicators.js';

const report = Object.freeze({kind: 'empty', observed_on: '2026-04-11', value: 500, reported_unit: 'mi', reading: 12000, unit: 'mi'});
const vehicle = Object.freeze({squawks: [], observed_on: '2026-04-13', reading: 12120, unit: 'mi', def_report: report});

function compare(view, travel = 0, reminders = []) {
  const {lamps, outlook} = vehicleInstruments('car', view, {reminders, projected_on: '2026-08-26'}, travel);
  return {lamp: lamps.find(item => item.key === 'def'), outlook};
}

test('a dashboard warning stays lit when a trip reaches the estimate without any service rules', () => {
  for (const [travel, crossing] of [[0, false], [379, false], [380, true], [400, true]]) {
    const {lamp, outlook} = compare(vehicle, travel);
    assert.equal(lamp.state, 'open');
    assert.equal(lamp.mark, '');
    assert.equal(lamp.rules, undefined);
    assert.equal(lamp.estimate.endpoint, '12,500 mi');
    assert.equal(lamp.estimate.remaining, '380 mi');
    assert.equal(outlook.includes('Trip reaches the estimated limit'), crossing);
    assert.ok(!outlook.includes('Newly due'));
    assert.equal(lamp.report, report);
  }
  assert.match(compare(vehicle).outlook, /380 mi remaining/);
  assert.match(compare(vehicle, 379).outlook, /1 mi left after trip/);
  assert.match(compare({...vehicle, reading: 12500}, 400).outlook, /Estimated limit reached/);
});

test('compare mixed distance units before rounding the estimated endpoint', () => {
  // One mile ends at 1.609344 km. A rounded meter of 1.6093 km still falls short.
  const restriction = {...report, kind: 'restriction', reading: 0, unit: 'km', value: 1};
  const view = {...vehicle, unit: 'km', reading: 0.6093, def_report: restriction};
  const short = compare(view, 1);
  assert.equal(short.lamp.estimate.endpoint, '1.6093 km');
  assert.match(short.lamp.title, /restriction/);
  assert.doesNotMatch(short.outlook, /reaches/);
  assert.match(compare({...view, reading: 0.6094}, 1).outlook, /reaches/);
  const miles = {...vehicle, reading: 1, def_report: {...report, unit: 'km', reading: 0, value: 2}};
  assert.match(compare(miles, 1).outlook, /reaches/);
  const zero = {...report, value: 0};
  assert.match(compare({...vehicle, def_report: zero}).outlook, /Estimated limit reached/);
});

test('an active report cannot borrow an odometer or infer range from a percentage', () => {
  for (const view of [
    {...vehicle, reading: undefined}, {...vehicle, reading: 11999}, {...vehicle, observed_on: '2026-04-10'},
    {...vehicle, def_report: {...report, reading: undefined, value: 0}},
    {...vehicle, def_report: {...report, kind: 'level', reported_unit: '%', value: 0}},
    {...vehicle, def_report: {kind: 'warning'}}
  ]) {
    const {lamp, outlook} = compare(view, 15000);
    assert.equal(lamp.state, 'open');
    assert.equal(lamp.estimate.remaining, undefined);
    assert.match(outlook, /Distance estimate unavailable/);
  }
});

test('only vehicles with reports have a DEF lamp and service links stay distinct', () => {
  const custom = {service_id: 'service-id', indicator_png: 'mask', service_name: 'DEF', status: 'upcoming', projected_status: 'due'};
  const none = {...vehicle, def_report: undefined};
  assert.equal(compare(none).lamp, undefined);
  for (const view of [none, vehicle]) {
    const panel = vehicleInstruments('car', view, {reminders: [custom]}, 400);
    assert.equal(panel.lamps.find(item => item.key === 'service-id').href, '/app/vehicle/car/def-1');
    assert.match(panel.outlook, /Newly due · DEF/);
  }
  for (const kind of ['refill', 'cleared']) {
    const {lamp, outlook} = compare({...vehicle, def_report: {kind}}, 15000);
    assert.equal(lamp.state, 'idle');
    assert.equal(lamp.href, '/app/vehicle/car/def');
    assert.equal(lamp.estimate, undefined);
    assert.doesNotMatch(outlook, /DEF/);
  }
});
