import {rangeLabel} from './format.js';
import {$, element, Notice, report} from './shell.js';
import {savePreferences, startPersonal} from './personal.js';
import {describeVehicle, sortVehicles} from './vehicles.js';
import {reorder} from './reorder.js';

const list = $('#order-list');
const modes = $('#modes');
const undo = $('#undo');
const status = $('#order-status');
const help = {
  alphabetical: 'Sorted by display name from A to Z.',
  recent: 'Vehicles you’ve opened in this browser come first.',
  custom: 'Drag a handle or tap it to choose a position.'
};

// Only active vehicles can move. Keep every absent ID in its original slot,
// then append any remaining active vehicles, including newly ranked ones.
function mergeOrder(saved, visible) {
  const active = new Set(visible);
  let index = 0;
  const merged = saved.map(id => active.has(id) ? visible[index++] : id);
  return merged.concat(visible.slice(index));
}

function range() {
  const height = list.firstElementChild?.offsetHeight;
  if (!height) return;
  const count = list.childElementCount;
  const first = Math.floor(list.scrollTop / height) + 1;
  const last = Math.min(count, Math.ceil((list.scrollTop + list.clientHeight) / height));
  $('#range').textContent = rangeLabel(first, last, count);
}

function vehicleRow(vehicle) {
  const row = $('#order-row').content.firstElementChild.cloneNode(true);
  const handle = row.querySelector('button');
  describeVehicle(row, vehicle);
  row.append(handle);
  return row;
}

function choosePosition(button, name, index, count, move) {
  const menu = $('#positions');
  const places = menu.querySelector('div');
  $('#move-title').textContent = 'Move ' + name + ' to position';
  places.replaceChildren(...Array.from({length: count}, (_, i) => {
    const place = element('button', i + 1);
    place.setAttribute('aria-pressed', i === index);
    place.onclick = () => {
      menu.hidePopover();
      move(index, i);
    };
    return place;
  }));
  menu.onbeforetoggle = event => button.setAttribute('aria-expanded', event.newState === 'open');
  menu.showPopover({source: button});
  const rect = button.getBoundingClientRect();
  menu.style.left = Math.max(8, rect.right - menu.offsetWidth) + 'px';
  const top = rect.bottom + menu.offsetHeight + 12 < innerHeight ? rect.bottom + 4 : rect.top - menu.offsetHeight - 4;
  menu.style.top = Math.max(8, top) + 'px';
  places.children[index].focus({preventScroll: true});
  places.children[index].scrollIntoView({block: 'nearest'});
}

startPersonal(async (user, preferences, header) => {
  const picker = await header;
  if (!picker) return;
  const {vehicles, reorderPicker} = picker;
  const rows = new Map(vehicles.map(v => [v.id, vehicleRow(v)]));
  const history = [];
  let ordered;

  function render(value) {
    const mode = value.vehicle_sort;
    for (const input of modes.elements) input.checked = mode === input.value;
    const movable = mode === 'custom' && vehicles.length > 1;
    const hint = $('#order-help');
    hint.textContent = vehicles.length ? help[mode] : 'No active vehicles on file.';
    hint.hidden = mode === 'custom' && vehicles.length === 1;
    ordered = sortVehicles(vehicles, user, value);
    reorderPicker(ordered);
    list.hidden = !ordered.length;
    // In custom mode the handles already let keyboard users reach each row.
    list.tabIndex = movable ? -1 : 0;
    const scroll = list.scrollTop;
    list.replaceChildren(...ordered.map((v, index) => {
      const row = rows.get(v.id);
      const grip = row.querySelector('button');
      row.querySelector('.position').textContent = index + 1;
      grip.hidden = !movable;
      grip.setAttribute('aria-label', 'Move ' + v.display_name + ', position ' + (index + 1) + ' of ' + ordered.length);
      return row;
    }));
    list.scrollTop = scroll;
    range();
  }

  async function save(patch, focus, reverting = false) {
    if (modes.disabled) return;
    const before = preferences.data;
    const next = {...before, ...patch};
    const previous = {};
    for (const key of Object.keys(patch)) previous[key] = before[key];
    status.textContent = '';
    status.classList.remove('error');
    modes.disabled = undo.disabled = true;
    list.inert = true;
    if (patch.vehicle_sort) list.scrollTop = 0;
    render(next);
    try {
      preferences = await savePreferences(preferences.version, patch);
      const current = preferences.data;
      // Another client can write between our PATCH and the version refresh.
      // Never use that client's version to undo a change we didn't make.
      if (current.vehicle_sort !== next.vehicle_sort ||
          JSON.stringify(current.vehicle_order) !== JSON.stringify(next.vehicle_order)) {
        history.length = 0;
        throw new Notice('Vehicle order changed elsewhere. Review the latest order before editing.');
      }
      if (reverting) history.pop();
      else history.push(previous);
      status.textContent = reverting ? 'Change undone.' : 'Vehicle order saved.';
    } catch (error) {
      if (!list.isConnected) return;
      render(preferences.data);
      report(error, status);
    } finally {
      undo.hidden = !history.length;
      modes.disabled = undo.disabled = list.inert = false;
      if (document.activeElement === document.body) focus?.focus({preventScroll: true});
    }
  }

  function move(from, to) {
    if (from === to) return;
    const vehicle = ordered[from];
    const ids = ordered.map(v => v.id);
    ids.splice(from, 1);
    ids.splice(to, 0, vehicle.id);
    const row = rows.get(vehicle.id);
    save({vehicle_order: mergeOrder(preferences.data.vehicle_order, ids)}, row.querySelector('button'));
    row.scrollIntoView({block: 'nearest'});
  }

  undo.onclick = () => save(history.at(-1), undo, true);
  modes.onchange = event => save({vehicle_sort: event.target.value}, event.target);
  reorder(list, move, (button, index) => {
    choosePosition(button, ordered[index].display_name, index, ordered.length, move);
  });
  list.onscroll = () => {
    $('#positions:popover-open')?.hidePopover();
    range();
  };
  new ResizeObserver(range).observe(list);
  render(preferences.data);
});
