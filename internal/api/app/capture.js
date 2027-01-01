import {hasDraft} from './fill-draft.js';
import {measurementEditor} from './measurement.js';
import {vehicleUpload} from './vehicle-upload.js';
import {$, canEdit, pageSignal, plainClick} from './shell.js';

// Open the native picker in the same gesture. The owning form keeps the
// original bytes, metadata choices and retry keys, including on a job.
export function cameraAction(form, reveal) {
  const button = $('#take-photo');
  const input = form.querySelector('input[capture]');
  const locked = () => form.inert || input.matches(':disabled');
  const sync = () => { button.disabled = locked(); };
  const observer = new MutationObserver(sync);
  observer.observe(form, {attributes: true, subtree: true, attributeFilter: ['disabled', 'inert']});
  pageSignal.addEventListener('abort', () => observer.disconnect(), {once: true});
  sync();
  button.hidden = false;
  button.onclick = () => {
    if (locked() || pageSignal.aborted) return;
    reveal?.();
    input.scrollIntoView({block: 'center'});
    input.click();
  };
  return () => observer.disconnect();
}

export function fillupLabel(label, title) {
  const link = $('#log-fillup');
  link.querySelector('.control-label').textContent = label;
  link.setAttribute('aria-label', title);
  link.title = title;
}

// Remembered navigation can suggest a vehicle but cannot authorize a
// destination. Keep the choice local to this action and this document.
function chooseVehicle(title, proceed) {
  const dialog = $('#capture-vehicle');
  const form = dialog.querySelector('form');
  const select = $('#capture-target');
  $('#capture-title').textContent = title;
  form.reset();
  form.onsubmit = event => {
    if (event.submitter?.value === 'cancel') return;
    event.preventDefault();
    const option = select.selectedOptions[0];
    if (!option?.value || pageSignal.aborted) return;
    dialog.close();
    proceed({id: option.value, display_name: option.textContent, odometer_unit: option.dataset.unit});
  };
  dialog.showModal();
}

export function photoDialog(vehicle) {
  const button = $('#take-photo');
  const dialog = $('#capture-photo').content.firstElementChild.cloneNode(true);
  $('main').append(dialog);
  const form = dialog.querySelector('form');
  form.classList.remove('panel');
  form.hidden = false;
  let destination;
  const selected = vehicleUpload(form, () => destination);
  dialog.querySelector('button').onclick = () => {
    if (!form.inert) dialog.close();
  };
  function open(target) {
    destination = target;
    $('#photo-destination').textContent = 'Attach to ' + target.display_name;
    form.querySelector('[role=status]').textContent = '';
    dialog.showModal();
    form.querySelector('input[capture]').click();
  }
  button.hidden = button.disabled = false;
  button.onclick = () => {
    // A retry or a staged batch belongs to the vehicle chosen originally.
    if (selected().length || form.elements.caption.value || form.elements.source.value) dialog.showModal();
    else if (vehicle) open(vehicle);
    else chooseVehicle('Take photo', open);
  };
}

// Keep in-memory edits and unconfirmed writes in their original tab.
// Full-page editors may also hold changes outside the form (such as crops).
export function keepDraft() {
  if ($('.settings, #wheel-set-editor, main form[inert], .selected-files > *')) return true;
  // Even when closed, a dialog locks its outer fieldset for a retry.
  // Service editors signal the same state with their discard button.
  if ($('dialog form > fieldset:disabled, dialog #discard-draft:not([hidden])')) return true;
  const fields = document.querySelectorAll('#note input, #note textarea, #upload input, #update-notes');
  return [...fields].some(field => field.value);
}

const fillupPath = vehicle => '/app/vehicle/' + vehicle.id + '/fuel/new';

// Read the current view at activation time. Lamp selections and timeline
// filters can change without reloading the header. Keep them off the wire.
function fillupDestination(vehicle) {
  const path = fillupPath(vehicle);
  const separate = keepDraft();
  const from = location.pathname === path ? history.state?.fillupFrom || $('#vehicle-link').pathname :
    location.pathname + location.search + location.hash;
  const fragment = new URLSearchParams({[separate ? 'tab' : 'from']: from});
  return {href: path + '#' + fragment, target: separate ? '_blank' : '_self'};
}

export function linkToFillup(vehicle) {
  const link = $('#log-fillup');
  fillupLabel('Fillup', 'Log fillup');
  link.href = fillupPath(vehicle);
  link.onclick = event => {
    const action = event.currentTarget;
    const {href, target} = fillupDestination(vehicle);
    action.target = target;
    if (!plainClick(event)) return;
    if (target === '_self' && location.pathname === fillupPath(vehicle)) {
      // Logging another stop keeps this visit's return destination.
      event.preventDefault();
      location.reload();
    } else action.href = href;
  };
  const another = $('#another-fillup');
  if (another) another.onclick = link.onclick;
}

function fillupAction(user, vehicle) {
  const link = $('#log-fillup');
  link.hidden = false;
  if (!vehicle) {
    link.href = '#capture-vehicle';
    link.setAttribute('aria-haspopup', 'dialog');
    link.onclick = event => {
      event.preventDefault();
      chooseVehicle('Log fillup', selected => {
        const {href, target} = fillupDestination(selected);
        if (target === '_blank') window.open(href, target, 'noopener');
        else location.assign(href);
      });
    };
    return;
  }
  linkToFillup(vehicle);
  hasDraft(user.id, vehicle.id).then(found => {
    if (found && !pageSignal.aborted) fillupLabel('Resume', 'Resume fillup');
  }).catch(() => {
    // The entry page explains if drafts are unavailable in this browser.
  });
}

export function captureActions(user, preferences, {vehicle, choices, suggested}) {
  if (!canEdit(user.role) || pageSignal.aborted) return;
  const group = $('#capture');
  if (!vehicle) {
    const select = $('#capture-target');
    const vehicles = suggested && !choices.some(v => v.id === suggested.id) ? [suggested, ...choices] : choices;
    select.replaceChildren(new Option(vehicles.length ? 'Choose vehicle' : 'No vehicles available', ''), ...vehicles.map(v => {
      const option = new Option(v.display_name, v.id, v.id === suggested?.id);
      if (v.odometer_unit) option.dataset.unit = v.odometer_unit;
      return option;
    }));
    select.form.querySelector('.primary').disabled = !vehicles.length;
  }
  // The fleet can refresh its list while a previous action still owns a retry.
  if (!group.hidden) return;
  group.hidden = false;
  if (!$('#fillup')) fillupAction(user, vehicle);
  // These pages bind the same controls to their own editors and refreshes.
  if ($('#post-update, #upload')) return;
  if (!$('#refresh-activity')) {
    const choose = vehicle ? null : proceed => chooseVehicle('Record measurement', proceed);
    measurementEditor(vehicle, {preferences, choose});
  }
  if (!$('#fillup')) photoDialog(vehicle);
}
