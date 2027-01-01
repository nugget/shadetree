import {refreshMetricNames} from './activity.js';
import {distanceUnit, setDistanceUnit} from './distance.js';
import {onSave} from './forms.js';
import {meter} from './format.js';
import {defLimit} from './indicators.js';
import {correctSet, loadCorrection, panelFields, wireReadings} from './measurement-edit.js';
import {
  decimalToken, distanceToken, measurementChoices, metricName, odometerValue, oilAnalysis, withinHundred, workshopCheck
} from './measurement-values.js';
import {attachmentPicker, uploadOriginal} from './media.js';
import {$, creator, element, Notice, pageSignal, read, request, sectionLoader, setStatus} from './shell.js';
import {deviceTime, timestampChooser} from './timestamp.js';
import {wheelReadings} from './wheel-readings.js';

const units = name => $('#measurement-kind').form.elements[name];

function show(selector, visible) {
  const block = $(selector);
  block.hidden = !visible;
  const control = block.matches('fieldset, input') ? block : block.querySelector('input, select');
  control.disabled = !visible;
}

function number(input, metric) {
  const token = metric.def_report ? distanceToken(input.value) : decimalToken(input.value);
  if (metric.def_report && token == null) {
    if (metric.unit === '%') throw new Notice('Enter a percentage from 0 to 100 with up to four decimal places.');
    throw new Notice('Enter a nonnegative distance with up to ten whole and four decimal places.');
  }
  if (token == null) throw new Notice('Enter a number using a decimal point, without the unit.');
  if (metric.key && token.startsWith('-')) throw new Notice('Enter a nonnegative reading.');
  if ((metric.unit === '%' || metric.unit === 'Shore A') && !withinHundred(token)) {
    throw new Notice('Enter a reading between 0 and 100.');
  }
  return token;
}

function readings(metric) {
  const {def_report} = metric;
  if (def_report) {
    if (metric.result_kind === 'boolean') return [{def_report, boolean_value: true}];
    return [{def_report, value: number($('#def-value'), metric), unit: metric.unit || units('def-unit').value}];
  }
  if (metric.result_kind === 'boolean') return [{boolean_value: $('#measurement-answer').value === 'yes'}];
  const unit = metric.unit || (metric.tire ? units('measurement-' + metric.key).value : $('#measurement-unit').value.trim());
  if (!unit) throw new Notice('Enter the unit shown on your measuring tool.');
  if ($('#measurement-layout').value === 'single') {
    const qualifier = metric.fluid ? $('#measurement-comparison').value || undefined : undefined;
    return [{value: number($('#measurement-value'), metric), unit, qualifier}];
  }
  const point = metric.key === 'pressure' ? undefined : $('#measurement-point').value.trim() || undefined;
  const results = [];
  for (const input of document.querySelectorAll('#wheel-values input')) {
    if (!input.value.trim()) {
      if (metric.complete) throw new Notice('Enter a reading for every position.');
      continue;
    }
    results.push({position: input.dataset.position, point, value: number(input, metric), unit});
  }
  if (!results.length) throw new Notice('Enter at least one reading.');
  return results;
}

function numericFields(metric) {
  const pads = metric?.key === 'pads';
  const pressure = metric?.key === 'pressure';
  show('#reading-options', !pads && !metric?.fluid);
  show('#measurement-unit', !metric?.tire);
  show('#measurement-pressure', pressure);
  show('#measurement-tread', metric?.key === 'tread');
  const fixed = $('#measurement-fixed-unit');
  fixed.textContent = metric?.unit || '';
  fixed.hidden = !fixed.textContent;
  show('#pressure-check', pressure);
  show('#fluid-comparison', metric?.fluid);
  show('#measuring-point', !pressure);
  show('#pad-gauge', pads);
  $('#measurement-label').textContent = metric?.fluid ? metric.name + ' (' + metric.unit + ')' : 'Value';
  $('#measurement-comparison').value = '';
  $('#measurement-unit').value = '';
  $('#measurement-value').value = '';
  $('#measurement-point').value = '';
  $('#wheel-hint').hidden = pressure;
  $('#wheel-hint').textContent = pads ? 'Enter all four thicknesses in mm or tap the gauge sizes below.' :
    'Leave any position you didn’t measure blank.';
}

