import {$, element, read, report, request, start} from './shell.js';

function tile(vehicle, history) {
  const link = element('a', null, 'tile panel');
  link.href = '/api/v1/app/vehicle/' + vehicle.id;
  const thumb = element('span', [...vehicle.display_name].slice(0, 2).join(''), 'thumb');
  thumb.setAttribute('aria-hidden', 'true');
  if (vehicle.display_color) thumb.style.setProperty('--paint', vehicle.display_color);
  if (vehicle.thumbnail_media_id) {
    thumb.dataset.media = vehicle.thumbnail_media_id;
    images.observe(thumb);
  }
  const text = element('span');
  text.append(element('strong', vehicle.display_name),
    element('small', [vehicle.model_year, vehicle.make, vehicle.model].filter(Boolean).join(' ')));
  link.append(thumb, text);
  link.onclick = () => {
    try {
      localStorage.setItem(history.key, JSON.stringify([vehicle.id, ...history.ids.filter(id => id !== vehicle.id)]));
    } catch {
      // Browsers with storage disabled can still use the fleet.
    }
  };
  return link;
}

const images = new IntersectionObserver(entries => {
  for (const entry of entries) {
    if (!entry.isIntersecting) continue;
    images.unobserve(entry.target);
    thumbnail(entry.target).catch(() => {
      // A withdrawn or unavailable image leaves the vehicle name in place.
    });
  }
});

async function thumbnail(thumb) {
  const response = await request('media/' + thumb.dataset.media + '/content');
  const url = URL.createObjectURL(await response.blob());
  try {
    const img = new Image();
    img.alt = '';
    img.src = url;
    await img.decode();
    thumb.replaceChildren(img);
  } finally {
    URL.revokeObjectURL(url);
  }
}

start(async (user, preferences) => {
  const history = {key: 'shadetree.recent.' + user.id, ids: []};
  try {
    const saved = JSON.parse(localStorage.getItem(history.key));
    if (Array.isArray(saved)) history.ids = saved;
  } catch {
    // No usable selection history on this device.
  }
  const menu = $('#fleet');
  const display = async () => {
    menu.disabled = true;
    try {
      const {data} = await read('vehicles?status=' + menu.value);
      const list = data.vehicles;
      const order = preferences.vehicle_sort === 'custom' ? preferences.vehicle_order :
        preferences.vehicle_sort === 'recent' ? history.ids : [];
      const rank = new Map(order.map((id, i) => [id, i]));
      list.sort((a, b) => (rank.get(a.id) ?? Infinity) - (rank.get(b.id) ?? Infinity) ||
        a.display_name.localeCompare(b.display_name));
      images.disconnect();
      $('#vehicles').replaceChildren(...list.map(v => tile(v, history)));
      if (!list.length) $('#vehicles').textContent = 'No ' + menu.value + ' vehicles on file.';
    } finally {
      menu.disabled = false;
    }
  };
  menu.onchange = () => display().catch(error => report(error));
  await display();
});
