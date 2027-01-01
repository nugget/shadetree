import {measurementRecord, readingResult} from './activity.js';
import {correctionMetric, correctedReadings, oilAnalysis} from './measurement-values.js';
import {$, element, Notice, pageSignal, read, request} from './shell.js';
import {savedTime} from './timestamp.js';
import {label} from './wheel-layout.js';

export async function loadCorrection(id, vehicle, work) {
  const path = 'measurement-sets/' + id;
  const [record, catalog] = await Promise.all([measurementRecord(path), read('metrics')]);
  const {data, version} = record;
  if (!version || data.vehicle_id !== vehicle || (work && data.work_record_id !== work)) {
    throw new Notice('This measurement changed. Refresh the page before editing.');
  }
  const metrics = new Map(catalog.data.metrics.map(metric => [metric.id, metric]));
  const metric = correctionMetric(metrics, data.readings);
  return {id, path, data, version, metrics, metric, time: savedTime(data)};
}

// A panel can repeat the same metric and position. Bind each control to
// its stored reading, keeping qualifiers, notes and explicit links intact.
function panelReading(row, reading, metric, number) {
  const {position, point, unit, qualifier, value, boolean_value, def_report, notes} = reading;
  const title = [metric?.name || 'Reading', label(position), point, qualifier, unit].filter(Boolean).join(' · ');
  if (!metric || oilAnalysis(metric.name) || (value == null && (boolean_value == null || def_report))) {
    row.append(element('strong', metric?.name || 'Reading'), element('small', readingResult(reading)));
    return () => reading;
  }
  const field = element('label', title);
  const input = element(value == null ? 'select' : 'input');
  if (value == null) {
    input.append(new Option('Yes', 'yes'), new Option('No', 'no'));
    input.value = boolean_value ? 'yes' : 'no';
  } else {
    input.inputMode = 'decimal';
    input.value = value;
    input.required = true;
  }
  field.append(input);
  row.append(field);
  if (notes) row.append(element('small', notes));
  return () => {
    if (value == null) return {...reading, boolean_value: input.value === 'yes'};
    return input.value === value ? reading : {...reading, value: number(input, def_report ? {def_report, unit} : {})};
  };
}

export function panelFields({data, metrics}, number) {
  const panel = $('#saved-results');
  panel.replaceChildren();
  const controls = data.readings.map(reading => {
    const row = element('div');
    panel.append(row);
    return panelReading(row, reading, metrics.get(reading.metric_id), number);
  });
  return () => controls.map(value => value());
}

function sameFields(a, b) {
  return Object.keys({...a, ...b}).every(key => a[key] === b[key]);
}

// Compare UTC seconds and the full fractional part separately. A Date
// alone would miss a conflicting edit within the same millisecond.
function instant(at) {
  if (!at) return;
  return new Date(at).toISOString().slice(0, 19) + (at.match(/\.(\d+)/)?.[1] || '').padEnd(6, '0');
}

function matches({readings, ...actual}, {readings: wanted, ...expected}) {
  actual.observed_at = instant(actual.observed_at);
  expected.observed_at = instant(expected.observed_at);
  return sameFields(actual, expected) && readings.length === wanted.length &&
    readings.every((r, i) => sameFields(r, wanted[i]));
}

// Keep decimals as exact tokens until the request is serialized.
export function wireReadings(readings) {
  if (!JSON.rawJSON && readings.some(r => r.value != null)) throw new Notice('Use a newer browser to save exact measurements.');
  return readings.map(r => r.value == null ? r : {...r, value: JSON.rawJSON(r.value)});
}

export function correctSet(record, time, results) {
  const {data, path, id, version, metric} = record;
  const readings = metric ? correctedReadings(data.readings, results) : results;
  const updated = {...data, readings};
  const notes = $('#measurement-notes').value;
  if (notes !== record.initialNotes) updated.notes = notes || undefined;
  if (time !== record.time) {
    updated.observed_on = time.day;
    updated.observed_at = time.at;
    if (time.at || data.observed_at) updated.time_zone = time.zone;
  }
  const value = {...updated, readings: wireReadings(readings)};
  const result = {id, def: readings.some(r => r.def_report), message: 'Measurement corrected.'};
  // A missing response may follow a committed PUT. Retry only the check
  // until the server can tell us whether this exact edit took effect.
  let checking = false;
  return async () => {
    if (!checking) {
      try {
        await request(path, {method: 'PUT', value, version});
        return result;
      } catch (error) {
        if (error instanceof Notice || pageSignal.aborted) throw error;
        checking = true;
      }
    }
    const current = await measurementRecord(path);
    if (matches(current.data, updated)) return result;
    if (current.version === version) throw new Notice('The correction was not saved. Try again.');
    throw new Notice('This measurement changed. Reopen it to review the latest readings.');
  };
}
