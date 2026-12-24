import {$, element, Notice, pageSignal, report} from './shell.js';
import {captureStop, nearby} from './fill-stop.js';
import {photoData} from './photo-data.js';

// Only explicit choices enter the purchase. One receipt may be photographed
// days later, or the user may choose the odometer photo for the location.
export function observations(draft) {
  const result = {};
  for (const photo of sources(draft)) {
    for (const name of photo.selected) Object.assign(result, photo.data[name]);
  }
  return result;
}

function sources(draft) {
  return draft.device ? [draft.device, ...draft.photos] : draft.photos;
}

function suggestion(name, value) {
  if (name === 'date') {
    if (!value.filled_at) return 'Use date only · ' + value.filled_on;
    return 'Use ' + value.filled_on + ' at ' + value.filled_at.slice(11, 19) + ' UTC' + value.time_zone;
  }
  if (name === 'temperature') return 'Use ' + value.temperature_c + ' °C';
  let label = 'Use GPS · ' + value.latitude + ', ' + value.longitude;
  if (value.location_accuracy_m != null) label += ' ±' + value.location_accuracy_m + ' m';
  if (value.elevation_m != null) label += ' · elevation ' + value.elevation_m + ' m';
  return label;
}

export function setupPhotos(draft, changed, recent) {
  const list = $('#photos');
  const date = $('[name=filled_on]');
  const submit = $('#fillup [type=submit]');
  const status = $('#fillup [role=status]');
  const dialog = $('#photo-preview');
  const urls = new Map();
  function clear() {
    for (const url of urls.values()) URL.revokeObjectURL(url);
    urls.clear();
    dialog.close();
    dialog.querySelector('img').removeAttribute('src');
    list.replaceChildren();
  }
  pageSignal.addEventListener('abort', clear, {once: true});
  dialog.querySelector('button').onclick = () => dialog.close();

  function deselect(name) {
    for (const photo of sources(draft)) photo.selected = photo.selected.filter(other => other !== name);
    if (name === 'date' && draft.previousDate != null) {
      date.value = draft.previousDate;
      delete draft.previousDate;
    }
  }
  date.addEventListener('input', () => {
    if (!sources(draft).some(p => p.selected.includes('date'))) return;
    delete draft.previousDate;
    deselect('date');
    render();
  });

  function choice(photo, name, value) {
    const label = element('label', null, 'choice');
    const input = element('input');
    input.type = 'checkbox';
    input.checked = photo.selected.includes(name);
    input.onchange = () => {
      deselect(name);
      if (input.checked) {
        if (name === 'date') {
          draft.previousDate = date.value;
          date.value = value.filled_on;
        }
        photo.selected.push(name);
      }
      render();
      changed();
    };
    label.append(input, suggestion(name, value));
    return label;
  }

  function row(photo, index) {
    const box = element('div', null, 'fill-photo');
    const preview = element('button');
    preview.type = 'button';
    preview.setAttribute('aria-label', 'View photo ' + (index + 1));
    const image = new Image();
    image.alt = '';
    image.onerror = () => {
      preview.disabled = true;
      preview.textContent = 'Photo ' + (index + 1);
    };
    if (!urls.has(photo.key)) urls.set(photo.key, URL.createObjectURL(photo.file));
    image.src = urls.get(photo.key);
    preview.append(image);
    preview.onclick = () => {
      dialog.querySelector('img').src = image.src;
      dialog.showModal();
    };
    const info = element('div');
    const remove = element('button', 'Remove');
    remove.type = 'button';
    remove.onclick = () => {
      for (const name of photo.selected) deselect(name);
      draft.photos.splice(index, 1);
      URL.revokeObjectURL(urls.get(photo.key));
      urls.delete(photo.key);
      render();
      changed();
    };
    const header = element('div', null, 'row');
    header.append(element('strong', 'Photo ' + (index + 1)), remove);
    info.append(header);
    const fields = Object.entries(photo.data || {}).filter(([, value]) => value);
    for (const [name, value] of fields) info.append(choice(photo, name, value));
    if (!fields.length) info.append(element('small', photo.data ? 'No usable photo data.' : 'Reading photo…'));
    box.append(preview, info);
    return box;
  }

  const locate = $('#here');
  locate.onclick = () => captureStop(draft, () => {
    render();
    changed();
  });
  function render() {
    const device = $('#device');
    device.hidden = !draft.device;
    device.replaceChildren();
    if (draft.device) {
      for (const [name, value] of Object.entries(draft.device.data)) device.append(choice(draft.device, name, value));
      if (!draft.device.data.location) device.append(element('small', locate.disabled ?
        'Finding your location…' : 'No location available. Tap Here & now to try again.'));
    }
    nearby(recent, observations(draft), changed);
    list.hidden = !draft.photos.length;
    list.replaceChildren(...draft.photos.map(row));
    submit.disabled = locate.disabled || draft.photos.some(photo => !photo.data);
  }
  async function inspect(photo) {
    try {
      photo.data = await photoData(photo.file);
    } catch {
      // Keep the original even if the browser cannot read its metadata.
      photo.data = {};
    }
    if (!list.isConnected || !draft.photos.includes(photo)) return;
    render();
    changed();
  }

  for (const picker of [$('#camera'), $('#library')]) {
    picker.onchange = () => {
      const files = [...picker.files];
      picker.value = '';
      if (files.some(file => file.size === 0 || file.size > 128 * 1024 * 1024)) {
        return report(new Notice('Choose nonempty photos up to 128 MiB each.'), status);
      }
      status.textContent = '';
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
