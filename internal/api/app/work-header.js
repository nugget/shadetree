import {calendar, meter, money, quantity} from './format.js';
import {onSave} from './forms.js';
import {squawkState, workLamps} from './indicators.js';
import {lampPanel} from './lamp-panel.js';
import {measurementEditor} from './measurement.js';
import {field} from './records.js';
import {$, canEdit, element, Notice, read, sectionLoader, setStatus} from './shell.js';
import {vehicleBanner} from './vehicles.js';
import {visitEdit, workServices, workSnapshot} from './work-services.js';

function navigation() {
  const panel = lampPanel($('#lamps'), activate);
  const lamps = workLamps();
  const activity = lamps.find(item => item.key === 'journal');
  const filters = new URLSearchParams(location.hash.slice(1));
  const initial = filters.get('lamp');
  filters.delete('lamp');
  $('#work-timeline').href = $('#vehicle-link').href + '/timeline' + (filters.size ? '#' + filters : '');
  function select(current) {
    panel.select(current.key);
    for (const lamp of lamps) $('#' + lamp.controls).hidden = lamp.key !== current.key;
  }
  function activate(lamp) {
    select(lamp);
    // Keep the job's view alongside the timeline filters that led here.
    const view = new URLSearchParams(filters);
    if (lamp.key !== activity.key) view.set('lamp', lamp.key);
    history.replaceState(null, '', location.pathname + (view.size ? '#' + view : ''));
  }
  panel.render(lamps);
  select(lamps.find(item => item.key === initial) || activity);
  let state = 'idle';
  return {
    showActivity: () => activate(activity),
    showSquawks(reports, offset) {
      const next = squawkState(reports, offset ? state : undefined);
      if (state === next) return;
      state = next;
      panel.render(workLamps(state));
    }
  };
}

function phase(job) {
  const facts = $('#work-facts');
  facts.replaceChildren();
  if (job.started_on) field(facts, 'Started', calendar(job.started_on));
  if (job.completed_on) field(facts, 'Completed', calendar(job.completed_on));
  field(facts, 'Total', money(job.cost, job.currency));
  facts.hidden = !facts.childElementCount;
  const state = $('#work-state');
  state.dataset.phase = job.completed_on ? 'complete' : job.started_on ? 'started' : 'pending';
  state.textContent = {complete: 'Complete', started: 'In progress', pending: 'Pending'}[state.dataset.phase];
  $('#work-day').textContent = job.completed_on ? 'Completed ' + calendar(job.completed_on) :
    job.started_on ? 'Started ' + calendar(job.started_on) : '';
}

function lock(owner, locked) {
  for (const button of document.querySelectorAll('#checkpoints button, #complete-work, #edit-work-services, #add-measurement, [data-edit-measurement]')) {
    if (button !== owner) button.disabled = locked;
  }
}

function checkpoint(key, reading, complete, edit) {
  const label = 'Odometer ' + key;
  const box = element(edit ? 'button' : 'div', null, 'job-reading');
  box.id = 'odometer-' + key;
  const top = element('span', label, 'reading-label');
  if (edit) {
    const icons = $('#checkpoint-icons').content;
    top.append((reading ? icons.lastElementChild : icons.firstElementChild).cloneNode(true));
    box.setAttribute('aria-haspopup', 'dialog');
    box.onclick = () => edit(key);
  }
  const value = element('strong', edit && !complete ? 'Record' : '—');
  if (reading) {
    value.textContent = quantity(reading.reading);
    value.append(element('span', ' ' + reading.unit));
  }
  let hint = reading ? calendar(reading.observed_on) : complete || !edit ? 'Not recorded' : 'Optional';
  if (reading && ['reported', 'synthetic'].includes(reading.origin)) hint += ' · ' + reading.origin;
  if (edit && !complete && key === 'out' && (!reading || reading.origin === 'synthetic')) {
    hint = reading ? 'Synthetic · needs reading' : 'Required to complete';
    box.classList.add('required');
  }
  box.append(top, value, element('small', hint));
  return box;
}

async function readCheckpoint(job, key) {
  const id = job['odometer_' + key + '_id'];
  if (!id) return null;
  const result = await read('odometer-readings/' + id);
  if (result.data.vehicle_id !== job.vehicle_id) throw new Notice('This reading moved. Refresh the work record.');
  return result;
}

