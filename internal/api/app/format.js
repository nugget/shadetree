// Archive days are already local. Only filing times and account activity
// follow the browser's time zone.
const date = options => new Intl.DateTimeFormat(undefined, options);
const patterns = {
  mdy_text: {order: 'Month first', text: true, format: ({month, day, year}) => month + ' ' + day + ', ' + year},
  dmy_text: {order: 'Day first', text: true, format: ({month, day, year}) => day + ' ' + month + ' ' + year},
  iso: {order: 'Year first', format: ({month, day, year}) => year + '-' + month + '-' + day},
  mdy: {order: 'Month first', format: ({month, day, year}) => month + '/' + day + '/' + year},
  dmy: {order: 'Day first', format: ({month, day, year}) => day + '/' + month + '/' + year},
  dmy_dot: {order: 'Day first', format: ({month, day, year}) => day + '.' + month + '.' + year}
};
const clocks = {
  '12h': {label: '12-hour', hourCycle: 'h12'},
  '24h': {label: '24-hour', hourCycle: 'h23'}
};

// Resolve the day in the intended zone before ordering the fields. A numeric
// preset has fixed separators and digits regardless of the browser language.
function dayFormat(pattern, timeZone) {
  if (!pattern) return date({dateStyle: 'medium', timeZone}).format;
  const parts = date({timeZone, calendar: 'gregory', numberingSystem: 'latn', year: 'numeric',
    month: pattern.text ? 'short' : '2-digit', day: pattern.text ? 'numeric' : '2-digit'});
  return when => pattern.format(Object.fromEntries(parts.formatToParts(when).map(p => [p.type, p.value])));
}

export function dateExamples(day) {
  const when = new Date(day);
  return Object.entries(patterns).map(([key, pattern]) => [key, dayFormat(pattern, 'UTC')(when)]);
}

export function dateTimeSummary(data) {
  return [patterns[data.date_format]?.order, clocks[data.time_format]?.label].filter(Boolean).join(' · ') || 'System';
}

function dateTimeFormats(pattern, hourCycle) {
  const month = {year: 'numeric', month: 'long', calendar: pattern ? 'gregory' : undefined};
  const short = {timeStyle: 'short', hourCycle};
  const full = {timeStyle: 'medium', hourCycle};
  const named = {hour: 'numeric', minute: '2-digit', second: '2-digit', timeZoneName: 'longOffset', hourCycle};
  function combined(time, timeZone) {
    // Keep the browser's own punctuation when it chooses the date format.
    if (!pattern) {
      const day = time.timeZoneName ? {year: 'numeric', month: 'short', day: 'numeric'} : {dateStyle: 'medium'};
      return date({...day, ...time, timeZone}).format;
    }
    const day = dayFormat(pattern, timeZone);
    const showTime = date({...time, timeZone});
    return when => day(when) + ', ' + showTime.format(when);
  }
  const zones = new Map();
  return {
    sourceMonth: date({...month, timeZone: 'UTC'}), localMonth: date(month),
    day: dayFormat(pattern, 'UTC'), clock: date({...short, timeZone: 'UTC'}).format,
    local: combined(short), full: combined(full), utc: combined(full, 'UTC'),
    source(when, zone) {
      if (!zones.has(zone)) zones.set(zone, combined(named, zone));
      return zones.get(zone)(when);
    },
    recentDay: pattern && dayFormat(pattern), recentClock: date(short).format
  };
}

// Every page starts with device defaults, including guest visits.
const system = dateTimeFormats();
let display = system;
export function applyDateTime({date_format, time_format} = {}) {
  display = date_format || time_format ? dateTimeFormats(patterns[date_format], clocks[time_format]?.hourCycle) : system;
}

export const calendar = value => value ? display.day(new Date(value)) : 'Undated';
export const instant = value => value ? display.local(new Date(value)) : '';
export const timestamp = value => value ? display.full(new Date(value)) : '';
export const browserZone = () => date().resolvedOptions().timeZone;
export const timeZones = () => Intl.supportedValuesOf?.('timeZone') || [];

