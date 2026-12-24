import {discover, options} from './session.js';

export const $ = selector => document.querySelector(selector);
const status = $('#status');
const publicTitle = document.title;
const lifetime = new AbortController();
let sessionID;
let role;

export function element(name, text, className) {
  const node = document.createElement(name);
  if (text != null) node.textContent = text;
  if (className) node.className = className;
  return node;
}

export class Notice extends Error {}

export function report(error, target = status) {
  if (lifetime.signal.aborted) return;
  target.textContent = error instanceof Notice ? error.message : 'Could not confirm the request. Check your connection and try again.';
  target.classList.add('error');
  target.scrollIntoView({block: 'nearest'});
}

function lock(message) {
  if (lifetime.signal.aborted) return;
  lifetime.abort();
  document.querySelector(':popover-open')?.hidePopover();
  $('main').replaceChildren();
  document.title = publicTitle;
  for (const group of [$('#workspace'), $('#identity')]) {
    group.replaceChildren();
    group.hidden = true;
  }
  status.textContent = message;
  $('#continue').hidden = false;
}

// Pin all reads and writes to the session discovered on this page. Never
// discover a replacement and repeat an operation after a session change.
export async function request(path, {method = 'GET', value, body, version, key} = {}) {
  const headers = {'X-Shadetree-Session': sessionID};
  if (version) headers['If-Match'] = version;
  if (key) headers['Idempotency-Key'] = key;
  if (value !== undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(value);
  }
  const response = await fetch('/api/v1/' + path, {...options, method, headers, body, signal: lifetime.signal});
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
export function creator(path) {
  let last, key;
  return async value => {
    const body = JSON.stringify(value);
    if (last !== body) {
      key = crypto.randomUUID();
      last = body;
    }
    const response = await request(path, {method: 'POST', key, value});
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

export function setPerson(name) {
  if (lifetime.signal.aborted) return;
  $('#person').textContent = name;
  for (const avatar of document.querySelectorAll('.avatar')) {
    if (!avatar.querySelector('img')) avatar.textContent = [...name.trim()][0]?.toLocaleUpperCase() || '?';
  }
}

// Decode every copy before revoking the private URL. A late response
// cannot restore an image after the session has been locked.
export async function displayImage(response, targets) {
  const url = URL.createObjectURL(await response.blob());
  try {
    await Promise.all([...targets].map(async target => {
      const img = new Image();
      img.alt = '';
      img.src = url;
      await img.decode();
      if (!lifetime.signal.aborted && target.isConnected) target.replaceChildren(img);
    }));
  } finally {
    URL.revokeObjectURL(url);
  }
}

export async function refreshPicture() {
  const response = await request('me/picture');
  const present = response.status === 200;
  if (present) {
    await displayImage(response, document.querySelectorAll('.avatar'));
  } else if (!lifetime.signal.aborted) {
    for (const img of document.querySelectorAll('.avatar img')) img.remove();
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

async function returnLink(user) {
  const back = $('#return');
  back.hidden = false;
  const key = 'shadetree.context.' + user.id;
  let id;
  try {
    id = sessionStorage.getItem(key) ?? localStorage.getItem(key);
  } catch {
    return;
  }
  if (!/^[a-f0-9-]{36}$/.test(id)) return;
  try {
    const {data} = await read('vehicles/' + id);
    back.href = '/app/vehicle/' + id;
    back.querySelector('.mark').hidden = true;
    back.querySelector('span').textContent = data.display_name;
  } catch {
    // Leave the fleet link intact if the previous vehicle is unavailable.
  }
}

function navigation(user) {
  if (location.pathname === '/') rememberContext(user, '');
  const settings = $('.settings');
  if (!settings) return;
  returnLink(user);
  const section = [...document.querySelectorAll('.sections a')].find(a => a.pathname === location.pathname);
  if (section) {
    section.setAttribute('aria-current', 'page');
    document.title = (section.getAttribute('aria-label') || section.textContent.trim()) + ' · ' + publicTitle;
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

export async function start(show, admin = false) {
  try {
    const session = await discover();
    if (!session) {
      await import('/api/v1/auth/auth.js');
      return;
    }
    sessionID = session.session_id;
    const {data: user} = await read('me');
    role = user.role;
    $('#role').textContent = {viewer: 'Viewer', member: 'Member', admin: 'Administrator'}[user.role];
    $('#logout').onclick = signOut;
    $('#site-link').hidden = role !== 'admin';
    $('#workspace').hidden = $('#identity').hidden = false;
    navigation(user);
    status.textContent = '';
    const [preferences, directory] = await Promise.all([read('me/preferences'), read('technicians')]);
    if (lifetime.signal.aborted) return;
    setPerson(directory.data.entries.find(entry => entry.id === user.id)?.name || 'User');
    // The editor loads the picture and its write version together, even
    // when the account has no picture yet.
    if (user.picture_url && !$('#profile-picture')) {
      refreshPicture().catch(() => {
        // The initial keeps the profile menu usable if the picture is unavailable.
      });
    }
    applyAppearance(preferences.data.appearance);
    if (admin && user.role !== 'admin') throw new Notice('Only administrators can open this page.');
    await show(user, preferences);
    if (!lifetime.signal.aborted) $('main').hidden = false;
  } catch (error) {
    report(error);
  }
}

window.addEventListener('pagehide', () => {
  if (sessionID) lock('Checking session…');
});
window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload();
});
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible' && role && !lifetime.signal.aborted) {
    read('me').then(({data}) => {
      if (data.role !== role) lock('Your permissions changed. Check sign-in to continue.');
    }).catch(error => report(error));
  }
});
