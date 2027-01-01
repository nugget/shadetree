import {count, quantity} from './format.js';
import {$, element} from './shell.js';
import {describeFill} from './fuel.js';
import {deselect, observations} from './fill-photos.js';
import {neighbors} from './fill-distance.js';
import {positionMap} from './fill-map.js';
import {deviceTime, timestampChooser} from './timestamp.js';

function fillTime({day, at, zone}) {
  return at ? {filled_on: day, filled_at: at, time_zone: zone} : {filled_on: day};
}

export function now() {
  return fillTime(deviceTime());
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
      $('#temp-value').textContent = value === '' ? 'Add' : quantity(value, '°' + (fromPhoto ? 'C' : temp_unit.value));
    }
  };
}

function history(matches, select) {
  const box = $('.nearby');
  box.hidden = !matches.length;
  const list = $('#stations');
  list.replaceChildren();
  if (!matches.length) return;
  box.querySelector('summary').textContent = count(matches.length, 'recent fillup') + ' within 100 m';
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
    item.append(element('small', info.day + ' · ' + quantity(distance, 'm')),
      element('small', [fill.fuel_grade, info.volume, info.unitPrice].filter(Boolean).join(' · ')));
    list.append(item);
  }
}

export function setupStop(fields, draft, recent, changed) {
  const time = timestampChooser($('#when'), value => {
    deselect(draft, 'date');
    draft.when = fillTime(value);
    changed();
  });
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
    time.set({day: data.filled_on, at: data.filled_at, zone: data.time_zone});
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
      const accuracy = data.location_accuracy_m != null ? ' ±' + quantity(data.location_accuracy_m, 'm') : '';
      $('#position').textContent = pending ? 'Finding your location…' : !fix ? 'No location yet' :
        nearest ? quantity(nearest.distance, 'm') + ' from ' + nearest.fill.station : 'Location set';
      $('#accuracy').textContent = failed ? (fix ? 'GPS unavailable. Kept prior location.' : 'GPS unavailable. Try a photo.') :
        fix ? source + accuracy + ' · ' + data.latitude + ', ' + data.longitude : 'GPS or photo';
    }
    detail.update(nearest, data);
  }
  return {update, close: () => map(null)};
}
