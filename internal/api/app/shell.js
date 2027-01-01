import {applyDateTime, roles} from './format.js';
import {discover, options} from './session.js';

export const $ = selector => document.querySelector(selector);
// Leave modified clicks and alternate mouse buttons to the browser.
export const plainClick = event => !event.defaultPrevented && !event.button &&
  !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey;

const status = $('#status');
const publicTitle = document.title;
const lifetime = new AbortController();
export const pageSignal = lifetime.signal;
let sessionID;
let role;
let pageError;

export function element(name, text, className) {
  const node = document.createElement(name);
  if (text != null) node.textContent = text;
  if (className) node.className = className;
  return node;
}

export class Notice extends Error {}

export function setStatus(target, text = '', failed = false) {
  if (pageSignal.aborted) return;
  if (target === status) pageError = null;
  target.classList.toggle('error', failed);
  target.textContent = text;
}

export function report(error, target = status) {
  if (pageSignal.aborted) return;
  setStatus(target, error instanceof Notice ? error.message : 'Could not confirm the request. Check your connection and try again.', true);
  target.scrollIntoView({block: 'nearest'});
}

// Only the action that reported a page error may clear it on success.
// Rebuilt rows need a stable key for the operation and its record.
export function pageAction(action, key = () => action) {
  return async (...args) => {
    const owner = key(...args);
    try {
      await action(...args);
      if (pageError === owner) setStatus(status);
    } catch (error) {
      report(error);
      pageError = owner;
    }
  };
}

// A section owns its loading and retry state. A refresh after a write
// supersedes any earlier read, including a failed request for an older page.
// Render returns the focus destination for a successful keyboard retry.
export function sectionLoader(status, label, fetchData, render, unavailable) {
  const feedback = element('div', null, 'actions');
  const retry = element('button', 'Retry');
  retry.type = 'button';
  retry.setAttribute('aria-label', 'Retry ' + label);
  retry.hidden = true;
  status.replaceWith(feedback);
  feedback.append(status, retry);
  feedback.hidden = true;
  let current;
  return async function load(...args) {
    if (pageSignal.aborted) return;
    const attempt = current = {};
    feedback.hidden = false;
    // Hiding or disabling the button would drop focus on another failure.
    retry.onclick = null;
    retry.setAttribute('aria-disabled', 'true');
    setStatus(status, 'Checking ' + label + '…');
    try {
      const result = await fetchData(...args);
      if (attempt !== current || pageSignal.aborted) return;
      const destination = render(result, ...args);
      setStatus(status);
      if (document.activeElement === retry) destination.focus();
      retry.hidden = true;
      feedback.hidden = true;
    } catch (error) {
      if (attempt !== current || pageSignal.aborted) return;
      setStatus(status, error instanceof Notice ? error.message : 'Could not check ' + label + '.', true);
      retry.onclick = () => load(...args);
      retry.removeAttribute('aria-disabled');
      retry.hidden = false;
      unavailable?.(retry);
    }
  };
}

function lock(message) {
  if (lifetime.signal.aborted) return;
  lifetime.abort();
  document.querySelector(':popover-open')?.hidePopover();
  $('main').replaceChildren();
  document.title = publicTitle;
  for (const group of [$('#workspace'), $('#capture'), $('#lamp-format'), $('#identity')]) {
    group.replaceChildren();
    group.hidden = true;
  }
  status.classList.remove('error');
  status.textContent = message;
  $('#continue').hidden = false;
}

// Pin all reads and writes to the session discovered on this page. Never
// discover a replacement and repeat an operation after a session change.
export async function request(path, {method = 'GET', value, body, version, key} = {}) {
  const guest = role === 'guest';
  if (guest && method !== 'GET') throw new Notice('Sign in to make changes.');
  const headers = guest ? {} : {'X-Shadetree-Session': sessionID};
  if (version) headers['If-Match'] = version;
  if (key) headers['Idempotency-Key'] = key;
  if (value !== undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(value);
  }
  const response = await fetch('/api/v1/' + path, {
    ...options, credentials: guest ? 'omit' : 'same-origin', method, headers, body, signal: lifetime.signal
  });
  if (response.ok) return response;
  switch (response.status) {
    case 401:
      // Recovery additionally requires recent passkey verification.
      if (path.endsWith('/recover')) {
        await request('me');
        throw new Notice('Sign out and sign in with your passkey again, then issue recovery within five minutes.');
      }
      lock('This session ended or changed. Check sign-in to continue.');
      break;
    case 403:
      lock('Access denied. Check your current account and permissions.');
      break;
    case 404: throw new Notice('This item is no longer available. Reload to see the latest records.');
    case 409: throw new Notice(path.startsWith('admin/users') ?
      'That name may be taken or the account has changed. Review the account before trying again.' :
      'This conflicts with a saved record. Check the latest records before trying again.');
    case 412: throw new Notice('This item changed. Reload and review the latest version before saving.');
    case 413: throw new Notice('The file is too large.');
    case 422: throw new Notice((await response.json()).detail || 'Check the fields and try again.');
  }
  throw new Error('Request failed');
}

