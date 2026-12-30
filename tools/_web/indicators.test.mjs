import assert from 'node:assert/strict';
import test from 'node:test';
import {coming, lampRows, lamps, recentGroups, registrationLamp, sameReminders, serviceIntervals} from '../../internal/api/app/indicators.js';

const empty = {squawks: [], open_work_count: 0};
const oil = {service_id: 'engine', indicator: 'oil', status: 'upcoming', projected_status: 'due'};
const filter = {service_id: 'filter', indicator: 'oil', status: 'overdue', projected_status: 'overdue'};

test('dashboard lamps fill the fewest rows with at most one extra lamp per row', () => {
  for (const [count, capacity, expected] of [
    [9, 10, [9]], [10, 10, [10]], [11, 10, [6, 5]], [12, 10, [6, 6]], [13, 10, [7, 6]],
    [13, 6, [5, 4, 4]], [14, 6, [5, 5, 4]], [13, 4, [4, 3, 3, 3]], [21, 10, [7, 7, 7]]
  ]) {
    assert.deepEqual(lampRows(count, capacity), expected);
  }
});

test('a projection can only add a comparison to the recorded reminders', () => {
  const rule = {service_schedule_id: 'engine', status: 'overdue', work_record_id: 'visit', due_odometer: 1000};
  const next = {projected_status: 'overdue', ...rule};
  assert.equal(sameReminders([rule], [next]), true);
  assert.equal(sameReminders([], []), true);
  assert.equal(sameReminders([rule], []), false);
  assert.equal(sameReminders([], [next]), false);
  for (const edit of [{service_schedule_id: 'other'}, {work_record_id: 'another'}, {due_odometer: 1100},
    {status: 'due'}, {completed_on: '2025-12-12'}]) {
    assert.equal(sameReminders([rule], [{...next, ...edit}]), false);
  }
  delete next.work_record_id;
  assert.equal(sameReminders([rule], [next]), false);
});

test('a first interval can project a history gap without counting work as due', () => {
  const rule = {indicator: 'oil', status: 'unknown', within_first_interval: true,
    first_interval_on: '2027-03-31', first_interval_odometer: 13000};
  const next = {...rule, projected_status: 'unknown', projected_history_gap: true};
  const group = (...rows) => lamps(rows, empty).find(lamp => lamp.key === 'oil');
  assert.equal(sameReminders([rule], [next]), true);
  assert.equal(sameReminders([rule], [{...next, within_first_interval: false}]), false);
  assert.equal(sameReminders([rule], [{...next, first_interval_odometer: 15000}]), false);
  assert.equal(sameReminders([rule], [{...next, first_interval_on: '2027-04-30'}]), false);
  assert.equal(coming(next), false);
  assert.equal(group(rule).state, 'upcoming');
  assert.equal(group(next).state, 'unknown');
  assert.equal(group(rule, {indicator: 'oil', status: 'unknown'}).state, 'unknown');
  assert.equal(group(next, oil).state, 'future');
  assert.equal(group(rule, filter).state, 'due');
});

test('symbols aggregate independent rules and keep present warnings lit', () => {
  const group = rules => lamps(rules, empty).find(lamp => lamp.key === 'oil');
  assert.equal(group([]).state, 'unset');
  assert.equal(group([oil]).state, 'future');
  assert.equal(group([oil, filter]).state, 'due');
  assert.deepEqual(group([filter, oil]).rules, [filter, oil]);
  assert.equal(coming(filter), false);
  assert.equal(coming(oil), true);
  const unknown = {...oil, status: 'unknown', projected_status: 'unknown'};
  assert.equal(group([unknown]).state, 'unknown');
  assert.equal(group([unknown, {...filter, status: 'upcoming', projected_status: 'upcoming'}]).state, 'unknown');
  assert.equal(group([unknown, oil]).state, 'future');
  assert.equal(group([unknown, filter]).state, 'due');
});

test('registration follows the confirmed renewal and distinguishes a warning from the deadline', () => {
  const car = {...empty, as_of: '2026-12-25', current_expires_on: '2026-12-31', renew_by: '2027-01-31'};
  for (const [date, state, status, newlyDue] of [
    ['2026-12-25', 'upcoming', 'upcoming', false],
    ['2026-12-31', 'upcoming', 'upcoming', false],
    ['2027-01-01', 'future', 'soon', false],
    ['2027-01-31', 'future', 'due', true],
    ['2027-02-01', 'future', 'overdue', true]
  ]) {
    const lamp = lamps([], car, date).find(item => item.key === 'registration');
    assert.equal(lamp.state, state, date);
    assert.equal(lamp.projected_status, status, date);
    assert.equal(coming(lamp), newlyDue, date);
  }
  const lit = registrationLamp({...car, as_of: '2027-01-01'}, '2027-02-01');
  assert.equal(lit.state, 'soon');
  assert.equal(coming(lit), true);
  for (const date of ['2027-01-31', '2027-02-01']) {
    const lamp = registrationLamp({...car, as_of: date}, '2027-03-01');
    assert.equal(lamp.state, 'due');
    assert.equal(coming(lamp), false);
  }
});

