import {canEdit, $, creator, displayImage, element, Notice, pageSignal, read, request, sectionLoader, setStatus} from './shell.js';
import {describeVehicle, startVehiclePage, vehicleModel} from './vehicles.js';
import {colorField} from './color.js';
import {imagePicker} from './image.js';
import {uploadOriginal} from './media.js';
import {onSave} from './forms.js';

const form = $('#vehicle-editor');
const status = $('#save-status');
const save = form.querySelector('.primary');
const preview = $('#preview');

function sections() {
  const select = $('#section');
  const groups = [...form.querySelectorAll('.sections a')].map(link => {
    const section = $(link.hash);
    const option = element('option', link.textContent);
    option.value = section.id;
    select.append(option);
    const marker = element('span', 'Unsaved changes', 'change-marker');
    marker.title = marker.textContent;
    marker.hidden = true;
    link.append(marker);
    const label = option.textContent;
    link.onclick = event => {
      event.preventDefault();
      show(section.id);
      section.querySelector('h2').focus();
    };
    section.querySelector('h2').tabIndex = -1;
    return {section, link, marker, label, option};
  });

  function show(id, remember = true) {
    if (remember) history.replaceState(null, '', '#' + id);
    select.value = id;
    for (const {section, link} of groups) {
      section.hidden = section.id !== id;
      if (section.hidden) link.removeAttribute('aria-current');
      else link.setAttribute('aria-current', 'location');
    }
    preview.hidden = id !== 'vehicle-identity' && id !== 'appearance';
  }
  select.onchange = () => show(select.value);
  show(groups.find(({link}) => link.hash === location.hash)?.section.id || groups[0].section.id, false);

  return {
    show,
    mark(changes) {
      for (const {section, marker, option, label} of groups) {
        marker.hidden = !changes.has(section.id);
        option.textContent = label + (marker.hidden ? '' : ' •');
      }
    }
  };
}

// Keep the original API values for untouched fields, including checkpoint
// links and line endings normalized by the browser's textarea controls.
function fields(data) {
  const controls = [...form.querySelectorAll('[name]')].map(input => {
    input.value = data[input.name] ?? '';
    return {input, initial: input.value, section: input.closest('section').id};
  });
  colorField(form.elements.display_color);
  return changes => {
    const value = {...data};
    for (const {input, initial, section} of controls) {
      if (input.value === initial && !input.validity.badInput) continue;
      changes.add(section);
      if (!input.value) delete value[input.name];
      else if (input.type === 'number' || input.name === 'build_month') value[input.name] = Number(input.value);
      else if (input.name === 'display_color') value.display_color = input.value.toLowerCase();
      else value[input.name] = input.value;
    }
    return value;
  };
}

function fleetPreview(vehicle, data) {
  const row = preview.querySelector('.framed');
  const selected = data.thumbnail_attachment_id === vehicle.thumbnail_attachment_id;
  describeVehicle(row, {...data, thumbnail_media_id: selected && vehicle.thumbnail_media_id});
  return value => {
    row.querySelector('strong').textContent = value.display_name || 'Garage name';
    row.querySelector('small').textContent = vehicleModel(value);
    const color = form.elements.display_color.validity.valid && value.display_color;
    row.classList.toggle('colored', !!color);
    row.style.setProperty('--vehicle-color', color || '');
    const thumb = row.querySelector('.thumb');
    if (!thumb.querySelector('img')) thumb.textContent = [...(value.display_name || '')].slice(0, 2).join('');
  };
}

