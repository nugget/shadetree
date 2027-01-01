import {copyText, field} from './records.js';
import {calendar, count, instant, meter, money, sourceInstant, volume} from './format.js';
import {element, Notice, read, request} from './shell.js';

export const kinds = {
  work: ['Work', 'Work records', 'work-records'],
  event: ['Event', 'Events', 'events'],
  measurement: ['Measurement', 'Measurements', 'measurement-sets'],
  squawk: ['Squawk', 'Squawks', 'squawks'],
  logbook: ['Logbook', 'Logbook', 'logbook-entries'],
  odometer: ['Odometer', 'Standalone readings', 'odometer-readings'],
  fuel: ['Fillup', 'Fillups', 'fuel-fills'],
  expense: ['Expense', 'Expenses', 'expenses'],
  registration: ['Registration', 'Registrations', 'registrations'],
  wheels: ['Wheels', 'Wheel changes', 'wheel-changes']
};

const words = text => text?.replaceAll('_', ' ');
const join = (...parts) => parts.filter(Boolean).join(' · ');

export function total(counts, kind, year) {
  return counts.reduce((n, c) => (!kind || c.kind === kind) && (!year || c.year === year) ? n + c.count : n, 0);
}

// Measurements can exceed Number's precision. Keep the archive's decimal
// token, including trailing zeros, before formatting the reading as text.
export async function measurementRecord(path) {
  const response = await request(path);
  const data = JSON.parse(await response.text(), (key, value, context) => {
    if (key !== 'value' || typeof value !== 'number') return value;
    if (!context?.source) throw new Notice('Use a newer browser to display exact measurement values.');
    return context.source;
  });
  return {data, version: response.headers.get('ETag')};
}

export async function measurementData(path) {
  return (await measurementRecord(path)).data;
}

export function measurementReference(id, vehicle, measure) {
  const box = recordReference('measurement-sets/' + id, vehicle);
  if (measure) box.prepend(measure.correctionButton(id));
  return box;
}

export function readingResult(reading) {
  const value = reading.boolean_value == null ?
    [reading.qualifier, reading.value, reading.unit].filter(x => x != null).join(' ') :
    reading.boolean_value ? 'Yes' : 'No';
  return join(words(reading.position), reading.point, value, reading.notes);
}

const directories = new Map();
export function refreshMetricNames() {
  directories.delete('metrics');
}

export function refreshWheelNames() {
  directories.delete('wheels');
}

export async function directory(path) {
  if (!directories.has(path)) {
    directories.set(path, read(path).then(({data}) =>
      new Map((data.entries || data[path]).map(item => [item.id, item.name]))).catch(error => {
      directories.delete(path);
      throw error;
    }));
  }
  return directories.get(path);
}

export async function wheelPositions(positions) {
  const wheels = positions.some(slot => !slot.remove) && await directory('wheels');
  return positions.map(slot => [words(slot.position), slot.remove ? 'Removed' : wheels.get(slot.wheel_id) || 'Wheel']);
}

export function recordReference(path, id) {
  const box = element('div', null, 'actions');
  const button = element('button', 'Copy for agent');
  const status = element('small');
  status.setAttribute('role', 'status');
  const text = 'Shadetree vehicle ID ' + id + '\nRecord GET ' + location.origin + '/api/v1/' + path;
  const input = element('textarea');
  input.hidden = input.readOnly = true;
  input.value = text;
  input.setAttribute('aria-label', 'Record reference');
  box.append(button, status, input);
  copyText(button, status, input, 'Record reference copied.', 'Copy the selected reference manually.', input);
  return box;
}

// Match the source day and checkpoint chosen by the activity index. A
// correction can move the record to another page or change its mileage.
function sourceDay(kind, record) {
  if (kind === 'event') return record.started_on ?? record.finished_on ?? record.planned_start_on ?? record.planned_finish_on;
  if (kind === 'registration') return record.starts_on ?? record.expires_on ?? record.issued_on;
  return record.filled_on ?? record.observed_on ?? record.occurred_on ?? record.incurred_on ?? record.performed_on;
}

function checkpoint(kind, record) {
  if (kind === 'event') {
    const links = record.odometer_readings || [];
    return (links.find(link => link.role === 'start') ?? links.find(link => link.role === 'finish'))?.odometer_reading_id;
  }
  return record.odometer_reading_id;
}

function changed() {
  const refresh = element('button', 'Refresh page');
  refresh.onclick = () => location.reload();
  return [element('p', 'This record changed. Refresh to see its current details and position.'), refresh];
}

function workLink(id, filters) {
  return '/app/work/' + id + (filters?.size ? '#' + filters : '');
}

export function originalLinks(ids = []) {
  const links = element('div', null, 'actions');
  for (const [index, id] of ids.entries()) {
    const link = element('a', ids.length > 1 ? 'Original ' + (index + 1) : 'Open original');
    link.href = '/app/media/' + id;
    links.append(link);
  }
  return links;
}

