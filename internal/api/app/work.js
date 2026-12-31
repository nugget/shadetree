import {journal} from './journal.js';
import {workServices, workSnapshot} from './work-services.js';
import {measurementEditor} from './measurement.js';
import {field, pagedList} from './records.js';
import {calendar, meter, money, sourceInstant} from './format.js';
import {$, canEdit, element, Notice, pageSignal, read, sectionLoader, start} from './shell.js';
import {selectedVehicle} from './vehicles.js';
import {directory, measurementData, readingResult, recordReference, wheelPositions} from './activity.js';
import {squawk} from './overview.js';
import {fileLink, fileThumbnails} from './media.js';

const id = location.pathname.split('/').pop();
const path = 'work-records/' + id;
const join = (...fields) => fields.filter(Boolean).join(' · ');

function classification(data) {
  const kinds = {repair: 'Repair', maintenance: 'Maintenance', modification: 'Modification', mixed: 'Mixed work'};
  return join(kinds[data.work_kind], data.expected == null ? '' : data.expected ? 'Expected' : 'Unexpected');
}

function billing(job) {
  const list = $('#work-bill');
  field(list, 'Invoice', job.invoice_number);
  field(list, 'Payment', join(job.payment_source, job.payment_wallet));
  if (job.card_present != null) field(list, 'Card present', job.card_present ? 'Yes' : 'No');
  for (const share of job.splits || []) {
    field(list, classification(share) || 'Unclassified', money(share.amount, job.currency));
  }
  if (job.splits?.length) field(list, 'Total', money(job.cost, job.currency));
  list.parentElement.hidden = !list.childElementCount;
}

async function checkpoint(id, vehicle) {
  if (!id) return null;
  const {data} = await read('odometer-readings/' + id);
  if (data.vehicle_id !== vehicle) throw new Notice('This reading moved. Refresh the work record.');
  return data;
}

async function header(job, crew) {
  const [shop, intake, outgoing] = await Promise.allSettled([
    job.workshop_id && directory('workshops'),
    checkpoint(job.odometer_in_id, job.vehicle_id),
    checkpoint(job.odometer_out_id, job.vehicle_id)
  ]);
  if (pageSignal.aborted) return;
  const state = $('#work-state');
  const phase = job.completed_on ? 'complete' : job.started_on ? 'started' : 'pending';
  state.dataset.phase = phase;
  state.textContent = {complete: 'Complete', started: 'In progress', pending: 'Pending'}[phase];
  $('#work-title').textContent = job.summary;
  $('#work-kind').textContent = join('Work record', classification(job));
  const provider = shop.status === 'rejected' ? 'Workshop unavailable' : shop.value?.get(job.workshop_id) ||
    {external: 'Outside workshop', in_house: 'In-house', unknown: 'Provider unknown'}[job.provider_kind];
  const names = new Map(crew.map(person => [person.id, person.name]));
  $('#provider').textContent = join(provider, job.technicians?.map(key => names.get(key) || 'Unknown technician').join(', '));
  $('#work-reference').replaceChildren(recordReference(path, job.vehicle_id));
  $('#work-id').textContent = 'Work record ' + id;
  const facts = $('#work-facts');
  facts.replaceChildren();
  if (job.started_on) field(facts, 'Started', calendar(job.started_on));
  if (job.completed_on) field(facts, 'Completed', calendar(job.completed_on));
  for (const [label, result, date] of [['Odometer in', intake, job.started_on], ['Odometer out', outgoing, job.completed_on]]) {
    if (result.status === 'rejected') {
      field(facts, label, 'Unavailable', result.reason instanceof Notice ? result.reason.message : 'Reload to try again.');
      continue;
    }
    const reading = result.value;
    if (reading) field(facts, label, meter(reading), reading.observed_on !== date && calendar(reading.observed_on));
  }
  field(facts, 'Total', money(job.cost, job.currency));
  facts.hidden = !facts.childElementCount;
  if (job.notes) {
    $('#work-notes').textContent = job.notes;
    $('#work-notes').hidden = false;
  }
}

function evidence(item) {
  const link = fileLink(item);
  const source = item.squawk_id ? 'Squawk' : item.odometer_reading_id ? 'Odometer' :
    item.measurement_set_id ? 'Measurement set' : item.measurement_id ? 'Measurement' :
    item.tire_mounting_id ? 'Tire mounting' : 'Work record';
  link.append(element('small', source));
  return link;
}

function expandable(label, description, notes) {
  const row = element('details');
  const summary = element('summary', null, 'report-row disclosure');
  const title = element('span');
  title.append(element('strong', label), element('small', description));
  summary.append(title);
  row.append(summary);
  if (notes) row.append(element('p', notes, 'entry'));
  return row;
}

async function observation(set) {
  const metrics = await directory('metrics');
  const names = set.readings.map(r => metrics.get(r.metric_id) || 'Reading');
  const row = expandable(calendar(set.observed_on), [...new Set(names)].join(', '), set.notes);
  const readings = element('dl', null, 'job-ledger');
  if (set.observed_at) field(readings, 'Instant', sourceInstant(set.observed_at, set.time_zone), set.time_zone);
  for (const [i, reading] of set.readings.entries()) field(readings, names[i], readingResult(reading));
  row.append(readings, recordReference('measurement-sets/' + set.id, set.vehicle_id));
  return row;
}

