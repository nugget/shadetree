import {element, Notice, read, request} from './shell.js';
import {units} from './fuel.js';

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

const day = new Intl.DateTimeFormat(undefined, {dateStyle: 'medium', timeZone: 'UTC'});
const instant = new Intl.DateTimeFormat(undefined, {dateStyle: 'medium', timeStyle: 'short'});
const quantity = new Intl.NumberFormat(undefined, {maximumFractionDigits: 4});
const amount = new Intl.NumberFormat(undefined, {minimumFractionDigits: 2, maximumFractionDigits: 4});
export const calendar = date => date ? day.format(new Date(date)) : 'Undated';
const words = text => text?.replaceAll('_', ' ');
const join = (...parts) => parts.filter(Boolean).join(' · ');

export function total(counts, kind, year) {
  return counts.reduce((n, c) => (!kind || c.kind === kind) && (!year || c.year === year) ? n + c.count : n, 0);
}

export function meter(item) {
  return item.reading != null ? quantity.format(item.reading) + ' ' + item.unit : '';
}

export function charge(item) {
  return item.cost != null ? amount.format(item.cost) + (item.currency ? ' ' + item.currency : '') : '';
}

// Measurements can exceed Number's precision. Keep the archive's decimal
// token, including trailing zeros, before formatting the reading as text.
export async function measurementData(path) {
  const response = await request(path);
  return JSON.parse(await response.text(), (key, value, context) => {
    if (key !== 'value' || typeof value !== 'number') return value;
    if (!context?.source) throw new Notice('Use a newer browser to display exact measurement values.');
    return context.source;
  });
}

export function readingResult(reading) {
  const value = reading.boolean_value == null ?
    [reading.qualifier, reading.value, reading.unit].filter(x => x != null).join(' ') :
    reading.boolean_value ? 'Yes' : 'No';
  return join(words(reading.position), reading.point, value, reading.notes);
}

const directories = new Map();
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

export function recordReference(path, id) {
  const box = element('div', null, 'actions');
  const button = element('button', 'Copy for agent');
  const status = element('small');
  status.setAttribute('role', 'status');
  const text = 'Shadetree vehicle ID ' + id + '\nRecord GET ' + location.origin + '/api/v1/' + path;
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText(text);
      status.textContent = 'Record reference copied.';
    } catch {
      const field = element('textarea');
      field.readOnly = true;
      field.value = text;
      field.setAttribute('aria-label', 'Record reference');
      box.replaceChildren(field);
      field.focus();
      field.select();
    }
  };
  box.append(button, status);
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
  if (kind === 'event') return record.odometer_in_id ?? record.odometer_out_id;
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

