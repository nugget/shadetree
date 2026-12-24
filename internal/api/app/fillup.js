import {$, Notice, report, request} from './shell.js';
import {describeFill, fuelSummary, startFuel} from './fuel.js';
import {openDraft} from './fill-draft.js';
import {observations, setupPhotos} from './fill-photos.js';
import {uploadOriginal} from './media.js';

function purchase(vehicleID, fields, draft) {
  const {filled_on, volume, volume_unit, cost, currency, reading, unit,
    partial, fuel_economy_reset, station, fuel_grade, notes} = fields;
  return {
    vehicle_id: vehicleID,
    filled_on: filled_on.value,
    volume: volume.valueAsNumber,
    volume_unit: volume_unit.value,
    cost: cost.value ? cost.valueAsNumber : undefined,
    currency: (cost.value || draft.currencyEdited) && currency.value ? currency.value.toUpperCase() : undefined,
    odometer: reading.value ? {reading: reading.valueAsNumber, unit: unit.value} : undefined,
    partial: partial.checked,
    fuel_economy_reset: fuel_economy_reset.checked,
    station: station.value.trim() || undefined,
    fuel_grade: fuel_grade.value.trim() || undefined,
    notes: notes.value || undefined,
    ...observations(draft)
  };
}

// A confirmed purchase, each original and each link have independent
// receipts. Persist intent before sending anything. Never retry on page load.
async function submit(draft, save, status) {
  const {submission, photos} = draft;
  if (!submission.id) {
    status.textContent = 'Saving fillup…';
    try {
      const response = await request('fuel-fills', {method: 'POST', key: submission.key, value: submission.value});
      submission.id = (await response.json()).id;
    } catch (error) {
      // A definite rejection permits corrections. For an unknown outcome
      // keep the exact body and key locked until the receipt is recovered.
      if (error instanceof Notice) {
        delete draft.submission;
        await save(draft);
      }
      throw error;
    }
  }
  for (const [index, photo] of photos.entries()) {
    if (photo.attached) continue;
    status.textContent = 'Fillup saved. Attaching photo ' + (index + 1) + ' of ' + photos.length + '…';
    if (!photo.mediaID) {
      await save(draft);
      photo.mediaID = await uploadOriginal(photo.file, photo.key, 'Fuel fill');
      await save(draft);
    }
    await request('media-attachments', {method: 'POST', key: photo.linkKey,
      value: {fuel_fill_id: submission.id, media_id: photo.mediaID}});
    photo.attached = true;
  }
  await save(null);
}

function restore(fields, draft, vehicle, last) {
  if (draft.values) {
    for (const field of fields) {
      if (!field.name) continue;
      if (field.type === 'checkbox') field.checked = draft.values[field.name];
      else field.value = draft.values[field.name];
    }
    $('.fill-options').open = draft.expanded;
  } else {
    const now = new Date();
    fields.filled_on.valueAsNumber = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
    fields.volume_unit.value = last?.volume_unit || '';
    fields.currency.value = last?.currency || '';
    fields.unit.value = vehicle.odometer_unit || last?.odometer_reading?.unit || '';
  }
  fields.unit.required = !!fields.reading.value;
}

function saved(vehicle, draft) {
  $('.fill-layout').hidden = true;
  $('#draft-state').textContent = '';
  const box = $('#saved-fill');
  box.hidden = false;
  const info = describeFill(draft.submission.value);
  const count = draft.photos.length;
  const attached = count ? ' Attached ' + count + (count === 1 ? ' photo.' : ' photos.') : '';
  box.querySelector('[role=status]').textContent = 'Saved ' + info.volume + ' for ' + vehicle.display_name + ' on ' + info.day + '.' + attached;
  box.querySelector('a').focus();
}