// Keep the garage name separate. Each shorter description drops a whole
// field, even when the model or trim contains several words.
export function vehicleDescriptions(vehicle) {
  const clean = value => String(value ?? '').trim().replace(/\s+/g, ' ');
  const name = clean(vehicle.display_name).toLowerCase();
  const year = clean(vehicle.model_year);
  const make = clean(vehicle.make);
  const model = clean(vehicle.model);
  const trim = clean(vehicle.trim);
  const code = clean(vehicle.generation_code);
  const join = (...parts) => parts.filter(Boolean).join(' ');
  const base = join(year, make, model);
  const full = join(base, trim);
  // Imported garage names and model fields may already include the code.
  const containsCode = text => (' ' + text.toLowerCase() + ' ').includes(' ' + code.toLowerCase() + ' ');
  const choices = [full, base, join(make, model), model];
  if (code && !containsCode(name) && !containsCode(full)) {
    choices.unshift(full ? full + ' · ' + code : code);
  }
  const descriptions = new Set();
  for (const text of choices) {
    if (text.toLowerCase() === name) break;
    if (text) descriptions.add(text);
  }
  return [...descriptions];
}

export function monthHeading(value, filed) {
  return value ? (filed ? display.localMonth : display.sourceMonth).format(new Date(value)) : 'Undated';
}

export function recentTime(value, now = new Date()) {
  const when = new Date(value);
  const label = when.toDateString() === now.toDateString() ? 'today' : display.recentDay?.(when) ?? date({
    month: 'short', day: 'numeric', year: when.getFullYear() === now.getFullYear() ? undefined : 'numeric'
  }).format(when);
  return label + ', ' + display.recentClock(when);
}

// An unsaved observation still has its original wall clock and offset.
export function wallTime(on, at) {
  return calendar(on) + (at ? ' · ' + display.clock(new Date(at.slice(0, 19) + 'Z')) : '');
}

// Read the UTC components of this shifted date as the source wall clock.
export function offsetClock(when, offset) {
  const minutes = Number(offset.slice(1, 3)) * 60 + Number(offset.slice(4));
  return new Date(+when + (offset[0] === '-' ? -minutes : minutes) * 60000);
}

// The API returns instants in UTC. Recover the source clock independently
// of the device, including daylight saving time on the observation date.
export function sourceInstant(at, zone) {
  if (!at) return '';
  const when = new Date(at);
  const offset = zone || at.match(/[+-]\d\d:\d\d$/)?.[0] || 'UTC';
  if (/^[+-]\d\d:\d\d$/.test(offset)) {
    return display.utc(offsetClock(when, offset)) + ' UTC' + offset;
  }
  if (offset !== 'UTC') {
    try {
      return display.source(when, offset);
    } catch (error) {
      // The workshop may know a zone this browser does not support.
      if (!(error instanceof RangeError)) throw error;
    }
  }
  return display.utc(when) + ' UTC';
}

const decimal = new Intl.NumberFormat(undefined, {maximumFractionDigits: 4});
const amount = new Intl.NumberFormat(undefined, {minimumFractionDigits: 2, maximumFractionDigits: 4});
export const units = {L: 'L', gal_us: 'US gal', gal_imperial: 'imp gal'};
export const roles = {admin: 'Administrator', member: 'Member', viewer: 'Viewer'};

export function quantity(value, unit) {
  if (value == null) return '';
  return decimal.format(value) + (unit ? ' ' + unit : '');
}

export function meter(item) {
  const value = quantity(item.reading, item.unit);
  const origin = item.reading_origin ?? item.origin;
  return value && (origin === 'synthetic' || origin === 'reported') ? value + ' (' + origin + ')' : value;
}
export const volume = item => quantity(item.volume, units[item.volume_unit]);

export function money(value, currency) {
  if (value == null) return '';
  return amount.format(value) + (currency ? ' ' + currency : '');
}

export function unitPrice(value, currency, unit) {
  return value == null ? '' : money(value, currency) + '/' + units[unit];
}

export function count(n, label) {
  return n == null ? '' : quantity(n) + ' ' + label + (n === 1 ? '' : 's');
}

// Two units are precise enough for an uptime and short enough to scan.
export function duration(seconds) {
  if (seconds == null) return '';
  const parts = [[86400, 'day'], [3600, 'hour'], [60, 'minute']]
    .map(([size, label]) => [Math.floor(seconds / size), label, size]);
  const first = parts.findIndex(([n]) => n > 0);
  if (first < 0) return 'less than a minute';
  const [n, label, size] = parts[first];
  const next = parts[first + 1];
  const rest = next && Math.floor((seconds - n * size) / next[2]);
  return count(n, label) + (rest ? ', ' + count(rest, next[1]) : '');
}
export const fileSize = bytes => count(bytes, 'byte');
export const rangeLabel = (first, last, total) => quantity(first) + '–' + quantity(last) + ' of ' + quantity(total);
