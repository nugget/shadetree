import {$, element, read, Notice, rememberContext, request} from './shell.js';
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
  const order = preferences.vehicle_sort === 'custom' ? preferences.vehicle_order :
    preferences.vehicle_sort === 'recent' ? recent('shadetree.recent.' + user.id) : [];
  const rank = new Map(order.map((id, i) => [id, i]));
  return data.vehicles.sort((a, b) => (rank.get(a.id) ?? Infinity) - (rank.get(b.id) ?? Infinity) ||
    a.display_name.localeCompare(b.display_name));
}

function thumbnail(vehicle) {
  const thumb = element('span', [...vehicle.display_name].slice(0, 2).join(''), 'thumb');
  thumb.setAttribute('aria-hidden', 'true');
  if (vehicle.thumbnail_media_id) {
    thumb.dataset.media = vehicle.thumbnail_media_id;
    images.observe(thumb);
  }
  return thumb;
}

function vehicleLink(vehicle, user, className) {
  const historyKey = 'shadetree.recent.' + user.id;
  const link = element('a', null, className);
  link.href = '/app/vehicle/' + vehicle.id;
  if (vehicle.display_color) {
    link.classList.add('colored');
    link.style.setProperty('--vehicle-color', vehicle.display_color);
  }
  if (link.pathname === location.pathname) link.setAttribute('aria-current', 'page');
  const text = element('span');
  text.append(element('strong', vehicle.display_name),
    element('small', [vehicle.model_year, vehicle.make, vehicle.model].filter(Boolean).join(' ')));
  link.append(thumbnail(vehicle), text);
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

// A vehicle can appear twice on the same page. Fetch its protected image
// once, when either copy comes into view, and release the URL after decoding.
const images = new IntersectionObserver(entries => {
  for (const {target, isIntersecting} of entries) {
    const id = target.dataset.media;
    if (!isIntersecting || !id) continue;
    const copies = document.querySelectorAll('[data-media="' + CSS.escape(id) + '"]');
    for (const thumb of copies) {
      images.unobserve(thumb);
      delete thumb.dataset.media;
    }
    loadImage(id, copies).catch(() => {
      // A withdrawn or unavailable image leaves the initials in place.
    });
  }
});

async function loadImage(id, copies) {
  const response = await request('media/' + id + '/content');
  const url = URL.createObjectURL(await response.blob());
  try {
    await Promise.all([...copies].map(async thumb => {
      const img = new Image();
      img.alt = '';
      img.src = url;
      await img.decode();
      thumb.replaceChildren(img);
    }));
  } finally {
    URL.revokeObjectURL(url);
  }
}

function links(container, list, user, className) {
  for (const thumb of container.querySelectorAll('[data-media]')) images.unobserve(thumb);
  container.replaceChildren(...list.map(v => vehicleLink(v, user, className)));
}

export function displayFleet(user, list, status) {
  links($('#vehicles'), list, user, 'tile panel');
  if (!list.length) $('#vehicles').textContent = 'No ' + status + ' vehicles on file.';
  if (status === 'active') picker(user, list);
}

function picker(user, list, current) {
  const button = $('#switcher');
  const check = $('#picker-check');
  if (current) {
    button.querySelector('.mark').replaceWith(thumbnail(current));
    $('#context').textContent = current.display_name;
  } else {
    $('#picker a').setAttribute('aria-current', 'page');
  }
  links($('#choices'), list, user);
  if (current && !list.includes(current)) {
    const retired = vehicleLink(current, user);
    retired.querySelector('small').textContent = 'Retired';
    $('#choices').prepend(retired);
  }
  $('#picker [aria-current]').append(check);
  $('#vehicle-count').textContent = '· ' + list.length;
  $('#tune').hidden = !$('#choices .colored');
  if (button.hidden) {
    setupPicker();
    button.hidden = false;
  }
}

export async function selectedVehicle(id, user, preferences) {
  if (!/^[a-f0-9-]{36}$/.test(id)) throw new Notice('Invalid vehicle.');
  const active = await fleet(user, preferences);
  let current = active.find(v => v.id === id);
  if (!current) {
    const retired = await fleet(user, preferences, 'retired');
    current = retired.find(v => v.id === id);
    if (!current) throw new Notice('This vehicle is no longer available.');
  }
  picker(user, active, current);
  rememberContext(user, id);
  return current;
}
