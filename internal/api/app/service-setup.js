import {onSave} from './forms.js';
import {imagePicker} from './image.js';
import {labels, symbol} from './indicators.js';
import {$, creator, Notice, pageSignal, read, request, sectionLoader, setStatus} from './shell.js';

// The preview and the upload share one crop. For opaque artwork, match
// site.PrepareIndicator's inverse GrayModel luminance. A transparent PNG
// already has its own mask, regardless of the color of the ink.
function prepareSymbol(canvas) {
  const context = canvas.getContext('2d');
  const pixels = context.getImageData(0, 0, canvas.width, canvas.height);
  const rgba = pixels.data;
  for (let i = 3; i < rgba.length; i += 4) {
    if (rgba[i] !== 255) return;
  }
  for (let i = 0; i < rgba.length; i += 4) {
    const gray = 19595 * rgba[i] + 38470 * rgba[i + 1] + 7471 * rgba[i + 2];
    // GrayModel expands each channel to 16 bits before rounding.
    rgba[i + 3] = 255 - ((gray * 257 + 32768) >>> 24);
  }
  context.putImageData(pixels, 0, 0);
}

// PrepareIndicator rewrites the PNG as a white silhouette. The square
// crop already carries the intended opacity in each pixel's alpha byte.
async function maskAlpha(png) {
  const image = new Image();
  image.src = 'data:image/png;base64,' + png;
  await image.decode();
  const canvas = document.createElement('canvas');
  canvas.width = image.naturalWidth;
  canvas.height = image.naturalHeight;
  const context = canvas.getContext('2d');
  context.drawImage(image, 0, 0);
  return context.getImageData(0, 0, canvas.width, canvas.height).data.filter((_, i) => i % 4 === 3);
}

async function matchesUpdate(data, value) {
  // Clearing an optional limit leaves it undefined, which JSON omits.
  for (const key of Object.keys({...data, ...value})) {
    if (key !== 'indicator_png' && data[key] !== value[key]) return false;
  }
  if (data.indicator_png === value.indicator_png) return true;
  if (!data.indicator_png || !value.indicator_png) return false;
  const [saved, wanted] = await Promise.all([maskAlpha(data.indicator_png), maskAlpha(value.indicator_png)]);
  return saved.length === wanted.length && saved.every((alpha, i) => alpha === wanted[i]);
}

// Keep an uncertain PUT with its own record. An intervening edit must
// match the entire previous attempt before we can use the new ETag.
async function saveEdit(path, record, value) {
  if (record.attempted) {
    const current = await read(path);
    if (current.version !== record.version && !await matchesUpdate(current.data, record.attempted)) {
      delete record.attempted;
      throw new Notice('This item changed. Reopen setup to review the latest version before saving.');
    }
    const saved = await matchesUpdate(current.data, value);
    Object.assign(record, current);
    delete record.attempted;
    if (saved) return;
  }
  try {
    await request(path, {method: 'PUT', version: record.version, value});
  } catch (error) {
    if (error instanceof Notice || pageSignal.aborted) throw error;
    record.attempted = value;
    throw new Notice('Could not confirm the save. Save again to check the latest record.');
  }
}

// A vehicle can have multiple alternatives. The small editor only changes
// a single owner interval with no separate first cycle or calendar anchor.
async function ownerIntervals(vehicle) {
  const rules = [];
  let offset = 0;
  do {
    const {data} = await read('vehicles/' + vehicle + '/service-schedules?offset=' + offset);
    rules.push(...data.schedules.filter(s => s.source === 'owner' && s.schedule_kind === 'rolling'));
    offset = data.next_offset;
  } while (offset != null);
  return rules;
}