export async function read(path) {
  const response = await request(path);
  return {data: await response.json(), version: response.headers.get('ETag')};
}

// Keep the same receipt key when retrying an uncertain create.
export function creator(path, version) {
  let last, key;
  return async value => {
    const body = JSON.stringify(value);
    if (last !== body) {
      key = crypto.randomUUID();
      last = body;
    }
    const response = await request(path, {method: 'POST', key, value, version});
    return (await response.json()).id;
  };
}

async function signOut() {
  const button = $('#logout');
  button.disabled = true;
  $('#user-menu').hidePopover();
  try {
    await request('auth/logout', {method: 'POST'});
    lock('Signed out.');
    location.replace('/');
  } catch {
    report(new Notice('Could not confirm sign-out. Try again before leaving this browser.'));
    button.disabled = false;
  }
}

export function applyAppearance(value) {
  document.documentElement.style.colorScheme = value === 'system' ? 'light dark' : value;
}

export function applyPreferences(data) {
  applyAppearance(data.appearance);
  applyDateTime(data);
}

// An explicit choice applies at every width. Only the default follows the
// viewport, so rotating a phone never changes the saved preference.
function labelControl() {
  const key = 'shadetree.lamps.compact';
  const phone = matchMedia('(max-width: 36rem)');
  const button = $('#lamp-format');
  let choice;
  function apply() {
    const compact = choice ?? phone.matches;
    document.documentElement.classList.toggle('compact-controls', compact);
    button.setAttribute('aria-pressed', String(!compact));
    button.title = compact ? 'Show labels' : 'Hide labels';
    document.dispatchEvent(new Event('labelchange'));
  }
  function restore() {
    try {
      const saved = localStorage.getItem(key);
      choice = saved === 'true' || saved === 'false' ? saved === 'true' : undefined;
    } catch {
      // Keep the page's own choice if the browser blocks storage.
    }
    apply();
  }
  button.addEventListener('click', () => {
    choice = !(choice ?? phone.matches);
    apply();
    try {
      localStorage.setItem(key, String(choice));
    } catch {
      // The choice still applies for this page.
    }
  }, {signal: pageSignal});
  phone.addEventListener('change', apply, {signal: pageSignal});
  window.addEventListener('storage', event => {
    if (event.key === key || event.key === null) restore();
  }, {signal: pageSignal});
  restore();
  button.hidden = false;
}

export function setPerson(name) {
  if (lifetime.signal.aborted) return;
  $('#person').textContent = name;
  for (const avatar of document.querySelectorAll('[data-self-avatar]')) {
    if (!avatar.querySelector('img')) avatar.textContent = [...name.trim()][0]?.toLocaleUpperCase() || '?';
  }
}

// Decode every copy before revoking the private URL. A late response
// cannot restore an image after the session has been locked.
export async function displayImage(response, targets, alt = '', current = () => true) {
  const url = URL.createObjectURL(await response.blob());
  try {
    await Promise.all([...targets].map(async target => {
      const img = new Image();
      img.alt = alt;
      img.src = url;
      await img.decode();
      if (!lifetime.signal.aborted && target.isConnected && current()) target.replaceChildren(img);
    }));
  } finally {
    URL.revokeObjectURL(url);
  }
}

export const picturePath = id => 'users/' + id + '/picture';

// An administrator can save their own picture while the header is still loading.
let latestPicture;
export async function refreshPicture(id) {
  const load = latestPicture = {};
  const response = await request(picturePath(id));
  const present = response.status === 200;
  const targets = document.querySelectorAll('[data-self-avatar]');
  if (present) {
    await displayImage(response, targets, '', () => latestPicture === load);
  } else if (!lifetime.signal.aborted && latestPicture === load) {
    for (const target of targets) target.replaceChildren();
    setPerson($('#person').textContent);
  }
  return {present, version: response.headers.get('ETag')};
}