function completion(path, record, readings, refresh) {
  const button = $('#complete-work');
  const dialog = $('#completion');
  const form = dialog.querySelector('form');
  const fields = form.querySelector('fieldset');
  const date = $('#completed-on');
  const confirm = $('#confirm-completion');
  const cancel = $('#cancel-completion');
  const status = $('#completion-error');
  const load = sectionLoader($('#completion-loading'), 'completion date',
    () => read('vehicles/' + record.data.vehicle_id + '/overview'), ({data}) => {
      const job = record.data;
      date.min = job.started_on || '';
      date.max = date.value = data.as_of;
      const facts = $('#completion-facts');
      facts.replaceChildren();
      field(facts, 'Odometer in', readings.in ? meter(readings.in.data) : 'Not recorded');
      field(facts, 'Odometer out', meter(readings.out.data));
      $('#completion-effects').textContent = [
        job.services?.length && 'Performed services will count toward reminders.',
        job.squawks?.length && 'Linked squawks and driving restrictions stay as they are.'
      ].filter(Boolean).join(' ');
      fields.hidden = confirm.disabled = false;
      return date;
    });
  const save = visitEdit(path, record, pending => {
    lock(button, pending);
    fields.disabled = pending;
    confirm.textContent = pending ? 'Check save' : 'Confirm completion';
    cancel.textContent = pending ? 'Close' : 'Cancel';
    button.querySelector('span').textContent = pending ? 'Check completion' : 'Complete work';
  });
  cancel.onclick = () => dialog.close();
  onSave(form, status, async () => {
    if (confirm.disabled) return;
    await save(() => ({completed_on: date.value}));
    dialog.close();
    refresh();
    setStatus($('#completion-status'), 'Work completed ' + calendar(record.data.completed_on) + '.');
    $('#work-title').focus({preventScroll: true});
  });
  return () => {
    if (!fields.disabled) {
      fields.hidden = confirm.disabled = true;
      setStatus(status);
      load();
    }
    dialog.showModal();
  };
}

export function workHeader(vehicle, role, preferences, id, record, saved) {
  const path = 'work-records/' + id;
  vehicleBanner(vehicle);
  const sections = navigation();
  const readings = {};
  const serviceRefresh = workServices(path, record, role, lock);
  const finish = $('#complete-work');
  const meters = $('#checkpoints');
  const editable = canEdit(role);
  let edit, review;
  function ready() {
    return Boolean(readings.out && readings.out.data.origin !== 'synthetic');
  }
  function render() {
    const job = record.data;
    phase(job);
    const summary = $('#measurement-odometers');
    summary.replaceChildren();
    for (const key of ['in', 'out']) {
      const reading = readings[key]?.data;
      if (reading) field(summary, 'Odometer ' + key, meter(reading), calendar(reading.observed_on));
    }
    summary.hidden = !summary.childElementCount;
    finish.hidden = !editable || Boolean(job.completed_on);
    finish.classList.toggle('ready', ready());
    meters.replaceChildren(...['in', 'out'].map(key => checkpoint(key, readings[key]?.data, job.completed_on, edit?.open)));
  }
  // A checkpoint create changes the job version. Accept only that change,
  // including after an interrupted response or a delayed retry.
  const reload = sectionLoader($('#checkpoint-status'), 'job odometer', async result => {
    const current = result ? await read(path) : record;
    if (result) {
      const slot = 'odometer_' + result.reading.checkpoint + '_id';
      const {[slot]: linked, ...other} = current.data;
      const expected = {...record.data};
      delete expected[slot];
      if (linked !== result.id || workSnapshot(other) !== workSnapshot(expected)) {
        throw new Notice('Reading saved. The job also changed. Reload to review the latest version.');
      }
    }
    const [intake, outgoing] = await Promise.all([readCheckpoint(current.data, 'in'), readCheckpoint(current.data, 'out')]);
    return {current, intake, outgoing};
  }, ({current, intake, outgoing}, result) => {
    Object.assign(record, current);
    Object.assign(readings, {in: intake, out: outgoing});
    render();
    lock(null, false);
    if (result && !document.querySelector('dialog[open]')) {
      if (result.closing && ready()) review();
      else if (document.activeElement === document.body) $('#odometer-' + result.reading.checkpoint).focus({preventScroll: true});
    }
    return $('#work-title');
  }, () => {
    if (meters.childElementCount) return;
    for (const key of ['in', 'out']) {
      const box = checkpoint(key, null, false);
      if (record.data['odometer_' + key + '_id']) box.querySelector('small').textContent = 'Unavailable';
      meters.append(box);
    }
  });
  if (editable) {
    review = completion(path, record, readings, () => { render(); serviceRefresh(); });
    edit = measurementEditor(vehicle, {preferences, work: {id, record, readings, lock}, saved(result) {
      if (result.reading) {
        lock(null, true);
        reload(result);
      } else saved();
    }});
    finish.onclick = () => ready() ? review() : edit.open('out', true);
  }
  phase(record.data);
  lock(null, true);
  reload();
  return {...sections, measure: edit};
}