function defFields(reports, unit) {
  const report = $('#def-report');
  report.replaceChildren(...reports.map(item => new Option(item.label, item.def_report)));
  const range = units('def-unit');
  const meter = units('def-odometer-unit');
  setDistanceUnit(range, unit);
  setDistanceUnit(meter, unit);
  range[0].required = true;
  const current = () => reports[report.selectedIndex];
  function preview() {
    const hint = $('#def-hint');
    const value = odometerValue($('#def-value').value);
    const reading = odometerValue($('#def-odometer').value);
    if (reading == null) hint.textContent = 'Add the odometer to check trips in Look ahead.';
    else if (value == null) hint.textContent = 'Enter the distance left to see the estimated limit.';
    else if (!range.value || !meter.value) hint.textContent = 'Choose mi or km for each distance.';
    else {
      const {endpoint} = defLimit({value, reported_unit: range.value, reading, unit: meter.value});
      hint.textContent = 'Estimated limit · ' + endpoint;
    }
  }
  report.onchange = () => {
    const item = current();
    const level = item.def_report === 'level';
    const distance = !level && item.result_kind === 'numeric';
    $('#def-value').value = '';
    $('#def-unit-label').textContent = level ? 'Level (%)' : 'Distance left';
    show('#def-reading', level || distance);
    show('#def-unit-options', distance);
    $('#new-metric-hint').hidden = Boolean(item.id);
    $('#def-recommended').textContent = distance ? 'Recommended' : 'Optional';
    $('#measure-def').oninput = distance ? preview : null;
    if (distance) preview();
    else $('#def-hint').textContent = level ? 'A percentage alone gives no distance estimate.' :
      'Add the odometer to keep this report with its mileage.';
  };
  if (reports.length) report.onchange();
  return current;
}

function resultFields(metric) {
  show('#measure-def', metric?.def_report);
  show('#measure-numeric', !metric?.def_report && metric?.result_kind === 'numeric');
  show('#measure-boolean', !metric?.def_report && metric?.result_kind === 'boolean');
}

function correctionFields(record, showLayout) {
  const {data, metric} = record;
  const [first] = data.readings;
  const title = $('#measurement-name');
  title.textContent = metric?.name || 'Recorded readings';
  title.hidden = false;
  const kind = $('#measurement-kind');
  kind.parentElement.hidden = kind.disabled = true;
  show('#new-metric', false);
  $('#new-metric-hint').hidden = true;
  show('#measure-odometer', false);
  show('#measure-results', true);
  show('#saved-results', !metric);
  show('#def-extras', false);
  const guidance = $('#measurement-guidance');
  guidance.textContent = data.odometer_reading_id ? 'The linked odometer reading stays unchanged.' : '';
  guidance.hidden = !guidance.textContent;
  const notes = $('#measurement-notes');
  notes.value = data.notes || '';
  record.initialNotes = notes.value;
  resultFields(metric);
  numericFields(metric);
  showLayout(metric, metric?.result_kind === 'numeric' && !metric.def_report ? data.readings : null);
  if (!metric) return panelFields(record, number);
  if (metric.def_report) {
    defFields([metric], first.unit);
    $('#def-report').parentElement.hidden = $('#def-report').disabled = true;
    $('#def-value').value = first.value ?? '';
  } else if (metric.result_kind === 'boolean') {
    $('#measurement-answer').value = first.boolean_value ? 'yes' : 'no';
  } else {
    if (metric.tire && !metric.unit) units('measurement-' + metric.key).value = first.unit;
    $('#measurement-unit').value = first.unit;
    $('#measurement-value').value = first.value;
    $('#measurement-point').value = first.point || '';
    $('#measurement-comparison').value = first.qualifier || '';
    $('#wheel-hint').hidden = true;
  }
  return () => readings(metric);
}