function thumbnail(vehicle, data, refresh) {
  let pending;
  let removed = false;
  const remove = $('#remove-thumbnail');
  remove.hidden = !data.thumbnail_attachment_id;
  remove.onclick = () => {
    pending = null;
    removed = !!data.thumbnail_attachment_id;
    remove.hidden = true;
    preview.querySelector('.thumb').replaceWith(element('span', '', 'thumb'));
    refresh();
  };
  imagePicker($('#edit-thumbnail'), {
    title: 'Vehicle thumbnail', action: 'Use crop', limit: 512, status,
    description: 'Preview the square thumbnail here. Save the vehicle to attach the crop.',
    async save(blob) {
      const thumb = element('span', '', 'thumb');
      preview.querySelector('.thumb').replaceWith(thumb);
      await displayImage(new Response(blob), [thumb]);
      pending = {file: new File([blob], 'thumbnail.png', {type: blob.type}),
        key: crypto.randomUUID(), link: creator('media-attachments')};
      removed = false;
      remove.hidden = false;
      refresh();
    }
  });

  return {
    changed: () => !!pending || removed,
    hasCrop: () => !!pending,
    attached: () => !!pending?.attachmentID,
    async apply(value) {
      if (removed) delete value.thumbnail_attachment_id;
      if (!pending) return;
      // Retain both receipts across interrupted saves of the same crop.
      pending.mediaID ??= await uploadOriginal(pending.file, pending.key, 'Vehicle thumbnail');
      pending.attachmentID ??= await pending.link({media_id: pending.mediaID, vehicle_id: vehicle.id});
      value.thumbnail_attachment_id = pending.attachmentID;
    }
  };
}

// A vehicle profile contains only scalar values. A lost PUT reply is
// recoverable only when every saved field agrees with that exact attempt.
function matches(data, attempted) {
  return attempted && Object.keys(data).length === Object.keys(attempted).length &&
    Object.entries(data).every(([key, value]) => attempted[key] === value);
}

function editor(vehicle, path, profile) {
  const tabs = sections();
  const collect = fields(profile.data);
  const render = fleetPreview(vehicle, profile.data);
  const crop = thumbnail(vehicle, profile.data, refresh);
  const {build_month, build_year, acquired_on, retired_on} = form.elements;
  let attempted;
  let leaving = false;

  function refresh() {
    build_year.required = !!build_month.value;
    retired_on.min = acquired_on.value;
    const changes = new Set();
    const value = collect(changes);
    if (crop.changed()) changes.add('appearance');
    tabs.mark(changes);
    save.disabled = !changes.size && !attempted;
    render(value);
    return value;
  }

  function close() {
    if (pageSignal.aborted) return;
    leaving = true;
    location.replace($('#vehicle-link').href);
  }
  $('#cancel').onclick = close;
  window.addEventListener('beforeunload', event => {
    if (leaving || save.disabled) return;
    event.preventDefault();
    event.returnValue = true;
  }, {signal: pageSignal});
  form.oninput = refresh;
  onSave(form, status, async () => {
    const value = refresh();
    const invalid = form.querySelector(':invalid');
    if (invalid) {
      tabs.show(invalid.closest('section').id);
      // Native validation needs a visible field after the save lock lifts.
      requestAnimationFrame(() => invalid.reportValidity());
      return;
    }
    if (save.disabled || leaving) return;
    setStatus(status, 'Saving changes…');
    try {
      let current = profile;
      if (crop.hasCrop() || attempted) {
        current = await read(path);
        if (current.version !== profile.version && !matches(current.data, attempted)) {
          throw new Notice('This vehicle changed. Reload and review the latest version before saving.');
        }
      }
      await crop.apply(value);
      if (!matches(current.data, value)) {
        attempted = value;
        await request(path, {method: 'PUT', version: current.version, value});
      }
      close();
    } catch (error) {
      if (!crop.attached()) throw error;
      const message = error instanceof Notice ? error.message : 'Could not confirm the vehicle update. Retry here.';
      throw new Notice(message + ' The crop is already attached.');
    }
  });
  refresh();
  form.hidden = false;
  return form.elements.display_name;
}

startVehiclePage((vehicle, user) => {
  if (!canEdit(user.role)) throw new Notice('Only members and administrators can edit vehicles.');
  const path = 'vehicles/' + vehicle.id;
  return sectionLoader($('#profile-status'), 'vehicle details', () => read(path),
    profile => editor(vehicle, path, profile))();
});
