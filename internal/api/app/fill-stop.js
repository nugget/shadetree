import {$, element} from './shell.js';
import {describeFill} from './fuel.js';
import {deselect, observations} from './fill-photos.js';
import {neighbors, positionMap} from './fill-map.js';

export function now() {
  const date = new Date();
  const offset = -date.getTimezoneOffset();
  const pad = n => String(n).padStart(2, '0');
  const suffix = (offset < 0 ? '-' : '+') + pad(Math.floor(Math.abs(offset) / 60)) + ':' + pad(Math.abs(offset) % 60);
  const local = new Date(+date + offset * 60000).toISOString();
  const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
  return {filled_on: local.slice(0, 10), filled_at: local.slice(0, 19) + suffix, time_zone: zone || suffix};
}

function setupTime(draft, changed) {
  const dialog = $('#edit-time');
  const form = dialog.querySelector('form');
  const {day, clock, offset} = form.elements;
  const display = $('#when time');
  const formatter = options => new Intl.DateTimeFormat(undefined, {...options, timeZone: 'UTC'});
  const dayFormat = formatter({dateStyle: 'medium'});
  const timeFormat = formatter({timeStyle: 'short'});
  let original;
  function apply(value) {
    deselect(draft, 'date');
    draft.when = value;
    dialog.close();
    changed();
  }
  function sync() {
    const zone = original.time_zone;
    const source = $('#time-source');
    source.hidden = !zone || /^[+-]/.test(zone) || day.value !== original.filled_on || offset.value !== original.filled_at?.slice(-6);
    source.textContent = source.hidden ? '' : 'Device time zone · ' + zone;
    offset.required = !!clock.value;
    offset.disabled = !clock.value;
    offset.setCustomValidity(clock.value && offset.value === '-00:00' ? 'Use a known UTC offset.' : '');
  }
  $('#when').onclick = () => {
    original = observations(draft);
    day.value = original.filled_on;
    clock.value = original.filled_at?.slice(11, 16) || '';
    offset.value = original.filled_at?.slice(-6) || '';
    sync();
    dialog.showModal();
  };
  // Changing the day is often a transcription. Never carry today's
  // clock and daylight saving offset onto an earlier receipt by accident.
  day.onchange = () => {
    clock.value = offset.value = '';
    sync();
  };
  clock.oninput = offset.oninput = sync;
  $('#cancel-time').onclick = () => dialog.close();
  $('#now').onclick = () => apply(now());
  form.onsubmit = event => {
    event.preventDefault();
    if (day.value === original.filled_on && clock.value === (original.filled_at?.slice(11, 16) || '') &&
        offset.value === (original.filled_at?.slice(-6) || '')) return dialog.close();
    const value = {filled_on: day.value};
    if (clock.value) {
      value.filled_at = day.value + 'T' + clock.value.slice(0, 5) + ':00' + offset.value;
      value.time_zone = offset.value;
    }
    apply(value);
  };
  return ({filled_on, filled_at, time_zone}) => {
    // Render the source's wall clock even if the browser is elsewhere.
    display.dateTime = filled_at || filled_on;
    display.textContent = dayFormat.format(new Date(filled_on)) + (filled_at ?
      ' · ' + timeFormat.format(new Date(filled_at.slice(0, 19) + 'Z')) : '');
    display.title = !filled_at ? 'Date only' : /^[+-]/.test(time_zone) ? 'UTC' + time_zone : time_zone;
  };
}

function details(fields, recent, changed) {
  const {station, fuel_grade, temperature, temp_unit} = fields;
  const toggles = [...document.querySelectorAll('.edit-detail')];
  function toggle(button, open) {
    const box = document.getElementById(button.getAttribute('aria-controls'));
    button.setAttribute('aria-expanded', String(open));
    box.hidden = !open;
    if (open) box.querySelector('input').focus();
  }
  for (const button of toggles) {
    button.onclick = () => toggle(button, button.getAttribute('aria-expanded') !== 'true');
    const input = document.getElementById(button.getAttribute('aria-controls')).querySelector('input');
    input.onkeydown = event => {
      if (event.key !== 'Enter' || event.isComposing) return;
      event.preventDefault();
      if (!input.reportValidity()) return;
      toggle(button, false);
      button.focus();
    };
  }
  function choose(input, value) {
    input.value = value;
    const button = input.closest('.stop-details > div').querySelector('.edit-detail');
    toggle(button, false);
    changed();
    button.focus({preventScroll: true});
  }
  function choices(input, list) {
    list.replaceChildren();
    const items = [...new Set(recent.map(fill => fill[input.name]).filter(Boolean))].slice(0, 4);
    for (const value of items) {
      const button = element('button', value);
      button.type = 'button';
      button.onclick = () => choose(input, value);
      list.append(button);
    }
    list.hidden = !items.length;
    return items[0];
  }
  let count, grade;

  function hint(input, button, display, value) {
    button.hidden = !!input.value || !value;
    display.textContent = input.value || (button.hidden ? 'Add' : '');
    button.textContent = value ? '+ ' + value : '';
    button.onclick = () => choose(input, value);
  }
  return {
    select: value => choose(station, value),
    update(nearest, data) {
      if (count !== recent.length) {
        count = recent.length;
        grade = choices(fuel_grade, $('#grades'));
        choices(station, $('#recent-stations'));
      }
      hint(station, $('#station-hint'), $('#station-value'), nearest?.fill.station);
      hint(fuel_grade, $('#grade-hint'), $('#grade-value'), grade);
      const fromPhoto = data.temperature_c != null;
      const value = fromPhoto ? data.temperature_c : temperature.value;
      $('#temp-value').textContent = value === '' ? 'Add' : value + ' °' + (fromPhoto ? 'C' : temp_unit.value);
    }
  };
}

