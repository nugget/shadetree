import {pagedList} from './records.js';
import {onSave} from './forms.js';
import {cameraAction, keepDraft} from './capture.js';
import {vehicleUpload} from './vehicle-upload.js';
import {calendar} from './format.js';
import {attachment, fileThumbnails} from './media.js';
import {canEdit, $, creator, element, Notice, read, setStatus, start} from './shell.js';
import {selectedVehicle, vehicleBanner} from './vehicles.js';
import {fuelSummary} from './fuel.js';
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
    if (form.hidden) return;
    form.scrollIntoView({block: 'nearest'});
    form.querySelector('input').focus({preventScroll: true});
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
  vehicleBanner(data);
  $('#active-squawks').style.setProperty('--vehicle-color', data.display_color || '');
  $('#schedule-link').href = location.pathname + '/schedule';
  const recentActivity = activityLoader(id);
  if (canEdit(user.role)) {
    const attach = $('#attach');
    addButton(attach, upload);
    cameraAction(upload, () => {
      if (upload.hidden) attach.click();
    });
    vehicleUpload(upload, () => data, () => {
      if (!$('#file-history').hidden) files();
    });
    const edit = $('#edit-vehicle');
    edit.href = location.pathname + '/edit';
    edit.hidden = false;
    edit.onclick = () => { edit.target = keepDraft() ? '_blank' : '_self'; };
    notes(recentActivity);
  }
  overview(id, view => dashboard(data, view, user.role, files, recentActivity));
  recentActivity();
  entries();
  fuelSummary(id);
});
