import assert from 'node:assert/strict';
import test from 'node:test';
import {coming, lamps, recentGroups, sameReminders} from '../../internal/api/app/indicators.js';

const empty = {squawks: [], open_work_count: 0};
const oil = {service_id: 'engine', indicator: 'oil', status: 'upcoming', projected_status: 'due'};
const filter = {service_id: 'filter', indicator: 'oil', status: 'overdue', projected_status: 'overdue'};

test('a projection can only add a comparison to the recorded reminders', () => {
  const rule = {service_schedule_id: 'engine', status: 'overdue', work_record_id: 'visit', due_odometer: 1000};
  const next = {projected_status: 'overdue', projected_on: '2027-01-01', ...rule};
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

test('symbols aggregate independent rules and keep present warnings lit', () => {
  const group = rules => lamps(rules, empty).find(lamp => lamp.key === 'oil');
  assert.equal(group([]).state, 'unset');
  assert.equal(group([oil]).state, 'future');
  assert.equal(group([oil, filter]).state, 'due');
  assert.deepEqual(group([filter, oil]).rules, [filter, oil]);
  assert.equal(coming(filter), false);
  assert.equal(coming(oil), true);
  assert.equal(group([{...oil, status: 'unknown', projected_status: 'unknown'}]).state, 'unknown');
});

test('a custom lamp follows the scheduled service on this vehicle', () => {
  const custom = {service_id: 'track', indicator_png: 'mask', service_name: 'Inspection', status: 'unknown'};
  const rows = lamps([custom, {...custom, status: 'due'}, {status: 'overdue'}], empty);
  assert.equal(rows.filter(lamp => lamp.key === 'track').length, 1);
  assert.equal(rows.find(lamp => lamp.key === 'track').state, 'due');
  assert.equal(rows.find(lamp => lamp.key === 'service').state, 'due');
  assert.equal(lamps([], empty).some(lamp => lamp.key === 'track'), false);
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
