import assert from 'node:assert/strict';
import test from 'node:test';
import {
  coming, foldedPrimary, lampColumns, recentGroups, registrationLamp, sameReminders, serviceIntervals,
  squawkState, vehicleInstruments, workLamps
} from '../../internal/api/app/indicators.js';

const empty = {squawks: [], open_work_count: 0};
const oil = {service_id: 'engine', service_name: 'Oil change', indicator: 'oil', status: 'upcoming', projected_status: 'due'};
const filter = {service_id: 'filter', indicator: 'oil', status: 'overdue', projected_status: 'overdue'};

test('dashboard lamps fill equal columns with empty cells at the end', () => {
  for (const [count, capacity, expected] of [
    [5, 1, 1], [7, 3, 3], [9, 10, 9], [10, 10, 10], [11, 10, 6], [12, 10, 6], [13, 10, 7],
    [13, 6, 5], [14, 6, 5], [13, 4, 4], [21, 10, 7]
  ]) {
    assert.equal(lampColumns(count, capacity), expected);
  }
});

test('folding vehicle links keeps Squawks at the end of the first row without changing the wide order', () => {
  const keys = ['details', 'fuel', 'costs', 'timeline', 'files', 'logbook', 'work', 'squawk'];
  const links = keys.map(key => ({key}));
  assert.deepEqual(foldedPrimary(links).map(item => item.key),
    ['details', 'timeline', 'work', 'squawk', 'fuel', 'costs', 'files', 'logbook']);
  assert.deepEqual(links.map(item => item.key), keys);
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
  const group = (...rows) => vehicleInstruments('car', empty, {reminders: rows}).lamps.find(lamp => lamp.key === 'oil');
  assert.equal(sameReminders([rule], [next]), true);
  assert.equal(sameReminders([rule], [{...next, within_first_interval: false}]), false);
  assert.equal(sameReminders([rule], [{...next, first_interval_odometer: 15000}]), false);
  assert.equal(sameReminders([rule], [{...next, first_interval_on: '2027-04-30'}]), false);
  assert.equal(coming(next), false);
  assert.equal(group(rule).state, 'upcoming');
  assert.equal(group(next).state, 'unknown');
  assert.equal(group(next).mark, '?');
  assert.equal(group(next).title, 'Oil · Check history at projection');
  assert.equal(group(rule, {indicator: 'oil', status: 'unknown'}).state, 'unknown');
  assert.equal(group(next, oil).state, 'future');
  assert.equal(group(rule, filter).state, 'due');
});

test('a service lamp suggests each due service once even when two schedules share it', () => {
  const reminders = [
    {...filter, service_name: 'Filter', source: 'owner', schedule_kind: 'fixed'},
    {...filter, service_name: 'Filter', source: 'manufacturer', schedule_kind: 'rolling'},
    {...oil, service_id: 'oil', service_name: 'Oil change', status: 'due'},
    {...oil, service_name: 'Future service', schedule_kind: 'one_time'},
    {...oil, service_id: 'gap', service_name: 'Missing history', status: 'unknown'},
    {...filter, service_id: 'pad', service_name: 'Pads', indicator: 'brakes'}
  ];
  const {lamps} = vehicleInstruments('car', empty, {reminders});
  const suggestion = key => lamps.find(item => item.key === key).suggestedWork;
  assert.deepEqual([...suggestion('oil').services], [['filter', 'Filter'], ['oil', 'Oil change']]);
  assert.equal(suggestion('oil').milestones, true);
  assert.deepEqual([...suggestion('brakes').services], [['pad', 'Pads']]);
  assert.equal(suggestion('brakes').milestones, false);
  assert.ok(!suggestion('coolant'));
  assert.ok(!suggestion('registration'));
});

