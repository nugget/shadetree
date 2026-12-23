'use strict';

const link = location.hash.slice(1);
history.replaceState(null, '', location.pathname);
// A second link in this tab can be a same-document navigation. Start a
// fresh ceremony with the new fragment and discard any in-flight prompts.
window.addEventListener('hashchange', () => {
  if (location.hash) location.reload();
});

const form = document.querySelector('form');
const button = form.querySelector('button');
const statusLine = document.querySelector('[role=status]');
const heading = document.querySelector('h1');
const key = document.querySelector('#key input');
const operation = link ? 'enroll' : 'login';
const logout = document.querySelector('#logout');
// With the page's no-referrer policy, WebKit sends Origin: null on same-origin
// POSTs. Send only the origin so the server can verify each write.
const postOptions = {method: 'POST', mode: 'same-origin', redirect: 'error', referrerPolicy: 'strict-origin'};
let sessionID;

function signedIn(session) {
  sessionID = session.session_id;
  form.hidden = true;
  heading.textContent = 'Signed in';
  statusLine.textContent = 'Sign out before handing over this browser.';
  logout.hidden = false;
}

async function currentSession() {
  const response = await fetch('./session', {
    headers: {'X-Shadetree-Session': 'current'}, redirect: 'error', mode: 'same-origin'
  });
  if (response.status === 401) return null;
  if (!response.ok) throw new Error('Session check failed');
  return response.json();
}

async function initialize() {
  if (!link) {
    const session = await currentSession();
    if (session) return signedIn(session);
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
      ...postOptions, headers: {'X-Shadetree-Session': sessionID}
    });
    if (response.status === 401) {
      const session = await currentSession();
      if (session) {
        signedIn(session);
        statusLine.textContent = 'This browser is still signed in. Click Sign out again to end the current session.';
        logout.disabled = false;
        return;
      }
    } else if (!response.ok) {
      throw new Error('Sign-out failed');
    }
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
    ...postOptions, headers, body: JSON.stringify(body)
  });
  if (!response.ok) throw new Error('Request failed');
  return response.json();
}

function readName(input, label) {
  const value = input.value.trim();
  if (value && [...value].length <= input.maxLength && !/[\p{Cc}\p{Cs}]/u.test(value)) return value;
  statusLine.textContent = `Enter a ${label} of 1 to ${input.maxLength} characters without control characters.`;
  input.focus();
  return '';
}

form.addEventListener('submit', async event => {
  event.preventDefault();
  // A provider can save a new passkey before we send the finish request.
  const keyName = link && readName(key, 'passkey name');
  if (link && !keyName) return;
  const name = readName(document.querySelector('#device'), 'browser name');
  if (!name) return;
  const device = {name, personal: document.querySelector('#personal').checked};
  button.disabled = true;
  statusLine.textContent = 'Follow the prompts from your passkey provider.';
  try {
    const options = await post('begin');
    const credential = link
      ? await navigator.credentials.create({publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options.publicKey)})
      : await navigator.credentials.get({publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey)});
    const body = {device, credential: credential.toJSON()};
    if (link) body.name = keyName;
    signedIn(await post('finish', body));
  } catch {
    statusLine.textContent = link
      ? 'Registration did not complete. Try again or ask your administrator for a new link.'
      : 'Sign-in did not complete. Try again with a registered passkey.';
  } finally {
    button.disabled = false;
  }
});