function options(metrics, job, unit, directDEF, showLayout) {
  const kind = $('#measurement-kind');
  const checkpoint = $('#measurement-checkpoint');
  show('#checkpoint-label', Boolean(job));
  for (const opt of checkpoint.options) opt.disabled = Boolean(job?.['odometer_' + opt.value + '_id']);
  checkpoint.value = job?.odometer_in_id ? 'out' : 'in';
  const full = job?.odometer_in_id && job.odometer_out_id;
  const odo = new Option(full ? 'Odometer (both checkpoints recorded)' : 'Odometer', 'meter');
  odo.disabled = Boolean(full);
  kind.replaceChildren(odo);
  const choices = measurementChoices(metrics);
  const reports = choices.find(item => item.key === 'def')?.reports || [];
  if (directDEF && !reports.length) throw new Notice('No active DEF measurement types. Check the workshop catalog.');
  const report = defFields(reports, unit);
  for (const item of choices) kind.append(new Option(item.name, item.key || item.id));
  kind.append(new Option('New measurement type…', 'new'));
  kind.selectedIndex = full ? 1 : 0;
  if (directDEF) kind.value = 'def';

  const type = $('#metric-kind');
  function definition() {
    if (kind.value === 'new') return {name: $('#metric-name').value.trim(), result_kind: type.value};
    if (kind.value === 'def') return report();
    return choices.find(item => (item.key || item.id) === kind.value);
  }
  type.onchange = () => resultFields(definition());
  kind.onchange = () => {
    const metric = definition();
    show('#new-metric', kind.value === 'new');
    $('#new-metric-hint').hidden = !metric || Boolean(metric.id);
    show('#measure-odometer', !metric);
    show('#measure-results', Boolean(metric));
    $('#measurement-answer').value = '';
    numericFields(metric);
    showLayout(metric);
    type.onchange();
  };
  kind.onchange();
  function selection() {
    const metric = definition();
    if (kind.value === 'new') {
      if (!metric.name) throw new Notice('Name the new measurement type.');
      if (metricName(metric.name) === 'odometer') throw new Notice('Choose Odometer to record mileage.');
      if (oilAnalysis(metric.name)) throw new Notice('Record oil analysis as a complete panel through the API.');
      const check = workshopCheck(metric.name);
      if (check && choices.some(item => item.key === check.key)) throw new Notice('Choose ' + check.name + ' from the list.');
      if (check || metrics.some(item => metricName(item.name) === metricName(metric.name))) {
        throw new Notice('This name is already in the workshop catalog. Choose an existing type or use a different name.');
      }
    }
    return metric;
  }
  // If the observation is rejected, corrections must reuse the new type.
  function added(metric) {
    if (!metric.key && !metric.def_report) {
      metrics.push(metric);
      choices.push(metric);
      kind.add(new Option(metric.name, metric.id), kind.selectedIndex);
      kind.value = metric.id;
      show('#new-metric', false);
    }
    $('#new-metric-hint').hidden = true;
  }
  return {selection, added};
}

// The reading has its own version. Keep its source instant and offset
// intact, even when two checkpoints or another record share this ID.
function correction(work, checkpoint, original, changes) {
  const job = work.record;
  const id = job.data['odometer_' + checkpoint + '_id'];
  const path = 'odometer-readings/' + id;
  const value = {...original.data, ...changes};
  let checkOnly = false;
  return async () => {
    if (!checkOnly) {
      const current = await read('work-records/' + work.id);
      if (current.version !== job.version) throw new Notice('This work record changed. Reload and review it before saving.');
      try {
        await request(path, {method: 'PUT', version: original.version, value});
      } catch (error) {
        if (error instanceof Notice || pageSignal.aborted) throw error;
        // A lost response must not cause a second correction.
      }
      checkOnly = true;
    }
    const current = await read(path);
    // PostgreSQL returns a newly supplied instant in UTC. For existing
    // times, keep comparing the exact stored value, including microseconds.
    if (Object.keys(value).some(key => key === 'observed_at' && !original.data.observed_at ?
      Date.parse(current.data[key]) !== Date.parse(value[key]) : current.data[key] !== value[key])) {
      if (current.version === original.version) throw new Notice('The reading was not saved. Try again.');
      throw new Notice('This reading changed. Reload to review the latest value.');
    }
    return {reading: {...value, checkpoint}, id, message: 'Odometer corrected. ' + meter(value)};
  };
}

