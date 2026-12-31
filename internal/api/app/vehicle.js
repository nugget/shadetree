import {pagedList} from './records.js';
import {onSave} from './forms.js';
import {calendar, count} from './format.js';
import {attachment, attachmentPicker, fileThumbnails, uploadOriginal} from './media.js';
import {canEdit, $, creator, element, Notice, read, setStatus, start} from './shell.js';
import {selectedVehicle, thumbnail, vehicleModel} from './vehicles.js';
import {fuelSummary, logLink} from './fuel.js';
import {activityLoader, overview} from './overview.js';
import {dashboard} from './dashboard.js';

const id = location.pathname.split('/').pop();
const vehicle = 'vehicles/' + id;
const note = $('#note');
const upload = $('#upload');

function addButton(button, form) {
  button.hidden = false;
  button.onclick = () => {
    form.hidden = !form.hidden;
    button.setAttribute('aria-expanded', String(!form.hidden));
    if (!form.hidden) form.querySelector('input').focus();
  };
}

function entry(item) {
  const row = element('article');
  row.tabIndex = -1;
  row.append(element('strong', item.title || 'Logbook entry'), element('small', calendar(item.occurred_on)));
  if (item.body) row.append(element('p', item.body, 'entry'));
  return row;
}

function history(path, field, label, name, render) {
  return pagedList({
    list: $('#' + name), more: $('#older-' + name), status: $('#' + name + '-status'), label,
    fetchPage: offset => read(vehicle + '/' + path + '?offset=' + offset),
    rows: data => data[field].map(render),
    empty: 'Nothing recorded yet.',
    ...(field === 'attachments' && fileThumbnails)
  });
}

const files = history('media-attachments', 'attachments', 'original files', 'files', attachment);
const entries = history('logbook-entries', 'logbook_entries', 'logbook entries', 'entries', entry);

function notes(recentActivity) {
  addButton($('#write'), note);
  let create = creator('logbook-entries');
  const status = note.querySelector('[role=status]');
  onSave(note, status, async () => {
    const {title, body, occurred_on} = note.elements;
    if (!body.value.trim()) throw new Notice('Enter a note.');
    await create({vehicle_id: id, occurred_on: occurred_on.value, title: title.value.trim() || undefined, body: body.value});
    create = creator('logbook-entries');
    note.reset();
    setStatus(status, 'Note saved.');
    entries();
    recentActivity();
  });
}

// Uploads and attachments have separate retry receipts. Keep each original
// at the head of the queue until its link has been confirmed too.
async function attach(item, source, caption) {
  item.mediaID ??= await uploadOriginal(item.file, item.key, source);
  return item.link({vehicle_id: id, media_id: item.mediaID, caption: caption || undefined});
}

function uploads() {
  addButton($('#attach'), upload);
  let queue;
  const status = upload.querySelector('[role=status]');
  const selectedFiles = attachmentPicker(upload, status);
  const button = upload.querySelector('[type=submit]');
  const discard = $('#discard');
  const fields = upload.querySelector('fieldset');
  function reset() {
    queue = null;
    upload.reset();
    fields.disabled = false;
    button.textContent = 'Upload and attach';
    discard.hidden = true;
  }
  discard.onclick = () => {
    if (!confirm('Stop this batch? Files already saved will remain in the archive.')) return;
    reset();
    setStatus(status);
  };
  onSave(upload, status, async () => {
    const {source, caption} = upload.elements;
    const chosen = selectedFiles();
    if (!chosen.length) throw new Notice('Choose at least one file.');
    queue ??= chosen.map(file => ({file, key: crypto.randomUUID(), link: creator('media-attachments')}));
    discard.hidden = true;
    fields.disabled = true;
    try {
      while (queue.length) {
        status.textContent = 'Attaching ' + (chosen.length - queue.length + 1) + ' of ' + chosen.length + '…';
        await attach(queue[0], source.value.trim(), caption.value.trim());
        queue.shift();
      }
      status.textContent = chosen.length === 1 ? 'File attached.' : count(chosen.length, 'file') + ' attached.';
      reset();
    } catch (error) {
      const detail = error instanceof Notice ? error.message : 'Could not confirm the upload or attachment.';
      const saved = queue[0].mediaID ? ' The current original is saved but its attachment is unconfirmed.' : '';
      button.textContent = 'Retry remaining files';
      discard.hidden = false;
      throw new Notice((chosen.length - queue.length) + ' attached. ' + detail + saved + ' Retry here to resume.');
    } finally {
      if (!$('#file-history').hidden) files();
    }
  });
  return selectedFiles;
}

start(async (user, preferences) => {
  const data = await selectedVehicle(id, user, preferences.data);
  document.title = data.display_name + ' · ' + $('.brand strong').textContent;
  const home = $('#vehicle');
  home.textContent = data.display_name;
  home.href = location.pathname;
  const link = element('a', null, 'vehicle-home home-link');
  link.href = home.href;
  link.title = data.display_name + ' overview';
  link.append($('#context'));
  const picker = $('#switcher');
  picker.querySelector('.sr-only').textContent += data.display_name;
  picker.before(link);
  const banner = $('.fascia');
  banner.style.setProperty('--vehicle-color', data.display_color || '');
  $('#active-squawks').style.setProperty('--vehicle-color', data.display_color || '');
  banner.append(thumbnail(data, ''));
  $('#model').textContent = vehicleModel(data);
  $('#schedule-link').href = location.pathname + '/schedule';
  const recentActivity = activityLoader(id);
  if (canEdit(user.role)) {
    const selectedFiles = uploads();
    const edit = $('#edit-vehicle');
    edit.href = location.pathname + '/edit';
    edit.hidden = false;
    // Keep an in-progress note or upload alive in its original tab.
    edit.onclick = () => {
      const draft = selectedFiles().length || [...note.elements, ...upload.elements].some(control => control.value);
      edit.target = draft ? '_blank' : '_self';
    };
    notes(recentActivity);
  }
  logLink(id, user);
  overview(id, view => dashboard(data, view, user.role, files, recentActivity));
  recentActivity();
  entries();
  fuelSummary(id);
});
