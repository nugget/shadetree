import {onSave, runSave} from './forms.js';
import {vehiclePath, wheelsLamp} from './indicators.js';
import {saveEdit} from './service-editor.js';
import {canEdit, $, Notice, pageSignal, read, request, sectionLoader, setStatus} from './shell.js';
import {startVehiclePage} from './vehicles.js';

let leaving = false;

function leave() {
  if (pageSignal.aborted || leaving) return;
  leaving = true;
  location.replace($('#wheels-link').href);
}

async function loadSet(vehicle, id, path) {
  const [record, {data}] = await Promise.all([read(path), read('vehicles/' + vehicle.id + '/wheel-equipment')]);
  const set = data.sets.find(s => s.wheel_set_id === id);
  if (!set || record.data.vehicle_id !== vehicle.id || record.data.disposed_on) {
    throw new Notice('This set is no longer in this vehicle’s inventory. Return to Wheels to review the current sets.');
  }
  let blocked;
  if (data.wheels.some(w => w.wheel_set_id === id && (w.position || w.elsewhere))) {
    blocked = 'Remove all wheels in this set from the vehicle before retiring it.';
  } else if (data.sets.length === 1) {
    // Use the workshop's retirement day, including vehicles due to retire later.
    const {data: active} = await read('vehicles?status=active');
    if (active.vehicles.some(v => v.id === vehicle.id)) {
      blocked = 'Add another set first. An active vehicle needs at least one wheel set.';
    }
  }
  return {record, set, blocked};
}

function retirement(path, record) {
  const dialog = $('#retirement');
  const form = dialog.querySelector('form');
  const status = form.querySelector('[role=status]');
  const {disposed_on, disposition} = form.elements;
  disposed_on.min = record.data.acquired_on || '';
  $('#retirement-title').textContent = 'Retire “' + record.data.name + '”?';
  $('#retire-set').onclick = () => dialog.showModal();
  $('#cancel-retirement').onclick = () => dialog.close();
  onSave(form, status, async () => {
    const value = {...record.data, disposed_on: disposed_on.value};
    if (disposition.value.trim()) value.disposition = disposition.value.trim();
    setStatus(status, 'Retiring set…');
    await saveEdit(path, record, value);
    leave();
  });
}

function deletion(path, record) {
  const status = $('#ownership-status');
  $('#delete-set').onclick = () => {
    if (!confirm('Delete “' + record.data.name + '”? Only an empty set with no recorded wheel changes can be deleted.')) return;
    runSave($('#set-details'), status, async () => {
      await request(path, {method: 'DELETE', version: record.version});
      leave();
    });
  };
}

function editor(path, user, {record, set, blocked}) {
  const form = $('#wheel-set-editor');
  const status = $('#set-status');
  const save = $('#save-set');
  const retire = $('#retire-set');
  const remove = $('#delete-set');
  // Retry reconciliation can advance record.data while the form is open.
  const original = record.data;
  const fields = [...form.querySelectorAll('[name]')].map(input => {
    input.value = original[input.name] ?? '';
    return {input, initial: input.value};
  });
  const changed = ({input, initial}) => input.value !== initial || input.validity.badInput;
  function refresh() {
    if (pageSignal.aborted) return;
    const dirty = fields.some(changed) || !!record.attempted;
    save.disabled = !dirty;
    save.textContent = record.attempted ? 'Retry save' : 'Save changes';
    retire.disabled = remove.disabled = !!blocked || dirty;
    $('#ownership-hint').textContent = blocked || (dirty ? 'Save or cancel the edits above before ending ownership.' :
      'Retire a set you sold, donated or scrapped. Its history stays with the vehicle.');
  }

  if (!blocked) {
    // Keep an interrupted retirement separate from an ordinary metadata edit.
    retirement(path, {...record});
    if (user.role === 'admin' && set.empty) {
      remove.hidden = false;
      deletion(path, record);
    }
  }
  $('#cancel-set').onclick = leave;
  window.addEventListener('beforeunload', event => {
    if (leaving || save.disabled) return;
    event.preventDefault();
    event.returnValue = true;
  }, {signal: pageSignal});
  form.oninput = refresh;
  onSave(form, status, async () => {
    if (save.disabled || leaving) return;
    // Preserve untouched values, including line endings normalized by the form.
    const value = {...original};
    for (const {input} of fields.filter(changed)) {
      if (input.value) value[input.name] = input.value;
      else delete value[input.name];
    }
    setStatus(status, 'Saving changes…');
    try {
      await saveEdit(path, record, value);
      leave();
    } finally {
      refresh();
    }
  }, $('#set-details'));
  refresh();
  $('#set-details').hidden = false;
  return form.elements.namedItem('name');
}

startVehiclePage((vehicle, user) => {
  if (!canEdit(user.role)) throw new Notice('Only members and administrators can edit wheel sets.');
  $('#wheels-link').href = vehiclePath(vehicle.id, wheelsLamp.slug);
  const id = location.pathname.split('/')[5];
  if (!/^[a-f0-9-]{36}$/.test(id)) throw new Notice('Invalid wheel set.');
  const path = 'wheel-sets/' + id;
  return sectionLoader($('#set-loading'), 'wheel set', () => loadSet(vehicle, id, path),
    result => editor(path, user, result))();
});
