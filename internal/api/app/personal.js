import {count, dateTimeSummary} from './format.js';
import {runSave} from './forms.js';
import {$, applyPreferences, Notice, read, request, setStatus} from './shell.js';
import {startWithPicker} from './vehicles.js';

export function accessSummary(browsers, keys) {
  const summary = $('#access-summary');
  if (!summary) return;
  summary.textContent = count(browsers, 'browser') + ' · ' + count(keys, 'passkey');
}

async function access() {
  const [browsers, keys] = await Promise.all([read('me/sessions'), read('me/passkeys')]);
  const sessions = browsers.data.sessions;
  const passkeys = keys.data.passkeys;
  accessSummary(sessions.length, passkeys.length);
  return {sessions, passkeys};
}

function summarize(data) {
  const label = value => value[0].toUpperCase() + value.slice(1);
  $('#theme-summary').textContent = label(data.appearance);
  $('#date-time-summary').textContent = dateTimeSummary(data);
  $('#units-summary').textContent = 'Distance · ' + (data.distance_unit || 'Automatic');
  $('#order-summary').textContent = label(data.vehicle_sort);
}

export function startPersonal(show) {
  startWithPicker(async (user, preferences, header) => {
    for (const name of document.querySelectorAll('[data-person]')) name.textContent = $('#person').textContent;
    for (const role of document.querySelectorAll('[data-role]')) role.textContent = $('#role').textContent;
    summarize(preferences.data);
    if ($('#browsers')) return show(user, preferences, await access());
    access().catch(() => {
      // Counts are optional outside Security. Leave the descriptive label in place.
    });
    return show(user, preferences, header);
  });
}

// PATCH returns no body. Read back the effective settings and their shared
// version together before allowing the next change on this page.
export async function savePreferences(version, value) {
  await request('me/preferences', {method: 'PATCH', version, value});
  const preferences = await read('me/preferences');
  applyPreferences(preferences.data);
  summarize(preferences.data);
  return preferences;
}

// Keep the same preferences object as the header so the next capture
// on this page uses the choice confirmed by the server.
export function preferenceChoice(selector, message, preview) {
  startPersonal((user, preferences) => {
    const menu = $(selector);
    const status = $(selector + '-status');
    function render() {
      for (const input of menu.querySelectorAll('input, select')) {
        const value = preferences.data[input.name] ?? '';
        if (input.type === 'radio') input.checked = input.value === value;
        else input.value = value;
      }
      preview?.();
    }
    render();
    menu.onchange = event => runSave(menu, status, async () => {
      const {name, value} = event.target;
      try {
        const saved = await savePreferences(preferences.version, {[name]: value || null});
        preferences.version = saved.version;
        for (const key of Object.keys(preferences.data)) {
          if (!Object.hasOwn(saved.data, key)) delete preferences.data[key];
        }
        Object.assign(preferences.data, saved.data);
        if ((saved.data[name] ?? '') !== value) throw new Notice('This setting changed elsewhere. Review the current choice.');
        setStatus(status, message);
      } finally {
        render();
      }
    }, event.target);
  });
}
