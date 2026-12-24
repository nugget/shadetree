import {calendar, count as formatCount, quantity, sourceInstant} from './format.js';
import {$, element, Notice, pageSignal, report} from './shell.js';
import {photoData} from './photo-data.js';

// A receipt might be photographed days later. Choosing one piece of
// evidence never selects other metadata, even from the same photo.
export function observations(draft) {
  const selected = name => draft.photos.find(p => p.selected.includes(name))?.data[name];
  return {
    ...(selected('date') || draft.when),
    ...(selected('location') || draft.location),
    ...selected('temperature')
  };
}

export function deselect(draft, name) {
  for (const photo of draft.photos) photo.selected = photo.selected.filter(other => other !== name);
}

function suggestion(name, value) {
  if (name === 'date') {
    if (!value.filled_at) return 'Use date only · ' + calendar(value.filled_on);
    return 'Use ' + sourceInstant(value.filled_at, value.time_zone);
  }
  if (name === 'temperature') return 'Use ' + quantity(value.temperature_c, '°C');
  let label = 'Use GPS · ' + value.latitude + ', ' + value.longitude;
  if (value.location_accuracy_m != null) label += ' ±' + quantity(value.location_accuracy_m, 'm');
  if (value.elevation_m != null) label += ' · elevation ' + quantity(value.elevation_m, 'm');
  return label;
}

export function setupPhotos(draft, changed) {
  const list = $('#photos');
  const dialog = $('#photo-preview');
  const urls = new Map();
  const preview = dialog.querySelector('img');
  const latest = $('#latest-photo img');
  latest.onerror = () => { latest.hidden = true; };
  $('#latest-photo').onclick = () => list.children[draft.photos.length - 1].click();
  $('#more-photos').onclick = () => $('#library').click();
  $('#enter-totals').onclick = () => {
    const volume = $('#volume');
    volume.focus({preventScroll: true});
    volume.closest('.panel').scrollIntoView({block: 'start'});
  };
  let current;
  function clear() {
    for (const url of urls.values()) URL.revokeObjectURL(url);
    urls.clear();
    dialog.close();
    preview.removeAttribute('src');
    latest.removeAttribute('src');
    list.replaceChildren();
  }
  pageSignal.addEventListener('abort', clear, {once: true});
  $('#close-photo').onclick = () => dialog.close();

  function choice(photo, name, value) {
    const label = element('label', null, 'choice');
    const input = element('input');
    input.type = 'checkbox';
    input.checked = photo.selected.includes(name);
    input.onchange = () => {
      deselect(draft, name);
      if (input.checked) photo.selected.push(name);
      if (name === 'temperature') {
        const fields = $('#fillup').elements;
        fields.temperature.value = input.checked ? value.temperature_c : '';
        fields.temp_unit.value = 'C';
      }
      changed();
    };
    label.append(input, suggestion(name, value));
    return label;
  }

  function metadata() {
    const box = $('#metadata');
    const fields = Object.entries(current.data || {}).filter(([, value]) => value);
    box.replaceChildren(...fields.map(([name, value]) => choice(current, name, value)));
    if (!fields.length) box.append(element('small', current.data ? 'No usable photo data.' : 'Reading photo…'));
  }

  function thumbnail(photo, index) {
    const button = element('button');
    button.type = 'button';
    button.setAttribute('aria-label', 'View photo ' + (index + 1));
    const image = new Image();
    image.alt = '';
    image.onerror = () => { button.textContent = 'Photo ' + (index + 1); };
    const url = URL.createObjectURL(photo.file);
    urls.set(photo.key, url);
    image.src = url;
    button.append(image);
    button.onclick = () => {
      current = photo;
      preview.hidden = false;
      preview.onerror = () => { preview.hidden = true; };
      preview.src = url;
      $('#photo-title').textContent = 'Photo ' + (draft.photos.indexOf(photo) + 1) + ' of ' + draft.photos.length;
      metadata();
      dialog.showModal();
    };
    return button;
  }

  // Keep the original file independent of decoding and selection. A
  // browser that cannot display HEIC can still save the original.
  function render() {
    $('#photo-count').textContent = draft.photos.length || '';
    $('#photo-tip').textContent = draft.photos.length ?
      'Tap a photo to review time, GPS and temperature.' : 'Pump, receipt, or the car at this stop.';
    list.querySelectorAll('label').forEach(slot => slot.remove());
    for (const [index, photo] of draft.photos.entries()) {
      if (!urls.has(photo.key)) list.append(thumbnail(photo, index));
    }
    const count = draft.photos.length;
    $('#quick-review').hidden = !count;
    if (count) {
      latest.hidden = false;
      latest.src = urls.get(draft.photos[count - 1].key);
      const label = formatCount(count, 'photo');
      $('#latest-photo span').textContent = label;
      $('#latest-photo').setAttribute('aria-label', label + ', review latest photo');
    } else latest.removeAttribute('src');
    for (let i = count; i < 4; i++) {
      const slot = element('label', '+', 'empty-shot');
      slot.htmlFor = 'library';
      slot.setAttribute('aria-hidden', 'true');
      list.append(slot);
    }
  }
  $('#remove-photo').onclick = () => {
    const index = draft.photos.indexOf(current);
    dialog.close();
    if (current.selected.includes('temperature')) $('#fillup').elements.temperature.value = '';
    draft.photos.splice(index, 1);
    URL.revokeObjectURL(urls.get(current.key));
    urls.delete(current.key);
    list.children[index].remove();
    list.querySelectorAll('button').forEach((button, i) => {
      button.setAttribute('aria-label', 'View photo ' + (i + 1));
      if (!button.firstElementChild) button.textContent = 'Photo ' + (i + 1);
    });
    render();
    changed();
    (list.querySelector('button') || $('#library')).focus();
  };
  async function inspect(photo) {
    try {
      photo.data = await photoData(photo.file);
    } catch {
      photo.data = {};
    }
    if (!list.isConnected || !draft.photos.includes(photo)) return;
    if (dialog.open && current === photo) metadata();
    changed();
  }

  for (const picker of [$('#camera'), $('#library')]) {
    picker.onchange = () => {
      const files = [...picker.files];
      picker.value = '';
      if (!files.length) return;
      if (files.some(file => file.size === 0 || file.size > 128 * 1024 * 1024)) {
        return report(new Notice('Choose nonempty photos up to 128 MiB each.'), $('#fill-status'));
      }
      $('#fill-status').textContent = '';
      for (const file of files) {
        const photo = {file, key: crypto.randomUUID(), linkKey: crypto.randomUUID(), selected: []};
        draft.photos.push(photo);
        inspect(photo);
      }
      render();
      changed();
    };
  }
  render();
  for (const photo of draft.photos) {
    if (!photo.data) inspect(photo);
  }
  return clear;
}
