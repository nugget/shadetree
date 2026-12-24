import {$, creator, element, Notice, read, report, request, start} from './shell.js';
import {selectedVehicle, updatePickerColor, updatePickerThumbnail} from './vehicles.js';
import {colorField} from './color.js';
import {imagePicker} from './image.js';

const id = location.pathname.split('/').pop();
const vehicle = 'vehicles/' + id;
const note = $('#note');
const upload = $('#upload');

function editColor(current) {
  const button = $('#edit-color');
  const dialog = $('#vehicle-color');
  const form = dialog.querySelector('form');
  const status = form.querySelector('[role=status]');
  const input = form.elements.display_color;
  const sync = colorField(input);
  let profile;
  button.hidden = false;
  button.style.setProperty('--vehicle-color', current.display_color || '');

  button.onclick = async () => {
    button.disabled = true;
    try {
      // PUT replaces the whole profile. The fleet summary omits private fields.
      profile = await read(vehicle);
      if (!dialog.isConnected) return;
      $('#display_color-label').textContent = profile.data.display_name;
      input.value = profile.data.display_color || '';
      sync();
      status.textContent = '';
      dialog.showModal();
    } catch (error) {
      report(error);
    } finally {
      button.disabled = false;
    }
  };
  $('#cancel-color').onclick = () => dialog.close();
  dialog.oncancel = event => { if (form.inert) event.preventDefault(); };
  // A queued close event can arrive after the editor has reopened.
  dialog.onclose = () => {
    if (dialog.open) return;
    profile = null;
    button.focus({preventScroll: true});
  };
  form.onsubmit = async event => {
    event.preventDefault();
    if (!dialog.open || !profile || form.inert) return;
    const color = input.value.toLowerCase();
    form.inert = true;
    try {
      if (color !== (profile.data.display_color || '')) {
        await request(vehicle, {method: 'PUT', version: profile.version,
          value: {...profile.data, display_color: color || null}});
      }
      if (!dialog.isConnected) return;
      updatePickerColor(color);
      button.style.setProperty('--vehicle-color', color);
      dialog.close();
    } catch (error) {
      report(error, status);
    } finally {
      form.inert = false;
    }
  };
}

function addButton(button, form) {
  button.hidden = false;
  button.onclick = () => {
    form.hidden = !form.hidden;
    button.setAttribute('aria-expanded', String(!form.hidden));
    if (!form.hidden) form.querySelector('input').focus();
  };
}

function attachment(item) {
  const row = element('div', null, 'row');
  const original = item.original;
  const label = element('div');
  label.append(element('strong', item.caption || original.original_filename || 'Original file'));
  label.append(element('small', [item.caption && original.original_filename, original.source,
    original.source_reference, original.byte_size.toLocaleString() + ' bytes'].filter(Boolean).join(' · ')));
  const button = element('button', 'Download');
  button.onclick = async () => {
    button.disabled = true;
    try {
      const response = await request('media/' + item.media_id + '/content');
      const url = URL.createObjectURL(await response.blob());
      const link = element('a');
      link.href = url;
      link.download = original.original_filename || 'original';
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 60000);
    } catch (error) {
      report(error);
    } finally {
      button.disabled = false;
    }
  };
  row.append(label, button);
  return row;
}

function entry(item) {
  const row = element('article');
  row.append(element('strong', item.title || 'Logbook entry'), element('small', item.occurred_on));
  if (item.body) row.append(element('p', item.body, 'entry'));
  return row;
}

function history(path, field, list, more, render) {
  let next, current;
  async function load(offset = 0) {
    const pending = read(vehicle + '/' + path + '?offset=' + offset);
    current = pending;
    more.disabled = true;
    try {
      const {data} = await pending;
      if (pending !== current) return;
      if (!offset) list.replaceChildren();
      list.append(...data[field].map(render));
      if (!list.childElementCount) list.textContent = 'Nothing recorded yet.';
      next = data.next_offset;
      more.hidden = next == null;
    } finally {
      if (pending === current) more.disabled = false;
    }
  }
  more.onclick = () => load(next).catch(error => report(error));
  return load;
}

const files = history('media-attachments', 'attachments', $('#files'), $('#older-files'), attachment);
const entries = history('logbook-entries', 'logbook_entries', $('#entries'), $('#older-entries'), entry);

function notes() {
  addButton($('#write'), note);
  let create = creator('logbook-entries');
  const status = note.querySelector('[role=status]');
  note.onsubmit = async event => {
    event.preventDefault();
    const {title, body, occurred_on} = note.elements;
    if (!body.value.trim()) return report(new Notice('Enter a note.'), status);
    note.inert = true;
    try {
      await create({vehicle_id: id, occurred_on: occurred_on.value, title: title.value.trim() || undefined, body: body.value});
      create = creator('logbook-entries');
      note.reset();
      status.classList.remove('error');
      status.textContent = 'Note saved.';
      await entries().catch(error => report(error));
    } catch (error) {
      report(error, status);
    } finally {
      note.inert = false;
    }
  };
}

