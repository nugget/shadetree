import {pagedList} from './records.js';
import {logbookEntry} from './logbook.js';
import {cameraAction, keepDraft} from './capture.js';
import {vehicleUpload} from './vehicle-upload.js';
import {calendar} from './format.js';
import {attachment, fileThumbnails} from './media.js';
import {canEdit, $, element, read} from './shell.js';
import {startVehicleView} from './vehicle-panel.js';
import {fuelSummary} from './fuel.js';
import {activityLoader} from './overview.js';
import {dashboard} from './dashboard.js';

const id = location.pathname.split('/')[3];
const vehicle = 'vehicles/' + id;
const upload = $('#upload');

function uploadAction(button, form) {
  const close = $('#close-upload');
  close.hidden = false;
  function reveal(open) {
    form.hidden = !open;
    button.setAttribute('aria-expanded', String(open));
  }
  close.onclick = () => {
    reveal(false);
    (button.hidden ? $('#take-photo') : button).focus();
  };
  button.onclick = () => {
    reveal(form.hidden);
    if (form.hidden) return;
    form.scrollIntoView({block: 'center'});
    form.querySelector('input').focus({preventScroll: true});
  };
  // Header photos and documents share one staged batch, including any
  // unconfirmed uploads. Keep the camera available outside Files.
  cameraAction(form, () => {
    if ($('#file-history').hidden) $('.vehicle-activity').before(form);
    reveal(true);
  });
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

startVehicleView('', ({vehicle: data, user, preferences, measure}) => {
  $('#active-squawks').style.setProperty('--vehicle-color', data.display_color || '');
  const home = $('#vehicle').pathname;
  $('#schedule-link').href = home + '/schedule';
  const recentActivity = activityLoader(id, {measure});
  if (canEdit(user.role)) {
    uploadAction($('#attach'), upload);
    vehicleUpload(upload, () => data, () => {
      if (!$('#file-history').hidden) files();
    });
    const edit = $('#edit-vehicle');
    edit.href = home + '/edit';
    edit.onclick = () => { edit.target = keepDraft() ? '_blank' : '_self'; };
    logbookEntry(id, () => {
      if (!$('#logbook-history').hidden) entries();
      recentActivity();
    });
  }
  recentActivity();
  fuelSummary(id);
  return {
    refresh: recentActivity,
    ready: panel => dashboard(data, panel, user.role, preferences, {
      loadEntries: entries, measure: measure?.open,
      loadFiles() {
        $('#file-history').prepend(upload);
        files();
      }
    })
  };
});