async function wheelChange(change) {
  const [positions, services] = await Promise.all([wheelPositions(change.positions), directory('services')]);
  const row = expandable(calendar(change.performed_on), services.get(change.service_id) || 'Wheel change', change.notes);
  const list = element('dl', null, 'job-ledger');
  if (change.performed_at) field(list, 'Instant', sourceInstant(change.performed_at, change.time_zone), change.time_zone);
  for (const [label, value] of positions) field(list, label, value);
  row.append(list, recordReference('wheel-changes/' + change.id, change.vehicle_id));
  return row;
}

async function mounting(pair, vehicle) {
  const [wheels, tires] = await Promise.all([directory('wheels'), directory('tires')]);
  const row = expandable(tires.get(pair.tire_id) || 'Tire', wheels.get(pair.wheel_id) || 'Wheel', pair.notes);
  const list = element('dl', null, 'job-ledger');
  if (pair.mounted_on) field(list, 'Mounted', calendar(pair.mounted_on));
  if (pair.dismounted_on) field(list, 'Dismounted', calendar(pair.dismounted_on));
  row.append(list, recordReference('tire-mountings/' + pair.id, vehicle));
  return row;
}

// Keep failures and pagination local to each collection. A missing preview
// or unavailable directory must not block access to the rest of the visit.
function collection(target, route, key, render, job) {
  const list = $(target);
  const section = list.parentElement;
  const status = element('p', null, 'muted');
  status.setAttribute('role', 'status');
  const more = element('button', 'Show more');
  more.setAttribute('aria-controls', list.id);
  more.hidden = true;
  section.append(status, more);
  const load = pagedList({
    list, status, more, label: section.querySelector('h2').textContent.toLowerCase(),
    fetchPage(offset) {
      const url = path + '/' + route + '?offset=' + offset;
      if (route === 'measurement-sets') return measurementData(url).then(data => ({data}));
      return read(url);
    },
    rows(data) {
      if (data[key].some(r => r.vehicle_id && r.vehicle_id !== job.vehicle_id)) {
        throw new Notice('This work record moved. Refresh the page.');
      }
      return Promise.all(data[key].map(row => render(row, job.vehicle_id)));
    },
    empty: key === 'attachments' ? 'No files attached.' : null,
    ...(key === 'attachments' && fileThumbnails),
    rendered(data, hasRows) {
      section.hidden = !hasRows && key !== 'attachments';
      if (section.hidden) return $('#work-title');
    },
    unavailable() { section.hidden = false; }
  });
  load();
  return load;
}

function addMeasurements(vehicle, record, crew, measurements, activity) {
  const button = $('#add-measurement');
  const services = $('#edit-work-services');
  // Both editors use the visit version. Accept a new version only when
  // the checkpoint is the only change to the job the user reviewed.
  const reload = sectionLoader($('#checkpoint-status'), 'job odometer', async ({id, reading}) => {
    const current = await read(path);
    const slot = 'odometer_' + reading.checkpoint + '_id';
    const { [slot]: linked, ...unchanged } = current.data;
    if (linked !== id || workSnapshot(unchanged) !== workSnapshot(record.data)) {
      throw new Notice('Reading saved. The job also changed. Reload to review the latest version.');
    }
    await header(current.data, crew);
    return current;
  }, current => {
    Object.assign(record, current);
    services.disabled = button.disabled = false;
    return button;
  });
  measurementEditor(vehicle, {work: {id, record}, saved(result) {
    if (result.reading) {
      services.disabled = button.disabled = true;
      reload(result);
    } else {
      measurements();
      activity();
    }
  }});
}

start(async (user, preferences, crew) => {
  if (!/^[a-f0-9-]{36}$/.test(id)) throw new Notice('Invalid work record.');
  const record = await read(path);
  const job = record.data;
  const vehicle = await selectedVehicle(job.vehicle_id, user, preferences.data);
  if (pageSignal.aborted) return;
  document.title = job.summary + ' · ' + vehicle.display_name + ' · ' + $('.brand strong').textContent;
  $('#vehicle-link').href = '/app/vehicle/' + vehicle.id;
  $('#vehicle-link span').textContent = vehicle.display_name;
  $('#work-timeline').href = $('#vehicle-link').href + '/timeline' + location.hash;
  billing(job);
  const outcomes = new Map(job.squawks?.map(item => [item.squawk_id, item.outcome]));
  // Leave the visit usable while its independently paged lists load.
  const files = collection('#work-files', 'media-attachments', 'attachments', evidence, job);
  const activity = journal(id, user, crew, files, async key => {
    const set = await measurementData('measurement-sets/' + key);
    if (set.work_record_id !== id) throw new Notice('This measurement moved. Refresh the activity.');
    const row = await observation({...set, id: key, notes: undefined});
    row.open = true;
    return row;
  });
  const measurements = collection('#work-measurements', 'measurement-sets', 'measurement_sets', observation, job);
  if (outcomes.size) {
    collection('#work-squawks', 'squawks', 'squawks', item => {
      if (!outcomes.has(item.id)) throw new Notice('The linked squawks changed. Reload the visit.');
      return squawk(item, vehicle.id, outcomes.get(item.id));
    }, job);
  }
  if (job.services?.length) {
    collection('#work-changes', 'wheel-changes', 'wheel_changes', wheelChange, job);
    collection('#work-mountings', 'tire-mountings', 'tire_mountings', mounting, job);
  }
  workServices(path, record, user.role);
  await header(job, crew);
  if (!pageSignal.aborted && canEdit(user.role)) addMeasurements(vehicle, record, crew, measurements, activity);
});
