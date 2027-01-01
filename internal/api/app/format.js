// Archive days are already local. Only filing times and account activity
// follow the browser's time zone.
const date = options => new Intl.DateTimeFormat(undefined, options);
const day = date({dateStyle: 'medium', timeZone: 'UTC'});
const month = {year: 'numeric', month: 'long'};
const sourceMonth = date({...month, timeZone: 'UTC'});
const localMonth = date(month);
const localTime = date({dateStyle: 'medium', timeStyle: 'short'});
const fullTime = date({dateStyle: 'medium', timeStyle: 'medium'});
const clock = date({timeStyle: 'short', timeZone: 'UTC'});
const utcTime = date({dateStyle: 'medium', timeStyle: 'medium', timeZone: 'UTC'});

export const calendar = value => value ? day.format(new Date(value)) : 'Undated';
export const instant = value => value ? localTime.format(new Date(value)) : '';
export const timestamp = value => value ? fullTime.format(new Date(value)) : '';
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
  return value ? (filed ? localMonth : sourceMonth).format(new Date(value)) : 'Undated';
}

export function recentTime(value, now = new Date()) {
  const when = new Date(value);
  const label = when.toDateString() === now.toDateString() ? 'today' : date({
    month: 'short', day: 'numeric', year: when.getFullYear() === now.getFullYear() ? undefined : 'numeric'
  }).format(when);
  return label + ', ' + date({timeStyle: 'short'}).format(when);
}

// An unsaved observation still has its original wall clock and offset.
export function wallTime(on, at) {
  return calendar(on) + (at ? ' · ' + clock.format(new Date(at.slice(0, 19) + 'Z')) : '');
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
    return utcTime.format(offsetClock(when, offset)) + ' UTC' + offset;
  }
  if (offset !== 'UTC') {
    try {
      return date({year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit',
        second: '2-digit', timeZone: offset, timeZoneName: 'longOffset'}).format(when);
    } catch (error) {
      // The workshop may know a zone this browser does not support.
      if (!(error instanceof RangeError)) throw error;
    }
  }
  return utcTime.format(when) + ' UTC';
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
