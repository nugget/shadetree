import {refreshMetricNames} from './activity.js';
import {onSave} from './forms.js';
import {meter} from './format.js';
import {
  decimalToken, distanceToken, measurementChoices, metricName, odometerValue, oilAnalysis, withinHundred, workshopCheck
} from './measurement-values.js';
import {attachmentPicker, uploadOriginal} from './media.js';
import {$, creator, Notice, pageSignal, read, request, sectionLoader, setStatus} from './shell.js';

const corners = () => [...document.querySelectorAll('#wheel-values input')];

function show(selector, visible) {
  const block = $(selector);
  block.hidden = !visible;
  const control = block.matches('fieldset') ? block : block.querySelector('input, select');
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
  // Reading values have arbitrary precision. Never round through Number.
  if (!JSON.rawJSON) throw new Notice('Use a newer browser to save exact measurements.');
  return JSON.rawJSON(token);
}

function readings(metric) {
  const {def_report} = metric;
  if (def_report) {
    if (metric.result_kind === 'boolean') return [{def_report, boolean_value: true}];
    return [{def_report, value: number($('#def-value'), metric), unit: metric.unit || $('#def-unit').value}];
  }
  if (metric.result_kind === 'boolean') return [{boolean_value: $('#measurement-answer').value === 'yes'}];
  const unit = metric.key === 'pressure' ? $('#measurement-pressure').value : metric.unit || $('#measurement-unit').value.trim();
  if (!unit) throw new Notice('Enter the unit shown on your measuring tool.');
  if (!metric.four && $('#measurement-layout').value === 'single') {
    const qualifier = metric.fluid ? $('#measurement-comparison').value || undefined : undefined;
    return [{value: number($('#measurement-value'), metric), unit, qualifier}];
  }
  const point = metric.key === 'pressure' ? undefined : $('#measurement-point').value.trim() || undefined;
  const results = [];
  for (const input of corners()) {
    if (input.value.trim()) results.push({position: input.name, point, value: number(input, metric), unit});
  }
  if (metric.four && results.length !== 4) throw new Notice('Enter all four wheel readings.');
  if (!results.length) throw new Notice('Enter at least one reading.');
  return results;
}

// The buttons follow the gauge blades. Leave the keyboard available for
// precise measurements from a different tool.
function padGauge(inputs) {
  const position = $('#pad-position');
  let target;
  function select(input) {
    target = input;
    position.textContent = input.labels[0].textContent;
    for (const field of inputs) field.classList.toggle('gauge-target', field === input);
  }
  select(inputs[0]);
  for (const input of inputs) input.onfocus = () => select(input);
  for (const button of document.querySelectorAll('.gauge-sizes button')) {
    button.onclick = () => {
      target.value = button.textContent;
      select(inputs.find(field => !field.value.trim()) || target);
    };
  }
}

function numericFields(metric) {
  const layout = $('#measurement-layout');
  const pads = metric?.key === 'pads';
  const pressure = metric?.key === 'pressure';
  show('#reading-options', !metric?.four && !metric?.fluid);
  show('#pressure-unit', pressure);
  show('#fluid-comparison', metric?.fluid);
  show('#measuring-point', !pressure);
  show('#pad-gauge', pads);
  $('#measurement-label').textContent = metric?.fluid ? metric.name + ' (' + metric.unit + ')' : 'Value';
  $('#measurement-comparison').value = '';
  $('#measurement-unit').value = metric?.unit || '';
  $('#measurement-unit').readOnly = Boolean(metric?.unit);
  $('#measurement-value').value = '';
  $('#measurement-point').value = '';
  $('#corner-hint').textContent = pads ? 'Enter all four thicknesses in mm or tap the gauge sizes below.' :
    pressure ? 'Enter the pressure at all four wheels.' : 'Leave any position you didn’t measure blank.';
  const inputs = corners();
  for (const input of inputs) {
    input.value = '';
    input.required = Boolean(metric?.four);
    input.classList.remove('gauge-target');
    input.onfocus = null;
  }
  if (pads) padGauge(inputs);
  layout.value = metric?.four || metric?.key === 'durometer' ? 'corners' : 'single';
  layout.onchange = () => {
    show('#one-reading', layout.value === 'single');
    show('#corner-readings', layout.value === 'corners');
  };
  layout.onchange();
}

function defFields(reports, unit) {
  const report = $('#def-report');
  report.replaceChildren(...reports.map(item => new Option(item.label, item.def_report)));
  $('#def-unit').value = $('#def-odometer-unit').value = unit;
  const clock = $('#def-time');
  const offset = $('#def-offset');
  clock.oninput = offset.oninput = () => {
    offset.required = Boolean(clock.value);
    offset.disabled = !clock.value;
    offset.setCustomValidity(clock.value && offset.value === '-00:00' ? 'Use a known UTC offset.' : '');
  };
  clock.oninput();
  const current = () => reports[report.selectedIndex];
  report.onchange = () => {
    const item = current();
    const level = item.def_report === 'level';
    const distance = !level && item.result_kind === 'numeric';
    $('#def-value').value = '';
    $('#def-label').textContent = level ? 'Level (%)' : 'Distance left';
    show('#def-reading', level || distance);
    show('#def-distance', distance);
    $('#new-metric-hint').hidden = Boolean(item.id);
    $('#def-hint').textContent = distance ?
      'Look ahead needs the odometer shown with this range. You can save the warning without it.' :
      level ? 'Record the odometer for your history. A percentage alone gives no distance estimate.' :
        'Add the odometer to keep this report with its mileage.';
  };
  if (reports.length) report.onchange();
  return current;
}