// Uploads and attachments have separate retry receipts. Keep each original
// at the head of the queue until its link has been confirmed too.
async function attach(item, source, caption) {
  if (!item.mediaID) {
    const body = new FormData();
    body.set('file', item.file);
    if (source) body.set('source', source);
    const response = await request('media', {method: 'POST', body, key: item.key});
    item.mediaID = (await response.json()).id;
  }
  return item.link({vehicle_id: id, media_id: item.mediaID, caption: caption || undefined});
}

function editThumbnail(current) {
  const button = $('#edit-thumbnail');
  const status = $('#thumbnail-status');
  button.hidden = false;
  let pending;
  imagePicker(button, {
    title: 'Vehicle thumbnail', action: 'Save thumbnail', limit: 512, status,
    description: 'Only the crop is attached to this vehicle. Use Add files to keep the full photo.',
    async save(blob) {
      status.textContent = '';
      // Each crop has its own upload and attachment receipts. Keep both
      // across retries, even if the profile update lost its response.
      if (pending?.blob !== blob) {
        pending = {blob, file: new File([blob], 'thumbnail.png', {type: blob.type}),
          key: crypto.randomUUID(), link: creator('media-attachments')};
      }
      const {data, version} = await read(vehicle);
      const alreadySelected = pending.attachmentID && data.thumbnail_attachment_id === pending.attachmentID;
      if (!alreadySelected && data.thumbnail_attachment_id !== current.thumbnail_attachment_id) {
        throw new Notice('The vehicle thumbnail changed. Reload to see it before choosing another.');
      }
      try {
        pending.attachmentID ??= await attach(pending, 'Vehicle thumbnail', '');
        if (!alreadySelected) {
          await request(vehicle, {method: 'PUT', version,
            value: {...data, thumbnail_attachment_id: pending.attachmentID}});
        }
      } catch (error) {
        if (pending.attachmentID) {
          status.textContent = 'The crop is attached. Check the thumbnail before uploading again.';
        }
        throw error;
      } finally {
        if (pending.mediaID) await files().catch(error => report(error));
      }
      if (!button.isConnected) return;
      current.thumbnail_attachment_id = pending.attachmentID;
      current.thumbnail_media_id = pending.mediaID;
      pending = null;
      updatePickerThumbnail(current);
      status.classList.remove('error');
      status.textContent = 'Thumbnail saved.';
    }
  });
}

function uploads() {
  addButton($('#attach'), upload);
  let queue;
  const status = upload.querySelector('[role=status]');
  const button = upload.querySelector('button');
  const discard = $('#discard');
  const inputs = upload.querySelectorAll('input');
  function reset() {
    queue = null;
    upload.reset();
    inputs.forEach(input => { input.disabled = false; });
    button.textContent = 'Upload and attach';
    discard.hidden = true;
  }
  discard.onclick = () => {
    if (!confirm('Stop this batch? Files already saved will remain in the archive.')) return;
    reset();
    status.textContent = '';
  };
  upload.onsubmit = async event => {
    event.preventDefault();
    const {files: picker, source, caption} = upload.elements;
    const chosen = [...picker.files];
    if (chosen.some(file => file.size > 128 * 1024 * 1024)) {
      return report(new Notice('Each file must be 128 MiB or smaller.'), status);
    }
    queue ??= chosen.map(file => ({file, key: crypto.randomUUID(), link: creator('media-attachments')}));
    button.disabled = true;
    discard.hidden = true;
    inputs.forEach(input => { input.disabled = true; });
    status.classList.remove('error');
    try {
      while (queue.length) {
        status.textContent = 'Attaching ' + (chosen.length - queue.length + 1) + ' of ' + chosen.length + '…';
        await attach(queue[0], source.value.trim(), caption.value.trim());
        queue.shift();
      }
      status.textContent = chosen.length === 1 ? 'File attached.' : chosen.length + ' files attached.';
      reset();
    } catch (error) {
      const detail = error instanceof Notice ? error.message : 'Could not confirm the upload or attachment.';
      const saved = queue[0].mediaID ? ' The current original is saved but its attachment is unconfirmed.' : '';
      report(new Notice((chosen.length - queue.length) + ' attached. ' + detail + saved + ' Retry here to resume.'), status);
      button.textContent = 'Retry remaining files';
      discard.hidden = false;
    } finally {
      button.disabled = false;
      await files().catch(error => report(error));
    }
  };
}

start(async (user, preferences) => {
  const data = await selectedVehicle(id, user, preferences.data);
  document.title = data.display_name + ' · ' + $('.brand strong').textContent;
  $('#vehicle').textContent = data.display_name;
  $('#model').textContent = [data.model_year, data.make, data.model, data.trim].filter(Boolean).join(' ');
  if (user.role !== 'viewer') {
    editColor(data);
    editThumbnail(data);
    notes();
    uploads();
  }
  await Promise.all([files(), entries()]);
});