async function detail(item, vehicle, {filters, measure} = {}) {
  const path = kinds[item.kind][2] + '/' + item.id;
  const data = item.kind === 'measurement' ? await measurementData(path) : (await read(path)).data;
  const local = item.kind === 'event' ? data.vehicles.find(row => row.vehicle_id === vehicle) : data;
  if (local?.vehicle_id !== vehicle) throw new Notice('This record moved to another vehicle. Refresh the timeline.');
  const day = sourceDay(item.kind, data);
  const at = data.filled_at ?? data.observed_at ?? data.occurred_at ?? data.performed_at;
  const readingID = item.kind === 'odometer' ? item.id : checkpoint(item.kind, local);
  if (day !== item.day || at !== item.at || readingID !== item.reading_id) return changed();

  let reading;
  if (readingID) {
    reading = item.kind === 'odometer' ? data : (await read('odometer-readings/' + readingID)).data;
    if (reading.vehicle_id !== vehicle) return changed();
    // Active squawks have a checkpoint link but no meter in their summary.
    if (item.reading != null && (item.reading !== reading.reading || item.unit !== reading.unit ||
      item.observed_on !== reading.observed_on || item.reading_origin !== reading.origin)) return changed();
  }
  const fields = element('dl', null, 'record-fields');
  const add = (label, value) => field(fields, label, value);
  add('Recorded', instant(item.recorded_at));
  const addDay = (label, value) => add(label, value && calendar(value));
  addDay('Source date', day);
  add('Instant', sourceInstant(at, data.time_zone));
  add('Source zone', data.time_zone);
  add('Title', data.title || data.name);
  add('Summary', data.summary || data.description);
  add('Type', words(data.kind || data.category));
  addDay('Planned start', data.planned_start_on);
  addDay('Planned finish', data.planned_finish_on);
  addDay('Started', data.started_on);
  addDay('Finished', data.finished_on);
  addDay('Issued', data.issued_on);
  addDay('Starts', data.starts_on);
  addDay('Expires', data.expires_on);
  add('Plate', data.plate);
  add('Jurisdiction', data.jurisdiction);
  add('Status', words(data.status));
  addDay('Due', data.due_on);
  addDay('Scheduled', data.scheduled_for);
  addDay('Review', data.review_on);
  add('Disposition', words(data.disposition));
  add('Restriction', data.restriction);
  add('Released', instant(data.released));
  if (reading) {
    add('Odometer', meter(reading));
    if (reading.observed_on !== day) addDay('Reading date', reading.observed_on);
  }
  add('Station', data.station);
  add('Brand', data.brand);
  add('Fuel grade', data.fuel_grade);
  if (data.volume != null) {
    add('Fuel', join(volume(data),
      data.partial ? 'Partial' : 'Full', data.fuel_economy_reset && 'Gap in history'));
  }
  if (data.workshop_id) add('Workshop', (await directory('workshops')).get(data.workshop_id));
  add('Vendor', data.vendor);
  add('Cost', money(data.cost, data.currency));
  add('Payment', join(data.payment_source, data.payment_wallet));
  if (data.readings?.length) {
    const metrics = await directory('metrics');
    for (const reading of data.readings) add(metrics.get(reading.metric_id) || 'Reading', readingResult(reading));
  }
  if (data.positions) {
    for (const [label, value] of await wheelPositions(data.positions)) add(label, value);
  }
  add('Notes', data.body || data.notes);
  for (const update of data.updates || []) add(words(update.kind), join(instant(update.added), update.notes));
  add('Record ID', item.id);
  const links = originalLinks(item.media_ids);
  if (data.work_record_id) {
    const work = element('a', 'Open work record');
    work.href = workLink(data.work_record_id, filters);
    links.append(work);
  }
  links.append(item.kind === 'measurement' ? measurementReference(item.id, vehicle, measure) : recordReference(path, vehicle));
  return [fields, links];
}

export function disclosure(item, vehicle, summary, options) {
  const row = element('details');
  row.append(summary);
  const body = element('div', null, 'record-body stack compact-status');
  row.append(body);
  let pending;
  row.ontoggle = async () => {
    if (!row.open) {
      pending = undefined;
      body.replaceChildren();
      return;
    }
    body.textContent = 'Loading record…';
    const load = pending = detail(item, vehicle, options);
    try {
      const children = await load;
      if (load === pending && row.isConnected && row.open) body.replaceChildren(...children);
    } catch (error) {
      if (load !== pending || !row.isConnected || !row.open) return;
      body.textContent = error instanceof Notice ? error.message : 'Record unavailable. Refresh or try again.';
      const retry = element('button', 'Retry');
      retry.onclick = row.ontoggle;
      body.append(retry);
    }
  };
  return row;
}

export function activityRow(item, vehicle, options = {}) {
  const {added, filters} = options;
  const work = item.kind === 'work';
  const summary = element(work ? 'a' : 'summary', null, 'activity-row disclosure');
  const when = element('span', added ? instant(item.recorded_at) : calendar(item.day), 'activity-date');
  const type = element('span', kinds[item.kind][0], 'activity-kind');
  const info = element('span', null, 'activity-label');
  const title = item.heading || ({odometer: 'Odometer reading', wheels: 'Wheel change'})[item.kind] || kinds[item.kind][0];
  info.append(element('strong', title));
  const details = join(added && calendar(item.day), words(item.kind === 'event' || item.kind === 'squawk' ? item.detail : null) ||
    item.detail, volume(item),
    item.media_ids?.length && count(item.media_ids.length, 'file'));
  if (details) info.append(element('small', details));
  const values = element('span', null, 'activity-values');
  if (item.reading != null) values.append(element('span', meter(item)));
  if (item.cost != null) values.append(element('small', money(item.cost, item.currency)));
  summary.append(when, type, info, values);
  if (work) {
    summary.href = workLink(item.id, filters);
    return summary;
  }
  return disclosure(item, vehicle, summary, options);
}