export function serviceSetup(vehicle, view, selection, refresh) {
  const dialog = $('#service-setup');
  const choice = $('#service-choice');
  const form = $('#symbol-form');
  const name = form.elements.namedItem('name');
  const picker = $('#service-symbol');
  const preview = $('#symbol-preview');
  const schedule = $('#interval-form');
  const fields = schedule.elements;
  const message = $('#setup-message');
  const status = form.querySelector('[role=status]');
  const intervalStatus = schedule.querySelector('[role=status]');
  let service, interval, png;
  const creation = serviceCreation(dialog, () => choose(choice.value, {reload: true}));

  picker.add(new Option('Service wrench', 'service'));
  for (const [key, label] of Object.entries(labels)) picker.add(new Option(label, key));
  function showSymbol(value, image) {
    png = image;
    if (picker.lastElementChild.value === 'custom') picker.lastElementChild.remove();
    if (png) picker.add(new Option('Custom image', 'custom'));
    picker.value = png ? 'custom' : value || 'service';
    picker.onchange();
  }
  picker.onchange = () => {
    const custom = picker.value === 'custom';
    preview.replaceChildren(symbol(picker.value, custom ? png : null));
    const original = service?.data;
    const changed = !original || !!service.attempted ||
      picker.value !== (original.indicator_png ? 'custom' : original.indicator || 'service') ||
      (custom && png !== original.indicator_png);
    schedule.hidden = changed || interval === null;
    $('#save-symbol').disabled = !changed;
  };

  const load = sectionLoader($('#setup-loading'), 'service setup', async (id, {reload, symbolOnly}) => {
    if (symbolOnly) return {record: await read('services/' + id)};
    const catalog = reload ? (await read('services')).data.entries.filter(s => !s.inactive) : null;
    if (!id) return {catalog};
    const [record, rules] = await Promise.all([read('services/' + id), ownerIntervals(vehicle.id)]);
    const matches = rules.filter(s => s.service_id === id);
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
      showSymbol(record.data.indicator, record.data.indicator_png);
      return choice;
    }
    interval = existing;
    name.disabled = $('#new-service').hidden = !!id;
    name.value = '';
    $('#save-symbol').textContent = id ? 'Save workshop symbol' : 'Create service';
    $('#interval-heading').textContent = 'Owner interval · ' + vehicle.display_name;
    fields.months.value = interval?.data.interval_months ?? '';
    fields.distance.value = interval?.data.interval_distance ?? '';
    fields.unit.value = interval?.data.distance_unit || view.unit || vehicle.odometer_unit || 'mi';
    fields.enabled.checked = interval?.data.enabled ?? true;
    schedule.querySelector('button').textContent = interval ? 'Save interval' : 'Add owner interval';
    if (interval === null) setStatus(message, 'This service has multiple or special owner intervals. Edit them in the API reference.');
    const key = selection()?.key;
    const suggested = !id && Object.hasOwn(labels, key) ? key : null;
    showSymbol(record?.data.indicator || suggested, record?.data.indicator_png);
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
    if (!form.hidden && (creation.pending() || service?.attempted || interval?.attempted)) return;
    choose(ids.size === 1 ? [...ids][0] : '', {reload: true});
  };
  $('#close-setup').onclick = () => dialog.close();
  imagePicker($('#symbol-file'), {
    title: 'Custom indicator', action: 'Use crop', limit: 64, prepare: prepareSymbol, status,
    description: 'Crop to the symbol. The workshop will keep only its silhouette.',
    async save(blob) {
      const bytes = new Uint8Array(await blob.arrayBuffer());
      if (pageSignal.aborted) return;
      showSymbol(null, btoa(String.fromCharCode(...bytes)));
    }
  });

  onSave(form, status, async () => {
    const value = service ? {...service.data} : {name: name.value.trim()};
    if (!value.name) throw new Notice('Enter a service name.');
    delete value.indicator;
    delete value.indicator_png;
    if (picker.value === 'custom') value.indicator_png = png;
    else if (picker.value !== 'service') value.indicator = picker.value;
    let id = choice.value;
    if (id) {
      await saveEdit('services/' + id, service, value);
    } else {
      id = await creation.save('services', value);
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
    value.interval_months = fields.months.value ? fields.months.valueAsNumber : undefined;
    value.interval_distance = fields.distance.value ? fields.distance.valueAsNumber : undefined;
    value.distance_unit = fields.distance.value ? fields.unit.value : undefined;
    value.enabled = fields.enabled.checked;
    if (interval) await saveEdit(interval.path, interval, value);
    else await creation.save('service-schedules', value);
    if (pageSignal.aborted) return;
    refresh();
    dialog.close();
    $('#manage-services').focus({preventScroll: true});
  }, dialog);
}

// A lost response may follow a committed create. Preserve the exact request
// and its receipt key across dialog closes until a retry or explicit discard.
function serviceCreation(dialog, discard) {
  const reset = dialog.querySelector('#discard-create');
  let retry, locked;
  function clear() {
    for (const field of locked || []) field.disabled = false;
    locked = retry = undefined;
    reset.hidden = true;
  }
  reset.onclick = () => {
    if (!confirm('Discard this draft? The server may already have saved it. Check the records before creating it again.')) return;
    clear();
    discard();
  };
  async function save(path, value) {
    if (!retry) {
      const post = creator(path);
      retry = () => post(value);
    }
    try {
      const id = await retry();
      clear();
      return id;
    } catch (error) {
      if (error instanceof Notice || pageSignal.aborted) {
        clear();
        throw error;
      }
      locked ??= dialog.querySelectorAll('input:enabled, select:enabled, textarea:enabled');
      for (const field of locked) field.disabled = true;
      reset.hidden = false;
      throw new Notice('Could not confirm the save. Save again to retry this entry.');
    }
  }
  return {save, pending: () => !!retry};
}
