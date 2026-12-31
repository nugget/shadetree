import {refreshMetricNames} from './activity.js';
import {onSave} from './forms.js';
import {meter} from './format.js';
import {decimalToken, odometerValue} from './measurement-values.js';
import {$, creator, Notice, pageSignal, read, sectionLoader, setStatus} from './shell.js';

const pads = 'Brake pad depth';
const normalize = name => name.trim().toLowerCase();

function show(selector, visible) {
  const block = $(selector);
  block.hidden = !visible;
  const control = block.matches('fieldset') ? block : block.querySelector('input, select');
  control.disabled = !visible;
}

function number(input) {
  const token = decimalToken(input.value);
  if (token == null) throw new Notice('Enter a number using a decimal point, without the unit.');
  // Reading values have arbitrary precision. Never round through Number.
  if (!JSON.rawJSON) throw new Notice('Use a newer browser to save exact measurements.');
  return JSON.rawJSON(token);
}

function readings(boolean) {
  if (boolean) return [{boolean_value: $('#measurement-answer').value === 'yes'}];
  const unit = $('#measurement-unit').value.trim();
  if (!unit) throw new Notice('Enter the unit shown on your measuring tool.');
  if ($('#measurement-layout').value === 'single') return [{value: number($('#measurement-value')), unit}];
  const point = $('#measurement-point').value.trim() || undefined;
  const results = [];
  for (const input of document.querySelectorAll('#corner-readings input[name]')) {
    if (input.value.trim()) results.push({position: input.name, point, value: number(input), unit});
  }
  if (!results.length) throw new Notice('Enter at least one reading.');
  return results;
}

function options(metrics, job) {
  const kind = $('#measurement-kind');
  const checkpoint = $('#measurement-checkpoint');
  show('#checkpoint-label', Boolean(job));
  for (const opt of checkpoint.options) opt.disabled = Boolean(job?.['odometer_' + opt.value + '_id']);
  checkpoint.value = job?.odometer_in_id ? 'out' : 'in';
  const full = job?.odometer_in_id && job.odometer_out_id;
  const odo = new Option(full ? 'Odometer (both checkpoints recorded)' : 'Odometer', 'meter');
  odo.disabled = Boolean(full);
  kind.replaceChildren(odo);
  if (!metrics.some(item => normalize(item.name) === normalize(pads))) kind.append(new Option(pads, 'pads'));
  for (const metric of metrics) {
    if (!metric.inactive) kind.append(new Option(metric.name, metric.id));
  }
  kind.append(new Option('New measurement type…', 'new'));
  kind.selectedIndex = full ? 1 : 0;

  const layout = $('#measurement-layout');
  const type = $('#metric-kind');
  function definition() {
    if (kind.value === 'new') return {name: $('#metric-name').value.trim(), result_kind: type.value};
    if (kind.value === 'pads') return {name: pads, result_kind: 'numeric'};
    return metrics.find(item => item.id === kind.value);
  }
  layout.onchange = () => {
    show('#one-reading', layout.value === 'single');
    show('#corner-readings', layout.value === 'corners');
  };
  type.onchange = () => {
    const numeric = definition()?.result_kind === 'numeric';
    show('#measure-numeric', numeric);
    show('#measure-boolean', !numeric);
  };
  kind.onchange = () => {
    const metric = definition();
    show('#new-metric', kind.value === 'new');
    $('#new-metric-hint').hidden = !metric || Boolean(metric.id);
    show('#measure-odometer', !metric);
    show('#measure-results', Boolean(metric));
    const byWheel = metric && normalize(metric.name) === normalize(pads);
    layout.value = byWheel ? 'corners' : 'single';
    $('#measurement-unit').value = byWheel ? 'mm' : '';
    type.onchange();
    layout.onchange();
  };
  kind.onchange();
  function selection() {
    const metric = definition();
    if (metric && !metric.id) {
      if (!metric.name) throw new Notice('Name the new measurement type.');
      if (normalize(metric.name) === 'odometer') throw new Notice('Choose Odometer to record mileage.');
      if (metrics.some(item => normalize(item.name) === normalize(metric.name))) {
        throw new Notice('This name is already in the workshop catalog. Choose an existing type or use a different name.');
      }
    }
    return metric;
  }
  // If the observation is rejected, corrections must reuse the new type.
  function added(metric) {
    metrics.push(metric);
    if (kind.value === 'pads') kind.selectedOptions[0].value = metric.id;
    else kind.add(new Option(metric.name, metric.id), kind.selectedIndex);
    kind.value = metric.id;
    show('#new-metric', false);
    $('#new-metric-hint').hidden = true;
  }
  return {selection, added};
}

