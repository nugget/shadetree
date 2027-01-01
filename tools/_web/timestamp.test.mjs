import assert from 'node:assert/strict';
import test from 'node:test';
import {deviceTime, localTimes, savedTime} from '../../internal/api/app/timestamp.js';

test('opening time retains the local day and exact instant, even in the second occurrence of an hour', () => {
  for (const [utc, local] of [
    ['2026-01-01T07:59:59.987Z', '2025-12-31T23:59:59.987-08:00'],
    ['2026-11-01T09:30:00.123Z', '2026-11-01T01:30:00.123-08:00']
  ]) {
    const value = deviceTime(new Date(utc));
    assert.deepEqual(value, {day: local.slice(0, 10), at: local, zone: 'America/Los_Angeles'});
    assert.equal(Date.parse(value.at), Date.parse(utc));
  }
});

test('saved times keep the source day, offset and fractional seconds across devices', () => {
  for (const [utc, zone, local] of [
    ['2026-01-01T02:00:00.001234Z', '-05:00', '2025-12-31T21:00:00.001234-05:00'],
    ['2026-01-01T18:15:00Z', '+05:45', '2026-01-02T00:00:00+05:45'],
    ['2026-11-01T06:30:00.000001Z', 'America/Chicago', '2026-11-01T01:30:00.000001-05:00'],
    ['2026-11-01T07:30:00.9Z', 'America/Chicago', '2026-11-01T01:30:00.9-06:00'],
    ['2026-01-01T00:00:00Z', 'UTC', '2026-01-01T00:00:00+00:00'],
    ['2026-01-01T00:00:00Z', undefined, '2026-01-01T00:00:00+00:00']
  ]) {
    const day = local.slice(0, 10);
    assert.deepEqual(savedTime({observed_on: day, observed_at: utc, time_zone: zone}), {day, at: local, zone});
  }
});

test('a date alone stays editable, but an uncertain source clock stays read-only', () => {
  const day = '2026-01-01';
  const at = day + 'T02:00:00Z';
  for (const zone of ['Unknown/Zone', 'America/Chicago']) {
    assert.deepEqual(savedTime({observed_on: day, time_zone: zone}), {day, zone});
    assert.deepEqual(savedTime({observed_on: day, observed_at: at, time_zone: zone}), {day, at, zone, locked: true});
  }
});

test('manual time uses the chosen day, including midnight, skipped and repeated hours', () => {
  for (const [day, clock, offsets] of [
    ['2026-01-01', '00:00', ['-08:00']],
    ['2026-07-01', '13:05', ['-07:00']],
    ['2026-03-08', '02:30', []],
    ['2026-11-01', '01:30', ['-07:00', '-08:00']],
    ['2026-11-01', '02:30', ['-08:00']]
  ]) {
    const choices = localTimes(day, clock);
    assert.deepEqual(choices.map(value => value.at.slice(-6)), offsets);
    for (const {at} of choices) assert.equal(at.slice(0, 16), day + 'T' + clock);
  }
});
