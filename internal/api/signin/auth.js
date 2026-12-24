import {discover, options} from '/app/session.js';

// Workshop pages already checked the session. Only the dedicated enrollment
// URL can carry an invitation or recovery secret.
const signin = document.querySelector('#signin');
const link = signin ? '' : location.hash.slice(1);
// Remember only the path of an actual workshop page. Never carry a query,
// fragment or pending edit through sign-in.
const destination = signin && location.pathname.startsWith('/app/') ? location.pathname : '/';
if (signin) {
  history.replaceState(null, '', '/');
  document.title = document.querySelector('.brand strong').textContent + ' · Sign in';
  document.body.className = 'signin';
  document.body.replaceChildren(signin.content);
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
const operation = link ? 'enroll' : 'login';
async function initialize() {
  if (!signin && !link) {
    const session = await discover();
    if (session) return location.replace('/');
  }
  if (link) {
    button.textContent = 'Create passkey';
    document.querySelector('#recovery').hidden = false;
  } else {
    document.querySelector('#help').hidden = false;
  }
  if (!window.PublicKeyCredential?.parseCreationOptionsFromJSON ||
      !PublicKeyCredential.parseRequestOptionsFromJSON || !PublicKeyCredential.prototype.toJSON) {
    statusLine.textContent = 'Use a current browser with passkey support over HTTPS.';
    return;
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

// Use only coarse, recognizable labels. A phone or synced provider may
// supply a passkey for a completely different browser.
function browserName() {
  const ua = navigator.userAgent;
  let browser = 'Web browser';
  if (/Edg(e|A|iOS)?\//.test(ua)) browser = 'Edge';
  else if (/Firefox\/|FxiOS\//.test(ua)) browser = 'Firefox';
  else if (/OPR\//.test(ua)) browser = 'Opera';
  else if (/Chrome\/|CriOS\//.test(ua)) browser = 'Chrome';
  else if (/Version\/.*Safari\//.test(ua)) browser = 'Safari';

  if (/iPhone/.test(ua)) return browser + ' on iPhone';
  if (/iPad/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)) return browser + ' on iPad';
  if (/Macintosh/.test(ua)) return browser + ' on macOS';
  if (/Windows/.test(ua)) return browser + ' on Windows';
  if (/Android/.test(ua)) return browser + ' on Android';
  if (/CrOS/.test(ua)) return browser + ' on ChromeOS';
  if (/Linux/.test(ua)) return browser + ' on Linux';
  return browser;
}

form.addEventListener('submit', async event => {
  event.preventDefault();
  const device = {name: browserName(), personal: document.querySelector('#personal').checked};
  button.disabled = true;
  statusLine.textContent = 'Follow the prompts from your passkey provider.';
  try {
    const options = await post('begin');
    const credential = link
      ? await navigator.credentials.create({publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options.publicKey)})
      : await navigator.credentials.get({publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey)});
    const body = {device, credential: credential.toJSON()};
    if (link) body.name = 'Passkey · ' + new Date().toLocaleDateString('en', {dateStyle: 'medium'});
    await post('finish', body);
    location.replace(destination);
  } catch {
    statusLine.textContent = link
      ? 'Registration did not complete. Try again or ask your administrator for a new link.'
      : 'Sign-in did not complete. Try again with a registered passkey.';
  } finally {
    button.disabled = false;
  }
});