function odometerFields(work, target, closing) {
  const original = work?.readings[target]?.data;
  const kind = $('#measurement-kind');
  kind.parentElement.hidden = kind.disabled = Boolean(target);
  const slot = $('#measurement-checkpoint');
  if (target) {
    kind.options[0].disabled = false;
    kind.selectedIndex = 0;
    kind.onchange();
    slot.value = target;
    show('#checkpoint-label', false);
  }
  $('#measurement-distance-label').textContent = target ? 'Odometer ' + target : 'Odometer';
  const input = $('#measurement-meter');
  const unit = units('measurement-distance');
  unit[0].required = true;
  const origin = $('#measurement-origin');
  while (origin.options.length > 2) origin.remove(2);
  const guidance = $('#measurement-guidance');
  guidance.textContent = [
    closing && 'Record the outgoing reading before completing the work.',
    original && 'A correction changes this reading everywhere it is linked.',
    original?.observed_at && 'The original date and time stay with this reading.'
  ].filter(Boolean).join(' ');
  guidance.hidden = !guidance.textContent;
  if (original) {
    input.value = original.reading;
    unit.value = original.unit;
    if (!original.origin) origin.add(new Option('Unknown', ''));
    if (original.origin === 'synthetic') origin.add(new Option('Synthetic', 'synthetic'));
    origin.value = original.origin || '';
  }
  const same = $('#same-as-in');
  const intake = work?.readings.in?.data;
  slot.onchange = () => {
    same.hidden = !intake || intake.origin === 'synthetic' || slot.value !== 'out' || Boolean(original);
    if (same.hidden) return;
    same.textContent = 'Same as in · ' + meter(intake);
    same.onclick = () => {
      input.value = intake.reading;
      unit.value = intake.unit;
      input.focus();
    };
  };
  slot.onchange();
  return original ? 'Save correction' : closing ? 'Save and review' : 'Save measurement';
}

function odometer(input, unit) {
  const reading = odometerValue(input);
  if (reading == null) throw new Notice('Enter a nonnegative odometer reading with up to ten whole and four decimal places.');
  if (!unit) throw new Notice('Choose the odometer unit.');
  return {reading, unit};
}

// A rejected observation can be edited and submitted again. Reuse its
// uploaded original while the same file remains selected.
function dashboardPhoto(form, status) {
  const files = attachmentPicker(form, status);
  const originals = new WeakMap();
  return () => {
    const [file, extra] = files();
    if (extra) throw new Notice('Choose one dashboard photo.');
    if (!file) return;
    if (!originals.has(file)) originals.set(file, {file, key: crypto.randomUUID()});
    return originals.get(file);
  };
}

// A new workshop definition, original and observation have separate receipts.
// Keep them with the submitted values until the save is confirmed.
function submission(vehicle, work, choices, selectedPhoto, {day, at, zone}) {
  const metric = choices.selection();
  const base = {vehicle_id: vehicle.id, observed_on: day};
  if (at) Object.assign(base, {observed_at: at, time_zone: zone});
  if (!metric) {
    const reading = odometer($('#measurement-meter').value, units('measurement-distance').value);
    const checkpoint = work && $('#measurement-checkpoint').value;
    const origin = $('#measurement-origin').value || undefined;
    const changes = {...base, ...reading, origin};
    const original = work?.readings[checkpoint];
    if (original) return correction(work, checkpoint, original, changes);
    const value = {...changes, checkpoint};
    const create = creator(work ? 'work-records/' + work.id + '/odometer-readings' : 'odometer-readings', work?.record.version);
    return async () => ({reading: value, id: await create(value), message: 'Odometer saved. ' + meter(value)});
  }
  const items = wireReadings(readings(metric));
  const def = Boolean(metric.def_report);
  if (def && $('#def-odometer').value.trim()) {
    base.odometer = odometer($('#def-odometer').value, units('def-odometer-unit').value);
  }
  const photo = def && selectedPhoto();
  const notes = $('#measurement-notes').value.trim() || undefined;
  const define = creator('metrics');
  const create = creator('measurement-sets');
  return async () => {
    if (!metric.id) {
      metric.id = await define({name: metric.name, result_kind: metric.result_kind});
      if (pageSignal.aborted) throw pageSignal.reason;
      choices.added(metric);
    }
    refreshMetricNames();
    if (photo) {
      photo.id ??= await uploadOriginal(photo.file, photo.key);
      if (pageSignal.aborted) throw pageSignal.reason;
      base.media_id = photo.id;
    }
    const id = await create({...base, work_record_id: work?.id, notes,
      readings: items.map(item => ({metric_id: metric.id, ...item}))});
    return {id, def, message: metric.name + ' saved.'};
  };
}

