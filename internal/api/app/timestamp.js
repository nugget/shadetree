import {browserZone, offsetClock, sourceInstant, wallTime} from './format.js';

// Keep the local calendar day and subsecond ordering of quick successive
// readings. The zone alone cannot distinguish two occurrences of a clock time.
export function deviceTime(date = new Date()) {
  const offset = -date.getTimezoneOffset();
  const pad = n => String(n).padStart(2, '0');
  const suffix = (offset < 0 ? '-' : '+') + pad(Math.floor(Math.abs(offset) / 60)) + ':' + pad(Math.abs(offset) % 60);
  const local = new Date(+date + offset * 60000).toISOString().slice(0, -1);
  return {day: local.slice(0, 10), at: local + suffix, zone: browserZone() || suffix};
}

function sourceOffset(when, zone) {
  if (!zone) return '+00:00';
  if (/^[+-]\d\d:\d\d$/.test(zone)) return zone;
  try {
    const format = new Intl.DateTimeFormat('en-US', {timeZone: zone, timeZoneName: 'longOffset'});
    const name = format.formatToParts(when).find(part => part.type === 'timeZoneName')?.value;
    return name === 'GMT' ? '+00:00' : name?.match(/^GMT([+-]\d\d:\d\d)$/)?.[1];
  } catch (error) {
    if (!(error instanceof RangeError)) throw error;
    // A zone known to the workshop may be unavailable in this browser.
  }
}

// Resolve the offset at the saved instant, including repeated hours.
// Copy the original fraction because JavaScript dates lose microseconds.
export function savedTime({observed_on: day, observed_at: at, time_zone: zone}) {
  if (!at) return {day, zone};
  const when = new Date(at);
  const offset = sourceOffset(when, zone);
  const local = offset && offsetClock(when, offset).toISOString().slice(0, 19);
  if (!local || local.slice(0, 10) !== day) return {day, at, zone, locked: true};
  const fraction = at.match(/\.\d+/)?.[0] || '';
  return {day, at: local + fraction + offset, zone};
}

// Date normalizes a skipped wall time and picks the first occurrence of a
// repeated one. Round-trip the clock and check the offset after a rollback.
export function localTimes(day, clock) {
  const local = day + 'T' + clock;
  const date = new Date(local);
  const first = deviceTime(date);
  if (!first.at.startsWith(local)) return [];
  const change = new Date(+date + 86400000).getTimezoneOffset() - date.getTimezoneOffset();
  if (change > 0) {
    const later = deviceTime(new Date(+date + change * 60000));
    if (later.at.startsWith(local)) return [first, later];
  }
  return [first];
}

function timeSources(zone, times) {
  zone.replaceChildren();
  if (times.length === 1) {
    zone.add(new Option('Device time · ' + times[0].zone, '0'));
  } else {
    zone.add(new Option(times.length ? 'This time occurs twice. Choose one.' : 'This time is skipped here.', ''));
    for (const [i, time] of times.entries()) {
      zone.add(new Option((i ? 'Second' : 'First') + ' · UTC' + time.at.slice(-6), String(i)));
    }
  }
}

// One dialog serves every trigger on the page. Commit only an explicit
// choice. Simply inspecting a photo time must leave its provenance intact.
function editTime(original, commit) {
  const dialog = document.querySelector('#edit-time');
  const form = dialog.querySelector('form');
  const {day, clock, zone, offset} = form.elements;
  const dateOnly = form.querySelector('#date-only');
  const originalClock = original.at?.slice(11, 16) || '';
  const source = original.at?.slice(-6);
  day.value = original.day;
  clock.value = originalClock;
  offset.value = '';
  let times, choice;

  function apply(value) {
    dialog.close();
    commit(value);
  }
  function manualOffset() {
    offset.parentElement.hidden = offset.disabled = zone.disabled || zone.value !== 'other';
    offset.setCustomValidity(offset.value === '-00:00' ? 'Use a known UTC offset.' : '');
  }
  function sync() {
    form.querySelector('#time-zone').hidden = zone.disabled = dateOnly.hidden = !clock.value;
    form.querySelector('.primary').textContent = clock.value ? 'Apply' : 'Use date';
    if (!clock.value) return manualOffset();
    times = day.value && day.validity.valid ? localTimes(day.value, clock.value) : [];
    timeSources(zone, times);
    if (source && day.value === original.day) {
      if (original.zone !== browserZone()) {
        zone.add(new Option('Original offset · UTC' + source, 'source'));
        if (choice !== 'device') zone.value = 'source';
      } else if (clock.value === originalClock) {
        const match = times.findIndex(time => time.at.endsWith(source));
        if (match >= 0) zone.value = String(match);
      }
    }
    zone.add(new Option('Other UTC offset…', 'other'));
    if (choice === 'other') zone.value = 'other';
    manualOffset();
  }
  // A different day usually means transcription. Do not carry the opening
  // clock or today's daylight saving offset onto an older observation.
  day.oninput = () => {
    clock.value = offset.value = '';
    choice = undefined;
    sync();
  };
  clock.oninput = sync;
  zone.oninput = () => {
    choice = zone.value === 'source' || zone.value === 'other' ? zone.value : 'device';
    manualOffset();
  };
  offset.oninput = manualOffset;
  sync();
  form.querySelector('#cancel-time').onclick = () => dialog.close();
  form.querySelector('#now').onclick = () => apply(deviceTime());
  dateOnly.onclick = () => {
    if (day.reportValidity()) apply({day: day.value});
  };
  form.onsubmit = event => {
    event.preventDefault();
    if (!clock.value) {
      if (day.value === original.day && !original.at) return dialog.close();
      return apply({day: day.value});
    }
    const fixed = zone.value === 'other' ? offset.value : zone.value === 'source' ? source : null;
    const value = fixed ? {day: day.value, at: day.value + 'T' + clock.value + ':00' + fixed, zone: fixed} : times[zone.value];
    const sameZone = zone.value === 'source' || (value.zone === original.zone && value.at.endsWith(source));
    if (day.value === original.day && clock.value === originalClock && sameZone) return dialog.close();
    apply(value);
  };
  dialog.showModal();
}

// Editable values carry the source clock and signed offset. Read-only
// values supply their original API instant in UTC.
export function timestampChooser(button, changed) {
  const display = button.querySelector('time');
  let value;
  function set(next, locked = Boolean(next.locked)) {
    value = next;
    const {day, at, zone} = value;
    button.disabled = locked;
    display.dateTime = at || day;
    display.textContent = locked ? sourceInstant(at, zone) : wallTime(day, at);
    display.title = !at ? 'Date only' : /^[+-]/.test(zone) ? 'UTC' + zone : zone || 'UTC';
  }
  button.onclick = () => editTime(value, next => {
    set(next);
    changed?.(next);
  });
  return {set, get value() { return value; }};
}