// Prefer this tab's context. A new tab can use the last vehicle for the
// same account on this device. An empty value explicitly selects the fleet.
export function rememberContext(user, id) {
  const key = 'shadetree.context.' + user.id;
  try {
    sessionStorage.setItem(key, id);
    localStorage.setItem(key, id);
  } catch {
    // Navigation still works when browser storage is disabled.
  }
}

export function rememberedContext(user) {
  const key = 'shadetree.context.' + user.id;
  try {
    return sessionStorage.getItem(key) ?? localStorage.getItem(key);
  } catch {
    return '';
  }
}

function navigation(user) {
  labelControl();
  if (location.pathname === '/') rememberContext(user, '');
  const settings = $('#settings-navigation');
  if (!settings) return;
  const section = [...document.querySelectorAll('.sections a')].find(a => a.pathname === location.pathname);
  if (section) {
    section.setAttribute('aria-current', 'page');
    document.title = section.querySelector('strong').textContent + ' · ' + publicTitle;
  } else {
    settings.classList.add('index');
    const narrow = matchMedia('(max-width: 42rem)');
    const first = $('.sections a');
    const update = () => {
      if (narrow.matches) first.removeAttribute('aria-current');
      else first.setAttribute('aria-current', 'page');
    };
    update();
    narrow.addEventListener('change', update, {signal: lifetime.signal});
  }
}

export const canReadAbout = role => role === 'member' || role === 'admin';

export const canEdit = role => role === 'member' || role === 'admin';

async function showGuest(show) {
  role = 'guest';
  const login = element('button', 'Sign in', 'menu-trigger');
  login.id = 'guest-signin';
  login.onclick = () => {
    history.replaceState(null, '', location.pathname + '#signin');
    location.reload();
  };
  $('#identity').replaceChildren(login);
  $('#workspace').hidden = $('#identity').hidden = false;
  status.textContent = '';
  const user = {id: 'guest', role};
  navigation(user);
  const directory = await read('technicians');
  if (pageSignal.aborted) return;
  await show(user, {data: {appearance: 'system', vehicle_sort: 'name'}}, directory.data.entries);
  if (!pageSignal.aborted) $('main').hidden = false;
}

export async function start(show, admin = false) {
  try {
    const session = await discover();
    if (!session) {
      if ($('[data-guest-page]') && location.hash !== '#signin') {
        await showGuest(show);
        return;
      }
      await import('/api/v1/auth/auth.js');
      return;
    }
    sessionID = session.session_id;
    const {data: user} = await read('me');
    role = user.role;
    $('#role').textContent = roles[user.role];
    $('#logout').onclick = signOut;
    $('#site-link').hidden = role !== 'admin';
    $('#about-link').hidden = !canReadAbout(role);
    $('#workspace').hidden = $('#identity').hidden = false;
    navigation(user);
    status.textContent = '';
    const [preferences, directory] = await Promise.all([read('me/preferences'), read('technicians')]);
    if (lifetime.signal.aborted) return;
    setPerson(directory.data.entries.find(entry => entry.id === user.id)?.name || 'User');
    // The editor loads the picture and its write version together, even
    // when the account has no picture yet.
    if (user.picture_url && !$('#profile-picture')) {
      refreshPicture(user.id).catch(() => {
        // The initial keeps the profile menu usable if the picture is unavailable.
      });
    }
    applyPreferences(preferences.data);
    if (admin && user.role !== 'admin') throw new Notice('Only administrators can open this page.');
    await show(user, preferences, directory.data.entries);
    if (!lifetime.signal.aborted) $('main').hidden = false;
  } catch (error) {
    report(error);
  }
}

window.addEventListener('pagehide', () => {
  if (sessionID || role === 'guest') lock('Checking session…');
});
window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload();
});
// A transport failure on wake says nothing about the account. Leave the
// current form, focus and scroll position alone. Auth rejections still lock
// in request(), and a changed role invalidates the page even on reconnect.
async function checkSession() {
  if (document.visibilityState !== 'visible' || !role || role === 'guest' || pageSignal.aborted) return;
  let account;
  try {
    account = await read('me');
  } catch {
    // Try again on reconnect or the next wake. Never replay a write.
    return;
  }
  if (account.data.role !== role) lock('Your permissions changed. Check sign-in to continue.');
}
document.addEventListener('visibilitychange', checkSession);
window.addEventListener('online', checkSession);
