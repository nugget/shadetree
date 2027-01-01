import {onSave, runSave} from './forms.js';
import {cameraAction, fillupLabel, keepDraft, linkToFillup, photoDialog} from './capture.js';
import {distanceUnit, setDistanceUnit} from './distance.js';
import {count as formatCount} from './format.js';
import {startVehiclePage} from './vehicles.js';
import {canEdit, $, Notice, plainClick, read, report, request, sectionLoader, setStatus} from './shell.js';
import {describeFill, fuelSummary} from './fuel.js';
import {openDraft} from './fill-draft.js';
import {now, setupStop} from './fill-stop.js';
import {instruments} from './fill-checks.js';
import {deselect, observations, setupPhotos} from './fill-photos.js';
import {uploadOriginal} from './media.js';

const opened = now();

function purchase(vehicleID, fields, draft) {
  const {temperature, temp_unit, volume, volume_unit, cost, currency, reading, unit,
    partial, fuel_economy_reset, station, fuel_grade, notes} = fields;
  return {
    vehicle_id: vehicleID,
    temperature_c: !temperature.value ? undefined : temp_unit.value === 'C' ? temperature.valueAsNumber :
      +((temperature.valueAsNumber - 32) * 5 / 9).toFixed(2),
    volume: volume.valueAsNumber,
    volume_unit: volume_unit.value,
    cost: cost.value ? cost.valueAsNumber : undefined,
    currency: (cost.value || draft.currencyEdited) && currency.value ? currency.value.toUpperCase() : undefined,
    odometer: reading.value ? {reading: reading.valueAsNumber, unit: unit.value, origin: 'observed'} : undefined,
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

function restore(fields, draft, defaultUnit) {
  if (draft.values) {
    for (const field of fields) {
      if (!Object.hasOwn(draft.values, field.name)) continue;
      if (field.type === 'checkbox') field.checked = draft.values[field.name];
      else if (field.type === 'radio') field.checked = draft.values[field.name] === field.value;
      else field.value = draft.values[field.name];
    }
    $('.fill-options').open = draft.expanded;
    // Resume earlier drafts with their original precision. A date-only
    // purchase never inherits the current clock on reload.
    if (!draft.when) {
      const device = draft.device;
      draft.when = device?.selected.includes('date') ? device.data.date :
        {filled_on: draft.previousDate || draft.values.filled_on || opened.filled_on};
      if (device?.selected.includes('location')) draft.location = device.data.location;
      delete draft.device;
    }
    const {temperature_c} = observations(draft);
    if (temperature_c != null) fields.temperature.value = temperature_c;
  } else {
    draft.when = opened;
    setDistanceUnit(fields.unit, defaultUnit);
  }
}

// Keep the return with the current history entry. Reloads retain it, while
// copied links and drafts resumed from another page get their own return.
function fillupOrigin(vehicle) {
  const params = new URLSearchParams(location.hash.slice(1));
  const from = location.hash ? params.get('from') || params.get('tab') : history.state?.fillupFrom;
  const page = from?.split(/[?#]/, 1)[0];
  // Named lamps can contain underscores and percent-encoded UTF-8.
  // Allow only local paths without encoded separators or dot segments.
  const local = page === '/' || (/^\/app(?:\/(?:[a-z0-9_-]|%[89a-fA-F][a-fA-F0-9])+)+$/.test(page) && !page.endsWith('/fuel/new'));
  const dest = local ? from : vehicle;
  const separate = local && (location.hash ? params.has('tab') : history.state?.fillupTab);
  if (location.hash) history.replaceState({fillupFrom: dest, fillupTab: separate}, '', location.pathname);
  return {dest, separate};
}

function returnFromFillup() {
  const vehicle = $('#vehicle-link').pathname;
  const {dest, separate} = fillupOrigin(vehicle);
  const back = $('#return-fillup');
  const historyLink = $('#saved-history');
  back.href = $('#cancel-fillup').href = dest;
  if (back.pathname === '/') back.textContent = 'Back to fleet';
  else if (back.pathname === vehicle) back.textContent = 'Back to vehicle';
  else if (back.pathname.startsWith('/app/work/')) back.textContent = 'Back to work record';
  else if (back.pathname.endsWith('/timeline')) back.textContent = 'Back to timeline';
  else if (back.href === historyLink.href) {
    back.textContent = 'Back to fuel history';
    historyLink.hidden = true;
  }

  function leave() {
    // The original tab still owns its unsaved work. Some browsers may
    // decline to close this tab, so retain a real link to the same view.
    if (separate && history.length === 1) window.close();
    if (!window.closed) location.replace(back.href);
  }
  back.onclick = event => {
    back.target = keepDraft() ? '_blank' : '_self';
    if (back.target === '_blank' || !plainClick(event)) return;
    event.preventDefault();
    leave();
  };
  historyLink.onclick = () => { historyLink.target = keepDraft() ? '_blank' : '_self'; };
  return leave;
}

function saved(vehicle, draft) {
  $('.fill-layout').hidden = true;
  $('#draft-state').textContent = '';
  const box = $('#saved-fill');
  box.hidden = false;
  const info = describeFill(draft.submission.value);
  const count = draft.photos.length;
  const attached = count ? ' Attached ' + formatCount(count, 'photo') + '.' : '';
  box.querySelector('[role=status]').textContent = 'Saved ' + info.volume + ' for ' + vehicle.display_name + ' on ' + info.day + '.' + attached;
  $('#return-fillup').focus();
}

startVehiclePage(async (vehicle, user, preferences) => {
  if (!canEdit(user.role)) throw new Notice('Only members and administrators can log fillups.');
  const form = $('#fillup');
  const fields = form.elements;
  const status = $('#fill-status');
  const state = $('#draft-state');
  const button = form.querySelector('[type=submit]');
  const storage = await openDraft(user.id, vehicle.id).catch(error => {
    if (error?.name === 'SecurityError' || !('indexedDB' in window)) return null;
    throw new Notice('Could not open the local draft. Reload before starting another fillup.');
  });
  const draft = storage?.draft || {photos: []};
  const recent = [];
  let history;
  const edited = new Set();
  if (!form.isConnected) return;
  restore(fields, draft, distanceUnit(vehicle, preferences));
  const leave = returnFromFillup();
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
      if (field.type === 'radio' && !field.checked) continue;
      if (field.name) draft.values[field.name] = field.type === 'checkbox' ? field.checked : field.value;
    }
    draft.expanded = $('.fill-options').open;
  }
  const stop = setupStop(fields, draft, recent, changed);
  function refresh() {
    if (!form.isConnected) return;
    stop.update();
    instruments(fields, history, observations(draft));
    if (draft.submission) {
      $('#trip-baseline').textContent = 'Values locked for retry.';
      $('#trip').value = '—';
      $('#trip-alert').textContent = '';
    }
  }
  function changed() {
    refresh();
    if (!storage || draft.submission || form.inert) return;
    snapshot();
    $('#discard-draft').hidden = false;
    setStatus(state, 'Saving draft…');
    const pending = latest = storage.save(draft);
    pending.then(() => {
      if (pending === latest) state.textContent = 'Draft saved on this device';
    }).catch(error => {
      if (pending === latest) report(error instanceof Notice ? error :
        new Notice('Draft not saved. Keep this page open and check available storage.'), state);
    });
  }
  const clear = setupPhotos(draft, changed);
  const disconnectCamera = cameraAction(form);
  const link = $('#log-fillup');
  fillupLabel('Fillup', 'Return to current fillup');
  link.href = '#fillup';
  link.hidden = false;
  link.onclick = event => {
    event.preventDefault();
    const target = draft.submission ? button : fields.reading;
    target.focus();
    target.scrollIntoView({block: 'center'});
  };
  refresh();
  // The latest reading can come from a job or a spot check between fills.
  if (!storage?.draft && !fields.unit.value) {
    sectionLoader($('#unit-status'), 'odometer unit', () => read('vehicles/' + vehicle.id + '/overview'), ({data}) => {
      if (data.unit && !form.inert && !draft.submission && !edited.has('unit')) {
        setDistanceUnit(fields.unit, distanceUnit(vehicle, preferences, data));
        if (latest) changed();
        else refresh();
      }
      return fields.reading;
    })();
  }
  // The operator can start typing while history is in flight. A late
  // default must never replace a choice, including a cleared currency.
  fuelSummary(vehicle.id, fills => {
    // Only a successful read can establish that this is the first fillup.
    // Keep the same array for the station suggestions and position map.
    history = fills;
    if (fills) recent.splice(0, recent.length, ...fills);
    if (form.inert || draft.submission) return;
    if (fills && !storage?.draft) {
      if (!edited.has('volume_unit')) fields.volume_unit.value = recent[0]?.volume_unit || '';
      if (!edited.has('currency')) fields.currency.value = recent.find(fill => fill.currency)?.currency || '';
    }
    if (!fields.volume_unit.value) $('.fill-options').open = true;
    if (fills && latest) changed();
    else refresh();
  });
  fields.reading.onblur = refresh;
  for (const field of [fields.reading, fields.volume, fields.cost]) {
    field.onkeydown = event => {
      if (event.key !== 'Enter' || event.isComposing) return;
      event.preventDefault();
      if (!field.reportValidity()) return;
      if (field === fields.volume) fields.cost.focus();
      else field.blur();
    };
  }
  form.addEventListener('invalid', event => {
    if (event.target.closest('.fill-options')) $('.fill-options').open = true;
    if (event.target === fields.temperature && $('#temp-edit').hidden) $('[aria-controls=temp-edit]').click();
  }, true);
  $('#cancel-fillup').onclick = async event => {
    if (!plainClick(event)) return;
    event.preventDefault();
    try {
      if (latest && !draft.submission) await latest;
    } catch {
      report(new Notice('The latest draft could not be saved. Keep this page open or discard your changes.'), status);
      return;
    }
    if (form.isConnected) leave();
  };
  form.oninput = event => {
    if (!event.target.name) return;
    edited.add(event.target.name);
    if (event.target.name === 'unit') $('#unit-lookup').hidden = true;
    if (event.target === fields.currency) draft.currencyEdited = true;
    if (event.target === fields.temperature || event.target === fields.temp_unit) deselect(draft, 'temperature');
    changed();
  };
  $('#discard-draft').onclick = () => {
    if (!confirm('Discard this draft and unsent photos? Anything already saved in the archive will remain.')) return;
    return runSave(form, status, async () => {
      await storage.save(null);
      location.reload();
    });
  };

  onSave(form, status, async () => {
    if (button.disabled) return;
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
      throw error instanceof Notice ? error :
        new Notice('Could not save the draft. Check available storage before retrying.');
    }
    try {
      await submit(draft, async value => storage?.save(value), status);
      if (!form.isConnected) return;
      disconnectCamera();
      photoDialog(vehicle);
      linkToFillup(vehicle);
      clear();
      stop.close();
      saved(vehicle, draft);
    } catch (error) {
      if (!form.isConnected) return;
      stage();
      if (draft.submission?.id) {
        const detail = error instanceof Notice ? error.message : 'Retry to finish this fillup.';
        throw new Notice('Fillup saved. ' + detail);
      }
      throw error;
    }
  });
});
