import {$} from './shell.js';
import {describeFill, units, unitPrice} from './fuel.js';

const distance = new Intl.NumberFormat(undefined, {maximumFractionDigits: 2});

function reading(fill, unit) {
  const meter = fill?.odometer_reading;
  if (!meter || meter.observed_on !== fill.filled_on || !unit) return;
  if (meter.unit === unit) return meter.reading;
  return unit === 'km' ? meter.reading * 1.609344 : meter.reading / 1.609344;
}

// Do not bridge missing observations, known gaps or ambiguous same-day
// purchases. The median keeps a single transcription error from setting
// expectations for the next several stops.
function typical(fills, unit) {
  const trips = [];
  for (let i = 1; i < fills.length && trips.length < 12; i++) {
    const newer = fills[i - 1], older = fills[i];
    if (newer.partial || older.partial || newer.fuel_economy_reset ||
        (newer.filled_on === older.filled_on && (!newer.filled_at || !older.filled_at))) continue;
    const trip = reading(newer, unit) - reading(older, unit);
    if (trip > 0) trips.push(trip);
  }
  if (trips.length < 3) return;
  trips.sort((a, b) => a - b);
  const mid = Math.floor(trips.length / 2);
  return trips.length % 2 ? trips[mid] : (trips[mid - 1] + trips[mid]) / 2;
}

export function tripCheck(recent, date, unit, value, gap, typing = false) {
  if (!recent) return {baseline: 'Checking recent fillups…'};
  const past = recent.filter(fill => fill.filled_on <= date.filled_on);
  const sameDay = past.filter(fill => fill.filled_on === date.filled_on);
  if (sameDay.some(fill => !date.filled_at || !fill.filled_at || Date.parse(fill.filled_at) === Date.parse(date.filled_at))) {
    return {baseline: 'Same-day fillups need times to compare.'};
  }
  const fills = past.filter(fill => fill.filled_on < date.filled_on || Date.parse(fill.filled_at) < Date.parse(date.filled_at));
  const last = fills[0];
  if (!last) return {baseline: 'No earlier fillup in recent history.'};
  if (fills.slice(1).some(fill => fill.filled_on === last.filled_on &&
      (!fill.filled_at || !last.filled_at || fill.filled_at === last.filled_at))) {
    return {baseline: 'Previous fillups have no clear order.'};
  }
  const previous = reading(last, unit);
  if (previous == null) return {baseline: unit ? 'No matching odometer at the previous fillup.' : 'Choose a distance unit below.'};
  const format = value => distance.format(value) + ' ' + unit;
  const median = typical(fills, unit);
  const baseline = 'Last fill ' + format(previous) + (median ? ' · Typical trip ' + format(median) : ' · ' + describeFill(last).day);
  // Avoid announcing a rollback on each of the first few keystrokes.
  if (!Number.isFinite(value) || (typing && value < 10 ** Math.floor(Math.log10(previous)))) return {baseline};
  const delta = +(value - previous).toFixed(4);
  let warning = '';
  if (delta < 0) warning = 'Below the previous reading. Check the vehicle, digits and unit.';
  else if (!delta) warning = 'Same reading as the last fillup. Check for a duplicate.';
  else if (!gap && median && (delta > median * 2 || (!last.partial && delta < median / 4))) {
    warning = delta > median ? 'Unusually long trip. Check the reading or mark a gap in history.' :
      'Unusually short trip. Check the reading.';
  }
  return {baseline, trip: format(delta), warning};
}

export function instruments(fields, recent, date) {
  const {unit, reading, volume_unit, volume, cost, currency, fuel_economy_reset} = fields;
  unit.required = !!reading.value;
  $('#distance-unit').textContent = unit.value;
  $('#pump-unit').textContent = units[volume_unit.value] || '';
  $('#money-unit').textContent = currency.value.toUpperCase();
  const {baseline, trip, warning} = tripCheck(recent, date, unit.value, reading.valueAsNumber,
    fuel_economy_reset.checked, document.activeElement === reading);
  $('#baseline').textContent = baseline;
  $('#trip').value = trip || '—';
  $('#trip-alert').textContent = warning || '';
  $('#trip').classList.toggle('error', !!warning);
  const paid = cost.valueAsNumber;
  $('#price').value = paid >= 0 && volume.valueAsNumber > 0 && volume_unit.value ?
    unitPrice(paid / volume.valueAsNumber, currency.value.toUpperCase(), volume_unit.value) : '';
}