function options(metrics, job, unit, directDEF) {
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
  type.onchange = () => {
    const metric = definition();
    show('#measure-def', metric?.def_report);
    show('#measure-numeric', !metric?.def_report && metric?.result_kind === 'numeric');
    show('#measure-boolean', !metric?.def_report && metric?.result_kind === 'boolean');
  };
  kind.onchange = () => {
    const metric = definition();
    show('#new-metric', kind.value === 'new');
    $('#new-metric-hint').hidden = !metric || Boolean(metric.id);
    show('#measure-odometer', !metric);
    show('#measure-results', Boolean(metric));
    $('#measurement-answer').value = '';
    numericFields(metric);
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
      if (current.version !== job.version) throw new Notice('This job changed. Reload and review it before saving.');
      try {
        await request(path, {method: 'PUT', version: original.version, value});
      } catch (error) {
        if (error instanceof Notice || pageSignal.aborted) throw error;
        // A lost response must not cause a second correction.
      }
      checkOnly = true;
    }
    const current = await read(path);
    if (Object.keys(value).some(key => current.data[key] !== value[key])) {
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
  $('#meter-label').textContent = target ? 'Odometer ' + target : 'Odometer';
  const input = $('#measurement-meter');
  const unit = $('#measurement-distance');
  const origin = $('#measurement-origin');
  while (origin.options.length > 2) origin.remove(2);
  const day = $('#measurement-day');
  day.disabled = Boolean(original?.observed_at);
  const guidance = $('#measurement-guidance');
  guidance.textContent = [
    closing && 'Record the outgoing reading before completing this job.',
    original && 'A correction changes this reading everywhere it is linked.',
    day.disabled && 'Use the API to change the date of a timed reading.'
  ].filter(Boolean).join(' ');
  guidance.hidden = !guidance.textContent;
  if (original) {
    input.value = original.reading;
    unit.value = original.unit;
    day.value = original.observed_on;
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

function defContext(base) {
  const input = $('#def-odometer').value.trim();
  if (input) base.odometer = odometer(input, $('#def-odometer-unit').value);
  const clock = $('#def-time').value;
  if (clock) {
    base.time_zone = $('#def-offset').value;
    base.observed_at = base.observed_on + 'T' + clock.slice(0, 5) + ':00' + base.time_zone;
  }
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
function submission(vehicle, work, choices, selectedPhoto) {
  const metric = choices.selection();
  const base = {vehicle_id: vehicle.id, observed_on: $('#measurement-day').value};
  if (!metric) {
    const reading = odometer($('#measurement-meter').value, $('#measurement-distance').value);
    const checkpoint = work && $('#measurement-checkpoint').value;
    const origin = $('#measurement-origin').value || undefined;
    const changes = {...base, ...reading, origin};
    const original = work?.readings[checkpoint];
    if (original) return correction(work, checkpoint, original, changes);
    const value = {...changes, checkpoint};
    const create = creator(work ? 'work-records/' + work.id + '/odometer-readings' : 'odometer-readings', work?.record.version);
    return async () => ({reading: value, id: await create(value), message: 'Odometer saved. ' + meter(value)});
  }
  const items = readings(metric);
  const def = Boolean(metric.def_report);
  if (def) defContext(base);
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

export function measurementEditor(vehicle, {view, work, saved, choose}) {
  const button = $('#add-measurement');
  const dialog = $('#measurement-editor');
  const form = dialog.querySelector('form');
  const fields = form.querySelector('fieldset');
  const status = $('#measurement-status');
  const selectedPhoto = dashboardPhoto(form, status);
  const submit = $('#save-measurement');
  const discard = $('#discard-measurement');
  let choices, pending, closing, saveLabel;
  const load = sectionLoader($('#measurement-loading'), 'measurement choices', async target => {
    const [catalog, current] = await Promise.all([target && target !== 'def' ? null : read('metrics'),
      view || read('vehicles/' + vehicle.id + '/overview').then(r => r.data)]);
    return {metrics: catalog?.data.metrics || [], current};
  }, ({metrics, current}, target) => {
    form.reset();
    const unit = current.unit || vehicle.odometer_unit || '';
    const directDEF = target === 'def';
    choices = options(metrics, work?.record.data, unit, directDEF);
    $('#measurement-day').max = $('#measurement-day').value = current.as_of;
    $('#measurement-distance').value = unit;
    saveLabel = odometerFields(work, directDEF ? null : target, closing);
    submit.textContent = saveLabel;
    fields.hidden = submit.disabled = false;
    const first = directDEF ? $('#def-report') : target ? $('#measurement-meter') : $('#measurement-kind');
    if (document.activeElement === $('#measurement-title') && matchMedia('(pointer: fine)').matches) first.focus();
    return first;
  });
  function retry(attempt) {
    pending = attempt;
    fields.disabled = Boolean(pending);
    discard.hidden = !pending;
    submit.textContent = pending ? 'Retry measurement' : saveLabel;
    work?.lock(button, Boolean(pending));
  }
  button.hidden = false;
  button.onclick = () => {
    if (!choose || pending) return open();
    choose(selected => {
      vehicle = selected;
      open();
    });
  };
  function open(target, completing = false) {
    if (!pending) {
      closing = completing;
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
    const attempt = pending || submission(vehicle, work, choices, selectedPhoto);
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
  return open;
}