async function detail(item, vehicle, filters) {
  const path = kinds[item.kind][2] + '/' + item.id;
  const data = item.kind === 'measurement' ? await measurementData(path) : (await read(path)).data;
  if (data.vehicle_id !== vehicle) throw new Notice('This record moved to another vehicle. Refresh the timeline.');
  const day = sourceDay(item.kind, data);
  const at = data.filled_at ?? data.observed_at ?? data.occurred_at ?? data.performed_at;
  const readingID = item.kind === 'odometer' ? item.id : checkpoint(item.kind, data);
  if (day !== item.day || at !== item.at || readingID !== item.reading_id) return changed();

  let reading;
  if (readingID) {
    reading = item.kind === 'odometer' ? data : (await read('odometer-readings/' + readingID)).data;
    if (reading.vehicle_id !== vehicle) return changed();
    // Active squawks have a checkpoint link but no meter in their summary.
    if (item.reading != null && (item.reading !== reading.reading || item.unit !== reading.unit ||
      item.observed_on !== reading.observed_on)) return changed();
  }
  const fields = element('dl', null, 'fill-detail');
  function add(label, value) {
    if (value == null || value === '') return;
    fields.append(element('dt', label), element('dd', value));
  }
  add('Recorded', instant.format(new Date(item.recorded_at)));
  add('Source date', day);
  add('Instant', at);
  add('Source zone', data.time_zone);
  add('Title', data.title || data.name);
  add('Summary', data.summary || data.description);
  add('Type', words(data.kind || data.category));
  add('Planned start', data.planned_start_on);
  add('Planned finish', data.planned_finish_on);
  add('Started', data.started_on);
  add('Finished', data.finished_on);
  add('Issued', data.issued_on);
  add('Starts', data.starts_on);
  add('Expires', data.expires_on);
  add('Plate', data.plate);
  add('Jurisdiction', data.jurisdiction);
  add('Status', words(data.status));
  add('Due', data.due_on);
  add('Scheduled', data.scheduled_for);
  add('Review', data.review_on);
  add('Disposition', words(data.disposition));
  add('Restriction', data.restriction);
  add('Released', data.released);
  if (reading) {
    add('Odometer', meter(reading));
    if (reading.observed_on !== day) add('Reading date', reading.observed_on);
  }
  add('Station', data.station);
  add('Brand', data.brand);
  add('Fuel grade', data.fuel_grade);
  if (data.volume != null) {
    add('Fuel', join(quantity.format(data.volume) + ' ' + units[data.volume_unit],
      data.partial ? 'Partial' : 'Full', data.fuel_economy_reset && 'Gap in history'));
  }
  if (data.workshop_id) add('Workshop', (await directory('workshops')).get(data.workshop_id));
  add('Vendor', data.vendor);
  add('Cost', charge(data));
  add('Payment', join(data.payment_source, data.payment_wallet));
  if (data.readings?.length) {
    const metrics = await directory('metrics');
    for (const reading of data.readings) add(metrics.get(reading.metric_id) || 'Reading', readingResult(reading));
  }
  for (const position of data.positions || []) add(words(position.position), position.remove ? 'Removed' : position.wheel_id);
  add('Notes', data.body || data.notes);
  for (const update of data.updates || []) add(words(update.kind), join(instant.format(new Date(update.added)), update.notes));
  add('Record ID', item.id);
  const links = element('div', null, 'actions');
  for (const [index, id] of (item.media_ids || []).entries()) {
    const link = element('a', item.media_ids.length > 1 ? 'Original ' + (index + 1) : 'Open original');
    link.href = '/app/media/' + id;
    links.append(link);
  }
  if (data.work_record_id) {
    const work = element('a', 'Open work record');
    work.href = workLink(data.work_record_id, filters);
    links.append(work);
  }
  links.append(recordReference(path, vehicle));
  return [fields, links];
}

export function disclosure(item, vehicle, summary, filters) {
  const row = element('details');
  row.append(summary);
  const body = element('div', null, 'record-body stack');
  row.append(body);
  let pending;
  row.ontoggle = async () => {
    if (!row.open) {
      pending = undefined;
      body.replaceChildren();
      return;
    }
    body.textContent = 'Loading record…';
    const load = pending = detail(item, vehicle, filters);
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

export function activityRow(item, vehicle, added = false, filters) {
  const work = item.kind === 'work';
  const summary = element(work ? 'a' : 'summary', null, 'activity-row');
  const when = element('span', added ? instant.format(new Date(item.recorded_at)) : calendar(item.day), 'activity-date');
  const type = element('span', kinds[item.kind][0], 'activity-kind');
  const info = element('span', null, 'activity-label');
  const title = item.heading || (item.kind === 'odometer' ? 'Odometer reading' : kinds[item.kind][0]);
  info.append(element('strong', title));
  const details = join(added && calendar(item.day), words(item.kind === 'event' || item.kind === 'squawk' ? item.detail : null) ||
    item.detail, item.volume != null && quantity.format(item.volume) + ' ' + units[item.volume_unit],
    item.media_ids?.length && (item.media_ids.length === 1 ? '1 file' : item.media_ids.length + ' files'));
  if (details) info.append(element('small', details));
  const values = element('span', null, 'activity-values');
  if (meter(item)) values.append(element('span', meter(item)));
  if (charge(item)) values.append(element('small', charge(item)));
  summary.append(when, type, info, values);
  if (work) {
    summary.href = workLink(item.id, filters);
    return summary;
  }
  return disclosure(item, vehicle, summary, filters);
}