test('registration uses the term reminder, then the workshop lead, then 30 calendar days', () => {
  const car = {as_of: '2028-02-29', renew_by: '2028-03-30', coverage_status: 'unknown'};
  assert.equal(registrationLamp(car).state, 'soon');
  assert.equal(registrationLamp({...car, registration_warning_days: 29}).state, 'upcoming');
  assert.equal(registrationLamp({...car, registration_warning_days: 0}, '2028-03-29').state, 'upcoming');
  assert.equal(registrationLamp({...car, registration_warning_days: 0}, '2028-03-30').state, 'future');
  assert.equal(registrationLamp({...car, registration_warning_days: 0, remind_on: '2028-02-29'}).state, 'soon');
  assert.equal(registrationLamp({...car, remind_on: '2028-03-15'}).state, 'upcoming');
  assert.equal(registrationLamp({...car, as_of: car.renew_by, remind_on: '2028-04-01'}).state, 'due');
  assert.equal(registrationLamp({coverage_status: 'unknown'}).state, 'unknown');
  assert.equal(registrationLamp({coverage_status: 'no_record'}).state, 'unset');
  assert.equal(registrationLamp(empty, '2029-01-01').state, 'unset');
});

test('a custom lamp follows the scheduled service on this vehicle', () => {
  const custom = {service_id: 'track', indicator_png: 'mask', service_name: 'Spark Plug Replacement', status: 'unknown'};
  const rows = lamps([custom, {...custom, status: 'due'}, {status: 'overdue'}], empty);
  assert.equal(rows.filter(lamp => lamp.key === 'track').length, 1);
  const lamp = rows.find(lamp => lamp.slug === 'spark_plug_replacement');
  assert.equal(lamp.key, 'track');
  assert.equal(lamp.state, 'due');
  assert.equal(lamp.rules.length, 2);
  for (const fixed of rows.filter(item => !item.png)) assert.equal(fixed.slug, fixed.key === 'tires' ? 'wheels' : fixed.key);
  assert.equal(rows.find(lamp => lamp.key === 'service').state, 'due');
  assert.equal(lamps([], empty).some(lamp => lamp.key === 'track'), false);
});

test('custom links stay distinct from each other, fixed lamps and the optional wrench', () => {
  const cases = [
    ['Wheels', 'wheels-1'], ['Air filter', 'air_filter-1'], ['WORK', 'work-1'], ['Registration', 'registration-1'],
    ['Squawk', 'squawk-1'], ['Service', 'service-1'], ['⚙️', 'custom'],
    ['Inspect & clean', 'inspect_clean-1'], ['Inspect / clean', 'inspect_clean-2'],
    ['Inspect & clean', 'inspect_clean-3'], ['Inspect-clean 1', 'inspect_clean_1'],
    ['Révision #2 + 点検', 'révision_2_点検']
  ];
  const rules = cases.map(([service_name], i) => ({service_id: 'id-' + i, service_name, indicator_png: 'mask'}));
  for (const input of [rules, [...rules].reverse()]) {
    const panel = lamps(input, empty);
    assert.equal(new Set(panel.map(lamp => lamp.slug)).size, panel.length);
    for (const [i, rule] of rules.entries()) {
      assert.equal(panel.find(lamp => lamp.key === rule.service_id).slug, cases[i][1], rule.service_name);
    }
  }
});

test('a closed report still lights the restriction until explicitly released', () => {
  const report = {impact: 'restricted', closed: 'yesterday'};
  const panel = lamps([oil], {squawks: [report], open_work_count: 1});
  assert.equal(panel.find(lamp => lamp.key === 'squawk').state, 'hold');
  assert.equal(panel.find(lamp => lamp.key === 'work').state, 'open');
  const released = {...report, released: 'today', released_by: 'editor'};
  assert.equal(lamps([], {squawks: [released]}).find(lamp => lamp.key === 'squawk').state, 'open');
});

test('collapse adjacent fills without crossing work or omitting the end of a group', () => {
  const records = ['fuel', 'fuel', 'work', 'fuel', 'fuel', 'measurement'].map((kind, id) => ({kind, id}));
  const groups = recentGroups(records, 3);
  assert.deepEqual(groups.map(g => g.length), [2, 1, 2]);
  assert.deepEqual(groups.flat(), records.slice(0, 5));
});

test('historical intervals stay with one service and wait for unambiguous consecutive visits', () => {
  const recent = {...oil, completed_on: '2026-03-11', observed_on: '2026-03-11', reading: 100, unit: 'mi'};
  const first = {...oil, completed_on: '2026-03-01', observed_on: '2026-03-01', reading: 0, unit: 'mi'};
  const other = {...first, service_id: filter.service_id, completed_on: '2026-03-07'};
  const credits = [recent, other, first];
  assert.deepEqual([...serviceIntervals(credits)], [[recent, {days: 10, distance: 100}]]);
  assert.equal(serviceIntervals(credits, true).size, 0);
  assert.equal(serviceIntervals([...credits, {...first, reading: 12}]).size, 0);
  assert.equal(serviceIntervals([recent, ...credits]).size, 0);
  for (const change of [{reading: 101}, {unit: 'km'}, {reading: undefined}, {reading_origin: 'synthetic'},
    {observed_on: recent.observed_on}, {observed_on: '2026-03-12'}]) {
    const spans = serviceIntervals([recent, {...first, ...change}]);
    assert.deepEqual(spans.get(recent), {days: 10, distance: null});
  }
  assert.equal(serviceIntervals([recent, {...first, reading: 100}]).get(recent).distance, 0);
});