function history(matches, select) {
  const box = $('.nearby');
  box.hidden = !matches.length;
  const list = $('#stations');
  list.replaceChildren();
  if (!matches.length) return;
  box.querySelector('summary').textContent = matches.length +
    (matches.length === 1 ? ' recent fillup' : ' recent fillups') + ' within 100 m';
  for (const {fill, distance} of matches) {
    const info = describeFill(fill);
    const item = element('div');
    if (fill.station) {
      const button = element('button', fill.station);
      button.type = 'button';
      button.onclick = () => {
        select(fill.station);
        box.open = false;
      };
      item.append(button);
    } else item.append(element('span', info.station || 'Unknown station'));
    item.append(element('small', info.day + ' · ' + distance + ' m'),
      element('small', [fill.fuel_grade, info.volume, info.unitPrice].filter(Boolean).join(' · ')));
    list.append(item);
  }
}

export function setupStop(fields, draft, recent, changed) {
  const time = setupTime(draft, changed);
  const detail = details(fields, recent, changed);
  const locate = $('#here');
  const use = $('#use-photo');
  let pending, failed, last, nearest;
  function setLocation(value) {
    pending = null;
    failed = false;
    deselect(draft, 'location');
    draft.location = value;
    changed();
  }
  const map = positionMap(recent, setLocation);
  $('#clear-fix').onclick = () => setLocation();
  locate.onclick = () => {
    if (pending) {
      pending = null;
      return update();
    }
    failed = false;
    const attempt = pending = {photo: selectedPhoto()};
    update();
    function done(position) {
      if (pending !== attempt || !locate.isConnected || draft.submission) return;
      pending = null;
      if (!position) {
        failed = attempt;
        return update();
      }
      const {latitude, longitude, accuracy} = position.coords;
      const fix = {latitude: +latitude.toFixed(6), longitude: +longitude.toFixed(6), location_source: 'device'};
      if (Number.isFinite(accuracy) && accuracy <= 999999.99) fix.location_accuracy_m = +accuracy.toFixed(2);
      setLocation(fix);
    }
    if (!navigator.geolocation) return done();
    navigator.geolocation.getCurrentPosition(done, () => done(), {enableHighAccuracy: true, maximumAge: 0, timeout: 12000});
  };

  const selectedPhoto = () => draft.photos.find(p => p.selected.includes('location'));
  function update() {
    const data = observations(draft);
    time(data);
    const fix = data.latitude != null;
    const photoFix = selectedPhoto();
    if (pending && photoFix !== pending.photo) pending = null;
    if (failed && photoFix !== failed.photo) failed = null;
    $('#fillup [type=submit]').disabled = !!pending || draft.photos.some(photo => !photo.data);
    $('#map').disabled = !!pending;
    $('#clear-fix').hidden = !fix;
    $('#no-fix').toggleAttribute('hidden', fix);
    $('#here span').textContent = pending ? 'Cancel GPS' : fix ? 'Update GPS' : 'Use GPS';
    const photo = draft.photos.find(p => p.data?.location);
    use.hidden = fix || !photo;
    if (!use.hidden) {
      use.textContent = 'Use GPS from photo ' + (draft.photos.indexOf(photo) + 1);
      use.onclick = () => {
        failed = false;
        photo.selected.push('location');
        changed();
      };
    }
    const key = [recent.length, data.latitude, data.longitude, data.location_accuracy_m, data.location_source, !!pending, !!failed].join();
    if (last !== key) {
      last = key;
      map(fix ? data : null);
      const matches = neighbors(recent, data);
      history(matches, detail.select);
      nearest = matches.filter(m => m.fill.station).sort((a, b) => a.distance - b.distance)[0];
      const source = {device: 'Device', photo: 'Photo', manual: 'Manual pin'}[data.location_source];
      const accuracy = data.location_accuracy_m != null ? ' ±' + data.location_accuracy_m + ' m' : '';
      $('#position').textContent = pending ? 'Finding your location…' : !fix ? 'No location yet' :
        nearest ? nearest.distance + ' m from ' + nearest.fill.station : 'Location set';
      $('#accuracy').textContent = failed ? (fix ? 'GPS unavailable. Kept prior location.' : 'GPS unavailable. Try a photo.') :
        fix ? source + accuracy + ' · ' + data.latitude + ', ' + data.longitude : 'GPS or photo';
    }
    detail.update(nearest, data);
  }
  return {update, close: () => map(null)};
}