startFuel(async (vehicle, user) => {
  if (user.role === 'viewer') throw new Notice('Only members and administrators can log fillups.');
  const form = $('#fillup');
  const fields = form.elements;
  const status = form.querySelector('[role=status]');
  const state = $('#draft-state');
  const button = form.querySelector('[type=submit]');
  const storage = await openDraft(user.id, vehicle.id).catch(error => {
    if (error?.name === 'SecurityError' || !('indexedDB' in window)) return null;
    throw new Notice('Could not open the local draft. Reload before starting another fillup.');
  });
  const draft = storage?.draft || {photos: []};
  const recent = await fuelSummary(vehicle.id) || [];
  if (!form.isConnected) return;
  restore(fields, draft, vehicle, recent[0]);
  const close = $('#cancel-fillup');
  close.href = $('#vehicle-link').href;
  form.hidden = false;

  function stage() {
    $('#purchase').disabled = !!draft.submission;
    if (draft.submission?.id) {
      button.textContent = 'Resume attachments';
      status.textContent = 'Fillup saved. Finish attaching the remaining photos.';
    } else if (draft.submission) {
      button.textContent = 'Retry save';
      status.textContent = 'Save unconfirmed. Retry to recover the same fillup.';
    } else button.textContent = 'Save fillup';
  }
  stage();
  if (storage?.draft) {
    $('#discard-draft').hidden = false;
    state.textContent = 'Draft restored';
  }
  if (!storage) report(new Notice('Local storage unavailable. Keep this page open until saved.'), state);

  let latest;
  function snapshot() {
    draft.values = {};
    for (const field of fields) {
      if (field.name) draft.values[field.name] = field.type === 'checkbox' ? field.checked : field.value;
    }
    draft.expanded = $('.fill-options').open;
  }
  function changed() {
    if (!storage || draft.submission || form.inert) return;
    snapshot();
    $('#discard-draft').hidden = false;
    state.classList.remove('error');
    state.textContent = 'Saving draft…';
    const pending = latest = storage.save(draft);
    pending.then(() => {
      if (pending === latest) state.textContent = 'Draft saved on this device';
    }).catch(error => {
      if (pending === latest) report(error instanceof Notice ? error :
        new Notice('Draft not saved. Keep this page open and check available storage.'), state);
    });
  }
  const clear = setupPhotos(draft, changed, recent);
  close.onclick = async event => {
    if (!latest || draft.submission) return;
    event.preventDefault();
    try {
      await latest;
      if (form.isConnected) location.assign(close.href);
    } catch {
      report(new Notice('The latest draft could not be saved. Keep this page open or discard your changes.'), status);
    }
  };
  form.oninput = event => {
    if (!event.target.name) return;
    if (event.target === fields.currency) draft.currencyEdited = true;
    fields.unit.required = !!fields.reading.value;
    changed();
  };
  $('#discard-draft').onclick = async () => {
    if (!confirm('Discard this draft and unsent photos? Anything already saved in the archive will remain.')) return;
    form.inert = true;
    try {
      await storage.save(null);
      location.reload();
    } catch (error) {
      form.inert = false;
      report(error, status);
    }
  };

  form.onsubmit = async event => {
    event.preventDefault();
    if (form.inert || button.disabled) return;
    form.inert = true;
    status.classList.remove('error');
    const firstAttempt = !draft.submission;
    if (firstAttempt) {
      snapshot();
      draft.submission = {key: crypto.randomUUID(), value: purchase(vehicle.id, fields, draft)};
    }
    try {
      await storage?.save(draft);
    } catch (error) {
      // No network request was made. Leave an unsubmitted draft editable
      // so a photo can be removed if local storage ran out of space.
      if (firstAttempt) delete draft.submission;
      form.inert = false;
      report(error instanceof Notice ? error :
        new Notice('Could not save the draft. Check available storage before retrying.'), status);
      return;
    }
    try {
      await submit(draft, async value => storage?.save(value), status);
      if (!form.isConnected) return;
      clear();
      saved(vehicle, draft);
    } catch (error) {
      if (!form.isConnected) return;
      form.inert = false;
      stage();
      if (draft.submission?.id) {
        const detail = error instanceof Notice ? error.message : 'Retry to finish this fillup.';
        report(new Notice('Fillup saved. ' + detail), status);
      } else report(error, status);
    }
  };
});