test('symbols aggregate independent rules and keep present warnings lit', () => {
  const group = rules => vehicleInstruments('car', empty, {reminders: rules}).lamps.find(lamp => lamp.key === 'oil');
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
    const lamp = vehicleInstruments('car', car, {reminders: [], projected_on: date}).lamps.find(item => item.key === 'registration');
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
  const reminders = [custom, {...custom, status: 'due'}, {status: 'overdue'}];
  const rows = vehicleInstruments('car', empty, {reminders}).lamps;
  assert.equal(rows.filter(lamp => lamp.key === 'track').length, 1);
  const lamp = rows.find(lamp => lamp.slug === 'spark_plug_replacement');
  assert.equal(lamp.key, 'track');
  assert.equal(lamp.state, 'due');
  assert.equal(lamp.rules.length, 2);
  for (const fixed of rows.filter(item => !item.png)) assert.equal(fixed.slug, fixed.key === 'tires' ? 'wheels' : fixed.key);
  assert.equal(rows.find(lamp => lamp.key === 'service').state, 'due');
  assert.equal(vehicleInstruments('car', empty, {reminders: []}).lamps.some(lamp => lamp.key === 'track'), false);
});

test('custom links stay distinct from each other, fixed lamps and the optional wrench', () => {
  const cases = [
    ['Wheels', 'wheels-1'], ['Air filter', 'air_filter-1'], ['WORK', 'work-1'], ['Registration', 'registration-1'],
    ['Squawks', 'squawks-1'], ['Service', 'service-1'], ['⚙️', 'custom'],
    ['Fuel', 'fuel-1'], ['Timeline', 'timeline-1'], ['Schedule', 'schedule-1'], ['Edit', 'edit-1'],
    ['Services', 'services-1'], ['Details', 'details-1'], ['Logbook', 'logbook-1'], ['Files', 'files-1'],
    ['Inspect & clean', 'inspect_clean-1'], ['Inspect / clean', 'inspect_clean-2'],
    ['Inspect & clean', 'inspect_clean-3'], ['Inspect-clean 1', 'inspect_clean_1'],
    ['Révision #2 + 点検', 'révision_2_点検']
  ];
  const rules = cases.map(([service_name], i) => ({service_id: 'id-' + String(i).padStart(2, '0'), service_name, indicator_png: 'mask'}));
  for (const input of [rules, [...rules].reverse()]) {
    const panel = vehicleInstruments('car', empty, {reminders: input}).lamps;
    assert.equal(new Set(panel.map(lamp => lamp.slug)).size, panel.length);
    for (const [i, rule] of rules.entries()) {
      const lamp = panel.find(item => item.key === rule.service_id);
      assert.equal(lamp.slug, cases[i][1], rule.service_name);
      assert.equal(lamp.href, '/app/vehicle/car/' + encodeURIComponent(cases[i][1]));
    }
  }
});

test('a vehicle keeps its destinations while waiting for reminders', () => {
  const waiting = vehicleInstruments('car', {...empty, open_work_count: 1, in_progress_work_count: 1});
  assert.equal(waiting.reminders, undefined);
  assert.equal(waiting.outlook, undefined);
  assert.equal(waiting.work.state, 'open');
  assert.equal(waiting.work.href, '/app/vehicle/car/work');
  assert.equal(waiting.squawks.controls, undefined);
  const wheels = waiting.lamps.find(item => item.key === 'tires');
  assert.equal(wheels.href, '/app/vehicle/car/wheels');
  assert.equal(wheels.heading, 'Wheels and Tires');
  assert.equal(wheels.history.kind, 'wheels');
  const confirmed = vehicleInstruments('car', empty, {reminders: []});
  assert.equal(confirmed.outlook, 'No active service reminders');
  assert.deepEqual(confirmed.lamps.map(item => item.href), waiting.lamps.map(item => item.href));
});

