import {distanceUnit, setDistanceUnit} from './distance.js';
import {onSave} from './forms.js';
import {labels} from './indicators.js';
import {saveEdit, serviceDraft, symbolInput, vehicleSchedules} from './service-editor.js';
import {$, Notice, pageSignal, read, sectionLoader, setStatus} from './shell.js';

export function serviceSetup(vehicle, view, preferences, selection, refresh) {
  const dialog = $('#service-setup');
  $('#setup-schedule').href = '/app/vehicle/' + vehicle.id + '/schedule';
  const choice = $('#service-choice');
  const form = $('#symbol-form');
  const name = form.elements.namedItem('name');
  const schedule = $('#interval-form');
  const fields = schedule.elements;
  const message = $('#setup-message');
  const status = form.querySelector('[role=status]');
  const intervalStatus = schedule.querySelector('[role=status]');
  let service, interval;
  const draft = serviceDraft(dialog, () => choose(choice.value, {reload: true}));

  const artwork = symbolInput(status, value => {
    const original = service?.data;
    const changed = !original || !!service.attempted ||
      value.indicator !== original.indicator || value.indicator_png !== original.indicator_png;
    schedule.hidden = changed || interval === null;
    $('#save-symbol').disabled = !changed;
  });

  const load = sectionLoader($('#setup-loading'), 'service setup', async (id, {reload, symbolOnly}) => {
    if (symbolOnly) return {record: await read('services/' + id)};
    const catalog = reload ? (await read('services')).data.entries.filter(s => !s.inactive) : null;
    if (!id) return {catalog};
    const [record, rules] = await Promise.all([read('services/' + id), vehicleSchedules(vehicle.id)]);
    const matches = rules.filter(s => s.service_id === id && s.source === 'owner' && s.schedule_kind === 'rolling');
    const rule = matches[0];
    let existing;
    if (matches.length > 1 || rule?.anchor_on || rule?.first_distance || rule?.first_months) existing = null;
    else if (rule) {
      const path = 'service-schedules/' + rule.id;
      const {data, version} = await read(path);
      if (data.source !== 'owner' || data.schedule_kind !== 'rolling' || data.anchor_on || data.first_months || data.first_distance) existing = null;
      else existing = {path, data, version};
    }
    return {catalog, record, existing};
  }, ({catalog, record, existing}, id, {symbolOnly}) => {
    if (catalog) choice.replaceChildren(new Option('New service…', ''), ...catalog.map(s => new Option(s.name, s.id)));
    choice.value = id;
    choice.disabled = false;
    if (!dialog.open) return choice;
    if (choice.value !== id) throw new Notice('This service changed. Reopen setup to try again.');
    service = record;
    form.hidden = false;
    if (symbolOnly) {
      // Saving a shared symbol must preserve the car's draft and its ETag.
      artwork.show(record.data.indicator, record.data.indicator_png);
      return choice;
    }
    interval = existing;
    name.disabled = $('#new-service').hidden = !!id;
    name.value = '';
    $('#save-symbol').textContent = id ? 'Save workshop symbol' : 'Create service';
    $('#interval-heading').textContent = 'Owner interval · ' + vehicle.display_name;
    fields.months.value = interval?.data.interval_months ?? '';
    fields.distance.value = interval?.data.interval_distance ?? '';
    setDistanceUnit(fields.unit, interval?.data.distance_unit || distanceUnit(vehicle, preferences, view));
    fields.enabled.checked = interval?.data.enabled ?? true;
    schedule.querySelector('button').textContent = interval ? 'Save interval' : 'Add owner interval';
    if (interval === null) setStatus(message, 'This service has multiple or special owner intervals. Edit them on the service schedule.');
    const key = selection()?.key;
    const suggested = !id && Object.hasOwn(labels, key) ? key : null;
    artwork.show(record?.data.indicator || suggested, record?.data.indicator_png);
    return choice;
  });

  function choose(id, options = {}) {
    form.hidden = schedule.hidden = true;
    choice.disabled = !!options.reload;
    setStatus(status);
    setStatus(intervalStatus);
    setStatus(message, options.feedback);
    return load(id, options);
  }
  choice.onchange = () => choose(choice.value);
  $('#manage-services').onclick = () => {
    const ids = new Set(selection()?.rules?.map(rule => rule.service_id));
    dialog.showModal();
    if (!form.hidden && (draft.pending(service) || interval?.attempted)) return;
    choose(ids.size === 1 ? [...ids][0] : '', {reload: true});
  };
  $('#close-setup').onclick = () => dialog.close();
  onSave(form, status, async () => {
    const value = service ? {...service.data} : {name: name.value.trim()};
    if (!value.name) throw new Notice('Enter a service name.');
    delete value.indicator;
    delete value.indicator_png;
    Object.assign(value, artwork.value());
    let id = choice.value;
    if (id) {
      await saveEdit('services/' + id, service, value);
    } else {
      id = await draft.create('services', value);
    }
    if (pageSignal.aborted) return;
    if (service) {
      refresh();
      await choose(id, {symbolOnly: true, feedback: 'Workshop symbol saved.'});
    } else {
      await choose(id, {reload: true, feedback: 'Service created. Set the interval for this vehicle.'});
    }
  }, dialog);

  onSave(schedule, intervalStatus, async () => {
    const value = interval ? {...interval.data} : {
      service_id: choice.value, vehicle_id: vehicle.id, source: 'owner', schedule_kind: 'rolling'
    };
    if (!fields.months.value && !fields.distance.value) throw new Notice('Enter at least one limit.');
    if (fields.distance.value && !fields.unit.value) throw new Notice('Choose mi or km for the distance.');
    value.interval_months = fields.months.value ? fields.months.valueAsNumber : undefined;
    value.interval_distance = fields.distance.value ? fields.distance.valueAsNumber : undefined;
    value.distance_unit = fields.distance.value ? fields.unit.value : undefined;
    value.enabled = fields.enabled.checked;
    if (interval) await saveEdit(interval.path, interval, value);
    else await draft.create('service-schedules', value);
    if (pageSignal.aborted) return;
    refresh();
    dialog.close();
    $('#manage-services').focus({preventScroll: true});
  }, dialog);
}
