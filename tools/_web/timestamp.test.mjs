import assert from 'node:assert/strict';
import test from 'node:test';
import {deviceTime, localTimes} from '../../internal/api/app/timestamp.js';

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
