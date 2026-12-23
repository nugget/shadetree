'use strict';

const link = location.hash.slice(1);
history.replaceState(null, '', location.pathname);
const form = document.querySelector('form');
const button = form.querySelector('button');
const statusLine = document.querySelector('[role=status]');
const heading = document.querySelector('h1');
const key = document.querySelector('#key input');
const operation = link ? 'enroll' : 'login';
const logout = document.querySelector('#logout');
let sessionID;

function signedIn(session) {
  sessionID = session.session_id;
  form.hidden = true;
  heading.textContent = 'Signed in';
  statusLine.textContent = 'Sign out before handing over this browser.';
  logout.hidden = false;
}

async function initialize() {
  if (!link) {
    const response = await fetch('./session', {
      headers: {'X-Shadetree-Session': 'current'}, redirect: 'error', mode: 'same-origin'
    });
    if (response.ok) return signedIn(await response.json());
    if (response.status !== 401) throw new Error('Session check failed');
  }
  if (!window.PublicKeyCredential?.parseCreationOptionsFromJSON ||
      !PublicKeyCredential.parseRequestOptionsFromJSON || !PublicKeyCredential.prototype.toJSON) {
    statusLine.textContent = 'Use a current browser with passkey support over HTTPS.';
    return;
  }
  if (link) {
    heading.textContent = 'Register a passkey';
    button.textContent = 'Create passkey';
    document.querySelector('#key').hidden = false;
    key.required = true;
    statusLine.textContent = 'If this is a recovery link, creating a passkey replaces your previous passkeys and signs out every browser.';
  }
  form.hidden = false;
}

initialize().catch(() => {
  statusLine.textContent = 'Could not check this browser’s session. Reload to try again.';
});

logout.addEventListener('click', async () => {
  logout.disabled = true;
  try {
    const response = await fetch('./logout', {
      method: 'POST', headers: {'X-Shadetree-Session': sessionID}, redirect: 'error', mode: 'same-origin'
    });
    if (!response.ok && response.status !== 401) throw new Error('Sign-out failed');
    location.replace(location.pathname);
  } catch {
    statusLine.textContent = 'Could not confirm sign-out. Try again before leaving this browser.';
    logout.disabled = false;
  }
});

async function post(step, body) {
  const headers = {};
  if (body) headers['Content-Type'] = 'application/json';
  if (step === 'begin' && link) headers['X-Shadetree-Provision'] = link;
  const response = await fetch('./' + operation + '/' + step, {
    method: 'POST', headers, body: JSON.stringify(body), redirect: 'error', mode: 'same-origin'
  });
  if (!response.ok) throw new Error('Request failed');
  return response.json();
}

form.addEventListener('submit', async event => {
  event.preventDefault();
  button.disabled = true;
  statusLine.textContent = 'Follow the prompts from your passkey provider.';
  try {
    const options = await post('begin');
    const credential = link
      ? await navigator.credentials.create({publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options.publicKey)})
      : await navigator.credentials.get({publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey)});
    const device = {name: document.querySelector('#device').value.trim(), personal: document.querySelector('#personal').checked};
    const body = {device, credential: credential.toJSON()};
    if (link) body.name = key.value.trim();
    signedIn(await post('finish', body));
  } catch {
    statusLine.textContent = link
      ? 'Registration did not complete. Try again or ask your administrator for a new link.'
      : 'Sign-in did not complete. Try again with a registered passkey.';
  } finally {
    button.disabled = false;
  }
});