test('look ahead lists newly due services even on a lamp that is already lit', () => {
  const reminders = Object.freeze([Object.freeze({...oil})]);
  const panel = vehicleInstruments('car', empty, {reminders});
  const lamp = panel.lamps.find(item => item.key === 'oil');
  assert.equal(lamp.status, 'upcoming');
  assert.equal(lamp.projected_status, 'due');
  assert.equal(lamp.state, 'future');
  assert.equal(lamp.mark, '+');
  assert.equal(lamp.title, 'Oil · Coming due');
  assert.equal(lamp.controls, 'reminders');
  const shared = vehicleInstruments('car', empty, {reminders: [...reminders, filter]});
  const current = shared.lamps.find(item => item.key === 'oil');
  assert.equal(current.title, 'Oil · Due now');
  assert.equal(current.mark, '');
  assert.equal(shared.outlook, 'Newly due · Oil change');
  assert.deepEqual(lamp.rules, [oil]);
});

test('job lamps select local sections and use the same warning text as vehicle lamps', () => {
  const report = {impact: 'restricted', closed: 'yesterday'};
  const vehicle = vehicleInstruments('car', {squawks: [report]});
  const lamps = workLamps(squawkState([report]));
  assert.deepEqual(lamps.map(item => [item.key, item.controls]), [
    ['job', 'job'], ['journal', 'activity'], ['photos', 'photos'], ['odometer', 'odometer'], ['squawk', 'squawk']
  ]);
  assert.equal(lamps[0].icon, 'work');
  assert.ok(lamps.every(item => !item.href));
  assert.equal(lamps.at(-1).title, 'Squawks · Driving restriction');
  assert.equal(vehicle.squawks.title, 'Squawks · Driving restriction · Show active squawks');
  assert.equal(vehicle.squawks.controls, 'active-squawks');
});

test('only an explicit release clears a restriction and only closure clears the open request', () => {
  const report = {impact: 'restricted', closed: 'yesterday'};
  const released = {impact: 'restricted', released: 'today', released_by: 'editor'};
  for (const [squawks, expected] of [
    [[], 'idle'], [[report], 'hold'], [[{...report, released: 'today'}], 'hold'],
    [[{...report, released_by: 'editor'}], 'hold'], [[released], 'open'],
    [[{...released, closed: 'yesterday'}], 'idle'], [[{impact: 'grounded'}], 'hold']
  ]) {
    assert.equal(squawkState(squawks), expected);
    assert.equal(vehicleInstruments('car', {squawks}).squawks.state, expected);
  }
});

test('later job pages keep the strongest warning until the list is reloaded', () => {
  const closed = [{closed: 'yesterday'}];
  const open = [{impact: 'none'}];
  const restricted = [{impact: 'grounded'}];
  for (const pages of [[closed, open, restricted], [restricted, open, closed], [open, restricted, closed]]) {
    assert.equal(pages.reduce((state, page) => squawkState(page, state), 'idle'), 'hold');
  }
  assert.equal(squawkState(closed, squawkState(open)), 'open');
  assert.equal(squawkState(closed), 'idle');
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

test('work and squawks have independent warnings and a stable place among vehicle links', () => {
  for (const [started, reports, work, squawk] of [
    [0, [], 'idle', 'idle'], [1, [], 'open', 'idle'], [0, [{}], 'idle', 'open'],
    [1, [{}], 'open', 'open'], [0, [{closed: true, impact: 'restricted'}], 'idle', 'hold']
  ]) {
    const panel = vehicleInstruments('car', {open_work_count: 1, in_progress_work_count: started, squawks: reports});
    const {primary} = panel;
    assert.deepEqual(primary.map(item => item.key), ['details', 'fuel', 'costs', 'timeline', 'files', 'logbook', 'work', 'squawk']);
    assert.deepEqual(primary.slice(-2).map(item => item.state), [work, squawk]);
    const all = [...primary, ...panel.lamps];
    assert.equal(new Set(all.map(item => item.href)).size, all.length);
    assert.equal(new Set(all.map(item => item.key)).size, all.length);
  }
});
