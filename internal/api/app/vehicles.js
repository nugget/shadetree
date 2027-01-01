import {captureActions} from './capture.js';
import {sortVehicles} from './vehicle-order.js';
import {quantity} from './format.js';
import {
  $, displayImage, element, Notice, read, rememberContext, rememberedContext, report, request, start
} from './shell.js';
import {setupPicker} from './picker.js';

function recent(key) {
  try {
    const saved = JSON.parse(localStorage.getItem(key));
    if (Array.isArray(saved)) return saved;
  } catch {
    // No usable selection history on this device.
  }
  return [];
}

export async function fleet(user, preferences, status = 'active') {
  const {data} = await read('vehicles?status=' + status);
  return orderedVehicles(data.vehicles, user, preferences);
}

export function orderedVehicles(vehicles, user, preferences) {
  const history = preferences.vehicle_sort === 'recent' ? recent('shadetree.recent.' + user.id) : [];
  return sortVehicles(vehicles, preferences, history);
}

function thumbnail(vehicle, fallback = [...vehicle.display_name].slice(0, 2).join('')) {
  const thumb = element('span', fallback, 'thumb');
  thumb.setAttribute('aria-hidden', 'true');
  if (vehicle.thumbnail_media_id) {
    thumb.dataset.media = vehicle.thumbnail_media_id;
    images.observe(thumb);
  }
  return thumb;
}

function vehicleColor(target, color) {
  target.classList.toggle('colored', !!color);
  target.style.setProperty('--vehicle-color', color || '');
}

export function vehicleModel(vehicle) {
  const model = [vehicle.model_year, vehicle.make, vehicle.model, vehicle.trim].filter(Boolean).join(' ');
  const code = vehicle.generation_code?.trim();
  // A garage name imported from a trip log can already contain the generation.
  const words = ((vehicle.display_name || '') + ' ' + model).toLowerCase().split(/\s+/);
  return code && !words.includes(code.toLowerCase()) ? [model, code].filter(Boolean).join(' · ') : model;
}

export function vehicleBanner(vehicle) {
  const banner = $('.fascia');
  vehicleColor(banner, vehicle.display_color);
  banner.append(thumbnail(vehicle, ''));
  $('#model').textContent = vehicleModel(vehicle);
}

export function describeVehicle(target, vehicle) {
  vehicleColor(target, vehicle.display_color);
  const text = element('span');
  text.append(element('strong', vehicle.display_name),
    element('small', vehicleModel(vehicle)));
  target.append(thumbnail(vehicle), text);
}

function vehicleLink(vehicle, user, className) {
  const historyKey = 'shadetree.recent.' + user.id;
  const link = element('a', null, className);
  link.href = '/app/vehicle/' + vehicle.id;
  describeVehicle(link, vehicle);
  link.onclick = () => {
    try {
      // Opening a vehicle in a new tab leaves this dashboard alive.
      const others = recent(historyKey).filter(id => id !== vehicle.id);
      localStorage.setItem(historyKey, JSON.stringify([vehicle.id, ...others]));
    } catch {
      // Browsers with storage disabled can still use the fleet.
    }
  };
  return link;
}

// Fetch a protected image once for the header, picker and page when any
// copy comes into view, then release its URL after decoding.
const images = new IntersectionObserver(entries => {
  for (const {target, isIntersecting} of entries) {
    const id = target.dataset.media;
    if (!isIntersecting || !id) continue;
    const copies = document.querySelectorAll('[data-media="' + CSS.escape(id) + '"]');
    for (const thumb of copies) {
      images.unobserve(thumb);
      delete thumb.dataset.media;
    }
    request('media/' + id + '/content').then(response => displayImage(response, copies)).catch(() => {
      // A withdrawn or unavailable image leaves the initials or banner stripes in place.
    });
  }
});

function links(container, list, user, className) {
  for (const thumb of container.querySelectorAll('[data-media]')) images.unobserve(thumb);
  const rows = new Map(list.map(v => [v.id, vehicleLink(v, user, className)]));
  container.replaceChildren(...rows.values());
  return rows;
}

export function displayFleet(user, preferences, list, status) {
  links($('#vehicles'), list, user, 'tile panel framed');
  if (!list.length) $('#vehicles').textContent = 'No ' + status + ' vehicles on file.';
  if (status === 'active') picker(user, preferences, list);
}

function picker(user, preferences, list, current, confirmed = false) {
  const button = $('#switcher');
  const check = $('#picker-check');
  const choices = $('#choices');
  const rows = links(choices, list, user);
  let selected = $('#picker a');
  if (current) {
    button.querySelector('.mark').replaceWith(thumbnail(current));
    $('#context').textContent = current.display_name;
    selected = rows.get(current.id);
    if (!selected) {
      selected = vehicleLink(current, user);
      selected.querySelector('small').textContent = 'Retired';
      choices.prepend(selected);
    }
  }
  selected.setAttribute('aria-current', selected.pathname === location.pathname ? 'page' : 'true');
  selected.append(check);
  $('#vehicle-count').textContent = '· ' + quantity(list.length);
  $('#tune').hidden = !$('#choices .colored');
  if (button.hidden) {
    setupPicker();
    button.hidden = false;
  }
  captureActions(user, preferences, confirmed && current ? {vehicle: current} : {choices: list, suggested: current});
  // Keep decoded thumbnails and any retired selection when the order changes.
  return ordered => {
    choices.append(...ordered.map(v => rows.get(v.id)));
    captureActions(user, preferences, {choices: ordered, suggested: current});
  };
}

async function findVehicle(id, active, user, preferences) {
  const current = active.find(v => v.id === id);
  if (current) return current;
  const retired = await fleet(user, preferences, 'retired');
  return retired.find(v => v.id === id);
}

export async function contextPicker(user, preferences, selection) {
  const id = selection ?? rememberedContext(user);
  // A file sets the tab's context even if we leave before its picker loads.
  if (selection !== undefined) rememberContext(user, id);
  const vehicles = await fleet(user, preferences);
  const current = /^[a-f0-9-]{36}$/.test(id) ? await findVehicle(id, vehicles, user, preferences) : null;
  if (!$('#switcher')) return;
  if (selection && !current) rememberContext(user, '');
  return {vehicles, reorderPicker: picker(user, preferences, vehicles, current, !!selection)};
}

// Only Vehicle order needs to wait for the fleet. Other pages stay
// usable while the header loads or if its request fails.
export function startWithPicker(show, admin = false) {
  start((user, preferences) => {
    const header = contextPicker(user, preferences.data);
    header.catch(error => report(error));
    return show(user, preferences, header);
  }, admin);
}

export async function selectedVehicle(id, user, preferences) {
  if (!/^[a-f0-9-]{36}$/.test(id)) throw new Notice('Invalid vehicle.');
  const active = await fleet(user, preferences);
  const current = await findVehicle(id, active, user, preferences);
  if (!current) throw new Notice('This vehicle is no longer available.');
  picker(user, preferences, active, current, true);
  rememberContext(user, id);
  return current;
}

export function startVehiclePage(show) {
  start(async (user, preferences) => {
    const id = location.pathname.split('/')[3];
    const vehicle = await selectedVehicle(id, user, preferences.data);
    document.title = $('h1').textContent + ' · ' + vehicle.display_name + ' · ' + $('.brand strong').textContent;
    $('#vehicle-link').href = '/app/vehicle/' + id;
    $('#vehicle-link span').textContent = vehicle.display_name;
    await show(vehicle, user, preferences.data);
  });
}
