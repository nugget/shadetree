import {imagePicker} from './image.js';
import {labels} from './indicators.js';
import {symbol} from './lamp-panel.js';
import {$, creator, element, Notice, pageSignal, read, request} from './shell.js';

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
export async function saveEdit(path, record, value) {
  if (record.attempted) {
    const current = await read(path);
    if (current.version !== record.version && !await matchesUpdate(current.data, record.attempted)) {
      delete record.attempted;
      throw new Notice('This item changed. Reopen the editor to review the latest version before saving.');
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

export async function vehicleSchedules(vehicle) {
  const rules = [];
  let offset = 0;
  do {
    const {data} = await read('vehicles/' + vehicle + '/service-schedules?offset=' + offset);
    rules.push(...data.schedules);
    offset = data.next_offset;
  } while (offset != null);
  return rules;
}

export function symbolInput(status, change) {
  const picker = $('#service-symbol');
  const preview = $('#symbol-preview');
  let png;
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
    change?.(value());
  };
  function value() {
    if (picker.value === 'custom') return {indicator_png: png};
    return picker.value === 'service' ? {} : {indicator: picker.value};
  }
  imagePicker($('#symbol-file'), {
    title: 'Custom indicator', action: 'Use crop', limit: 64, prepare: prepareSymbol, status,
    description: 'Crop to the symbol. The workshop will keep only its silhouette.',
    async save(blob) {
      const bytes = new Uint8Array(await blob.arrayBuffer());
      if (pageSignal.aborted) return;
      showSymbol(null, btoa(String.fromCharCode(...bytes)));
    }
  });

  return {show: showSymbol, value};
}

export function serviceBadge(service) {
  const badge = element('span', null, 'symbol-preview');
  badge.setAttribute('aria-hidden', 'true');
  if (!service.inactive) badge.append(symbol(service.indicator || 'service', service.indicator_png));
  else badge.textContent = '–';
  return badge;
}

// A lost response may follow a committed save. Creates must replay the
// original request and key. Edits can reconcile against the saved record.
export function serviceDraft(dialog, discard) {
  const reset = dialog.querySelector('#discard-draft');
  let retry, locked;
  function clear() {
    for (const field of locked || []) field.disabled = false;
    locked = retry = undefined;
    reset.hidden = true;
  }
  reset.onclick = () => {
    if (!confirm('Discard this draft? The server may already have saved it. Check the records before trying again.')) return;
    clear();
    discard();
  };
  async function create(path, value) {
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
  async function edit(path, record, value) {
    try {
      await saveEdit(path, record, value);
    } finally {
      reset.hidden = !record.attempted;
    }
  }
  return {create, edit, pending: record => !!(retry || record?.attempted)};
}
