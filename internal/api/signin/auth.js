import {discover, options} from '/app/session.js';

// The home page already checked the session. Only the dedicated enrollment
// URL can carry an invitation or recovery secret.
const home = document.querySelector('#signin');
const link = home ? '' : location.hash.slice(1);
if (home) {
  document.title = document.querySelector('.brand strong').textContent + ' · Sign in';
  document.body.className = 'signin';
  document.body.replaceChildren(home.content);
} else {
  history.replaceState(null, '', location.pathname);
  // Opening another enrollment link in this tab can be a same-document navigation.
  window.addEventListener('hashchange', () => {
    if (location.hash) location.reload();
  });
}

const form = document.querySelector('form');
const button = form.querySelector('button');
const statusLine = document.querySelector('[role=status]');
const heading = document.querySelector('h1');
const key = document.querySelector('#key input');
const operation = link ? 'enroll' : 'login';
async function initialize() {
  if (!home && !link) {
    const session = await discover();
    if (session) return location.replace('/');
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

async function post(step, body) {
  const headers = {};
  if (body) headers['Content-Type'] = 'application/json';
  if (step === 'begin' && link) headers['X-Shadetree-Provision'] = link;
  const response = await fetch('/api/v1/auth/' + operation + '/' + step, {
    ...options, method: 'POST', headers, body: JSON.stringify(body)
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
    await post('finish', body);
    location.replace('/');
  } catch {
    statusLine.textContent = link
      ? 'Registration did not complete. Try again or ask your administrator for a new link.'
      : 'Sign-in did not complete. Try again with a registered passkey.';
  } finally {
    button.disabled = false;
  }
});