export function measurementEditor(vehicle, {preferences, overview, work, saved, choose}) {
  const button = $('#add-measurement');
  const dialog = $('#measurement-editor');
  const form = dialog.querySelector('form');
  const fields = form.querySelector('fieldset');
  const status = $('#measurement-status');
  const selectedPhoto = dashboardPhoto(form, status);
  const time = timestampChooser($('#measurement-time'));
  const wheels = wheelReadings(dialog);
  const submit = $('#save-measurement');
  const discard = $('#discard-measurement');
  let choices, pending, closing, saveLabel, edit, results;
  const load = sectionLoader($('#measurement-loading'), 'measurement choices', async target => {
    if (target?.setID) return {record: await loadCorrection(target.setID, vehicle.id, work?.id)};
    const view = overview?.();
    const lookup = !view && !work?.readings[target] && !distanceUnit(vehicle, preferences);
    const [catalog, latest] = await Promise.all([target && target !== 'def' ? null : read('metrics'),
      lookup ? read('vehicles/' + vehicle.id + '/overview') : null]);
    return {metrics: catalog?.data.metrics || [], unit: distanceUnit(vehicle, preferences, view || latest?.data)};
  }, ({metrics, unit, record}, target) => {
    form.reset();
    edit = record;
    const layout = wheels(vehicle.id);
    let first;
    if (edit) {
      time.set(edit.time);
      results = correctionFields(edit, layout);
      saveLabel = 'Save correction';
      first = fields.querySelector('input:enabled:not([type=radio]), select:enabled, textarea:enabled');
    } else {
      $('#measurement-name').hidden = true;
      show('#saved-results', false);
      show('#def-extras', true);
      $('#def-report').parentElement.hidden = $('#def-report').disabled = false;
      const directDEF = target === 'def';
      choices = options(metrics, work?.record.data, unit, directDEF, layout);
      setDistanceUnit(units('measurement-distance'), unit);
      saveLabel = odometerFields(work, directDEF ? null : target, closing);
      first = directDEF ? $('#def-report') : target ? $('#measurement-meter') : $('#measurement-kind');
    }
    submit.textContent = saveLabel;
    fields.hidden = submit.disabled = false;
    if (document.activeElement === $('#measurement-title') && matchMedia('(pointer: fine)').matches) first.focus();
    return first;
  });
  function retry(attempt) {
    pending = attempt;
    fields.disabled = Boolean(pending);
    discard.hidden = !pending;
    submit.textContent = pending ? 'Retry measurement' : saveLabel;
    if (work) work.lock(button, Boolean(pending));
    else for (const action of document.querySelectorAll('[data-edit-measurement]')) action.disabled = Boolean(pending);
  }
  button.hidden = false;
  button.onclick = () => {
    if (!choose || pending) return open();
    choose(selected => {
      vehicle = selected;
      open();
    });
  };
  function correctionButton(id) {
    const action = element('button', 'Correct measurement');
    action.type = 'button';
    action.dataset.editMeasurement = id;
    action.disabled = button.disabled || Boolean(pending);
    action.setAttribute('aria-haspopup', 'dialog');
    action.onclick = () => open({setID: id});
    return action;
  }
  function open(target, completing = false) {
    if (!pending) {
      $('#measurement-title').textContent = target?.setID ? 'Correct measurement' : 'Record measurement';
      closing = completing;
      if (!target?.setID) {
        const original = work?.readings[target]?.data;
        time.set(original ? {day: original.observed_on, at: original.observed_at, zone: original.time_zone} : deviceTime(),
          Boolean(original?.observed_at));
      }
      $('#measurement-destination').textContent = work ? vehicle.display_name + ' · ' + work.record.data.summary : vehicle.display_name;
      setStatus($('#measurement-saved'));
      setStatus(status);
      fields.hidden = submit.disabled = true;
      load(target);
    }
    dialog.showModal();
  }
  $('#cancel-measurement').onclick = () => dialog.close();
  dialog.onclose = () => {
    if (!pending && !dialog.open) form.reset();
  };
  discard.onclick = () => {
    if (!confirm('Discard this retry? Any measurement, photo or type already saved will stay in the archive.')) return;
    retry(null);
    dialog.close();
  };
  onSave(form, status, async () => {
    if (submit.disabled) return;
    if (closing && $('#measurement-origin').value === 'synthetic') {
      throw new Notice('Check the actual reading and choose its source before completing work.');
    }
    const attempt = pending || (edit ? correctSet(edit, time.value, results()) :
      submission(vehicle, work, choices, selectedPhoto, time.value));
    let result;
    try {
      result = await attempt();
    } catch (error) {
      if (pageSignal.aborted) return;
      if (error instanceof Notice) {
        retry(null);
        throw error;
      }
      retry(attempt);
      throw new Notice('Could not confirm the save. Retry here to check the same measurement.');
    }
    if (pageSignal.aborted) return;
    retry(null);
    dialog.close();
    setStatus($('#measurement-saved'), result.message);
    saved?.({...result, closing});
  });
  return {open, correctionButton};
}
