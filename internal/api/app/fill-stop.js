import {$, element} from './shell.js';

function now() {
  const date = new Date();
  const offset = -date.getTimezoneOffset();
  const pad = n => String(n).padStart(2, '0');
  const zone = (offset < 0 ? '-' : '+') + pad(Math.floor(Math.abs(offset) / 60)) + ':' + pad(Math.abs(offset) % 60);
  const local = new Date(+date + offset * 60000).toISOString();
  return {filled_on: local.slice(0, 10), filled_at: local.slice(0, 19) + zone, time_zone: zone};
}

export function captureStop(draft, refresh) {
  const date = now();
  const stop = {data: {date}, selected: []};
  draft.device = stop;
  if ($('[name=filled_on]').value === date.filled_on && !draft.photos.some(p => p.selected.includes('date'))) {
    stop.selected.push('date');
  }
  const locate = $('#here');
  locate.disabled = true;
  function done(position) {
    if (draft.device !== stop || !locate.isConnected || draft.submission) return;
    locate.disabled = false;
    if (position) {
      const {latitude, longitude, accuracy} = position.coords;
      const location = {latitude: +latitude.toFixed(6), longitude: +longitude.toFixed(6), location_source: 'device'};
      if (Number.isFinite(accuracy) && accuracy <= 999999.99) location.location_accuracy_m = +accuracy.toFixed(2);
      stop.data.location = location;
      // The user may have chosen a photo while the permission prompt was up.
      if (!draft.photos.some(p => p.selected.includes('location'))) stop.selected.push('location');
    }
    refresh();
  }
  refresh();
  if (!navigator.geolocation) return done();
  navigator.geolocation.getCurrentPosition(done, () => done(), {enableHighAccuracy: true, maximumAge: 0, timeout: 12000});
}

// A small-radius comparison needs only local distances. Keep both sides of
// the road as suggestions and never infer a station from a coarse position.
export function nearby(recent, position, changed) {
  const choices = $('#stations');
  choices.replaceChildren();
  choices.parentElement.hidden = true;
  if (position?.latitude == null || position.location_accuracy_m > 100) return;
  const scale = Math.cos(position.latitude * Math.PI / 180);
  const names = new Set();
  for (const fill of recent) {
    if (!fill.station || fill.latitude == null || fill.location_accuracy_m > 100) continue;
    const longitude = (fill.longitude - position.longitude + 540) % 360 - 180;
    const meters = 111200 * Math.hypot(fill.latitude - position.latitude, longitude * scale);
    if (meters <= 100) names.add(fill.station);
  }
  for (const name of names) {
    const choice = element('button', name);
    choice.type = 'button';
    choice.onclick = () => {
      $('.fill-options').open = true;
      $('[name=station]').value = name;
      changed();
      $('[name=station]').focus();
    };
    choices.append(choice);
  }
  choices.parentElement.hidden = !names.size;
}
