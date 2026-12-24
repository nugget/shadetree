import {$, applyAppearance, read, request} from './shell.js';
import {startWithPicker} from './vehicles.js';

export function accessSummary(browsers, keys) {
  const summary = $('#access-summary');
  if (!summary) return;
  const count = (n, label) => n + ' ' + label + (n === 1 ? '' : 's');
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
  summarize(preferences.data);
  applyAppearance(preferences.data.appearance);
  return preferences;
}