// A new workshop definition and its first observation have separate
// receipts. Keep both with the submitted values until the save is confirmed.
function submission(vehicle, work, choices) {
  const metric = choices.selection();
  const base = {vehicle_id: vehicle.id, observed_on: $('#measurement-day').value};
  if (!metric) {
    const reading = odometerValue($('#measurement-meter').value);
    if (reading == null) throw new Notice('Enter a nonnegative odometer reading with up to ten whole and four decimal places.');
    const checkpoint = work && $('#measurement-checkpoint').value;
    const value = {...base, reading, unit: $('#measurement-distance').value, origin: $('#measurement-origin').value, checkpoint};
    const create = creator(work ? 'work-records/' + work.id + '/odometer-readings' : 'odometer-readings', work?.record.version);
    return async () => ({reading: value, id: await create(value), message: 'Odometer saved. ' + meter(value)});
  }
  const items = readings(metric.result_kind === 'boolean');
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
    const id = await create({...base, work_record_id: work?.id, notes,
      readings: items.map(item => ({metric_id: metric.id, ...item}))});
    return {id, message: metric.name + ' saved.'};
  };
}

export function measurementEditor(vehicle, {view, work, saved}) {
  const button = $('#add-measurement');
  const dialog = $('#measurement-editor');
  const form = dialog.querySelector('form');
  const fields = form.querySelector('fieldset');
  const status = $('#measurement-status');
  const submit = $('#save-measurement');
  const discard = $('#discard-measurement');
  let choices, pending;
  const load = sectionLoader($('#measurement-loading'), 'measurement choices', async () => {
    const [catalog, current] = await Promise.all([read('metrics'), view || read('vehicles/' + vehicle.id + '/overview').then(r => r.data)]);
    return {metrics: catalog.data.metrics, current};
  }, ({metrics, current}) => {
    form.reset();
    choices = options(metrics, work?.record.data);
    $('#measurement-day').max = $('#measurement-day').value = current.as_of;
    $('#measurement-distance').value = current.unit || vehicle.odometer_unit || '';
    fields.hidden = submit.disabled = false;
    const kind = $('#measurement-kind');
    if (document.activeElement === $('#measurement-title') && matchMedia('(pointer: fine)').matches) kind.focus();
    return kind;
  });
  function retry(attempt) {
    pending = attempt;
    fields.disabled = Boolean(pending);
    discard.hidden = !pending;
    submit.textContent = pending ? 'Retry measurement' : 'Save measurement';
  }
  button.hidden = false;
  button.onclick = () => {
    if (!pending) {
      setStatus($('#measurement-saved'));
      setStatus(status);
      fields.hidden = submit.disabled = true;
      load();
    }
    dialog.showModal();
  };
  $('#cancel-measurement').onclick = () => dialog.close();
  discard.onclick = () => {
    if (!confirm('Discard this retry? Any measurement or type already saved will stay in the archive.')) return;
    retry(null);
    dialog.close();
  };
  onSave(form, status, async () => {
    if (submit.disabled) return;
    const attempt = pending || submission(vehicle, work, choices);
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
    saved(result);
  });
}
