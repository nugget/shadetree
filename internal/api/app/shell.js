import {discover, options} from './session.js';

export const $ = selector => document.querySelector(selector);
const status = $('#status');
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
  $('main').replaceChildren();
  $('#person').textContent = $('#role').textContent = '';
  $('#identity').hidden = $('nav').hidden = true;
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
  $('#logout').disabled = true;
  try {
    await request('auth/logout', {method: 'POST'});
    lock('Signed out.');
    location.replace('/');
  } catch {
    report(new Notice('Could not confirm sign-out. Try again before leaving this browser.'));
    $('#logout').disabled = false;
  }
}

function appearance(preferences) {
  const menu = $('#appearance');
  function apply(value) {
    menu.value = value;
    document.documentElement.style.colorScheme = value === 'system' ? 'light dark' : value;
  }
  apply(preferences.data.appearance);
  menu.onchange = async () => {
    menu.disabled = true;
    try {
      await request('me/preferences', {
        method: 'PATCH', version: preferences.version, value: {appearance: menu.value}
      });
      preferences = await read('me/preferences');
      apply(preferences.data.appearance);
    } catch (error) {
      apply(preferences.data.appearance);
      report(error);
    } finally {
      menu.disabled = false;
    }
  };
}

export async function start(show, admin = false) {
  try {
    const session = await discover();
    if (!session) {
      if (location.pathname !== '/') return location.replace('/');
      await import('/api/v1/auth/auth.js');
      return;
    }
    sessionID = session.session_id;
    const {data: user} = await read('me');
    role = user.role;
    $('#role').textContent = {viewer: 'Viewer', member: 'Member', admin: 'Administrator'}[user.role];
    $('#logout').onclick = signOut;
    $('#identity').hidden = $('nav').hidden = false;
    for (const link of document.querySelectorAll('nav a')) {
      if (user.role === 'admin') link.hidden = false;
      if (link.pathname === location.pathname || (link.pathname === '/' && location.pathname.startsWith('/app/vehicle/'))) {
        link.setAttribute('aria-current', 'page');
      }
    }
    status.textContent = '';
    const [preferences, directory] = await Promise.all([read('me/preferences'), read('technicians')]);
    $('#person').textContent = directory.data.entries.find(entry => entry.id === user.id)?.name;
    appearance(preferences);
    if (admin && user.role !== 'admin') throw new Notice('Only administrators can open this page.');
    await show(user, preferences.data);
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
