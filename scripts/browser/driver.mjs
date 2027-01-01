// Exercise the embedded pages with Chromium's virtual authenticator. Use a
// private pipe, a disposable profile and only the test server's certificate.
import {spawn} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {once} from 'node:events';
import {setTimeout as delay} from 'node:timers/promises';

const axe = readFileSync(new URL('../../tools/_web/node_modules/axe-core/axe.min.js', import.meta.url), 'utf8');
export const failures = new Set();
export const desktop = {width: 2560, height: 1440, deviceScaleFactor: 2, mobile: false};
const invitation = readFileSync(0, 'utf8');
export const {origin} = new URL(invitation);
const browser = spawn(process.env.SHADETREE_TEST_CHROME, [
  '--headless', '--enable-unsafe-swiftshader', '--remote-debugging-pipe', '--no-first-run', '--disable-background-networking',
  '--no-proxy-server', '--host-resolver-rules=MAP garage.example 127.0.0.1, MAP * ~NOTFOUND',
  '--ignore-certificate-errors-spki-list=' + process.env.TEST_CERT,
  '--user-data-dir=' + process.env.TEST_PROFILE
], {stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe']});

const pending = new Map();
let incoming = '';
let seq = 0;
let sessionId, intercept;
export async function call(method, params = {}) {
  const id = ++seq;
  const reply = await new Promise(resolve => {
    pending.set(id, resolve);
    browser.stdio[3].write(JSON.stringify({id, method, params, sessionId}) + '\0');
  });
  // Throw at the call site so CI shows the failing workflow step without
  // printing the command parameters.
  if (reply.error) throw new Error(method + ': ' + reply.error.message);
  return reply.result;
}

browser.stdio[4].setEncoding('utf8').on('data', data => {
  const messages = (incoming + data).split('\0');
  incoming = messages.pop();
  for (const message of messages) {
    const event = JSON.parse(message);
    if (event.method === 'Fetch.requestPaused') intercept(event.params);
    if (event.method === 'Runtime.exceptionThrown') {
      const {url, lineNumber, columnNumber} = event.params.exceptionDetails;
      const file = url?.match(/\/([a-z-]+\.js)$/)?.[1] || 'page';
      failures.add('Uncaught browser exception in ' + file + ':' + (lineNumber + 1) + ':' + (columnNumber + 1));
    }
    if (event.method === 'Page.javascriptDialogOpening') call('Page.handleJavaScriptDialog', {accept: true});
    const listener = pending.get(event.id);
    if (!listener) continue;
    pending.delete(event.id);
    listener(event);
  }
});

export async function evaluate(expression) {
  const result = await call('Runtime.evaluate', {expression, returnByValue: true, userGesture: true, awaitPromise: true});
  if (result.exceptionDetails) throw new Error('Browser script failed');
  return result.result.value;
}

export async function until(expression, description) {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    try {
      const result = await evaluate(expression);
      if (result) return result;
    } catch (error) {
      // A navigation can interrupt a probe before the new document is
      // ready. Only repeat the probe, never the action that started it.
      if (!error.message.includes('context') &&
        error.message !== 'Runtime.evaluate: Inspected target navigated or closed') throw error;
    }
    await delay(40);
  }
  throw new Error('Timed out waiting for ' + description);
}

export const selector = css => 'document.querySelector(' + JSON.stringify(css) + ')';
export const visible = css => until(selector(css) + '?.getClientRects().length && !' + selector(css) + '.disabled', css);
export const click = async css => {
  // A link can occupy layout space before its section supplies the URL.
  // Wait for an actionable target, then dispatch the click exactly once.
  await until(`(() => {
    const target = ${selector(css)};
    return target?.getClientRects().length && !target.closest('[inert]') &&
      !target.matches(':disabled, [aria-disabled=true], a:not([href])');
  })()`, css);
  await evaluate(selector(css) + '.click()');
};
export const fill = (css, value) => evaluate(selector(css) + '.value = ' + JSON.stringify(value));
export async function input(css, value) {
  await fill(css, value);
  await evaluate(selector(css) + '.dispatchEvent(new Event("input", {bubbles:true}))');
}
export const navigate = url => call('Page.navigate', {url});
export const text = (css, value) => until(selector(css) + '?.textContent.includes(' + JSON.stringify(value) + ')', css);

// Install in the current document or on the next navigation. A held
// request counts duplicate attempts until the test explicitly releases it.
export function interceptOnce(fragment, {method = 'GET', hold = false, fail = true} = {}) {
  return `{
    const send = window.fetch;
    const gate = ${hold} ? new Promise(resolve => { window.releaseRequest = resolve; }) : null;
    window.requestCount = 0;
    window.fetch = async (url, options) => {
      if (!String(url).includes(${JSON.stringify(fragment)}) || (options?.method || 'GET') !== ${JSON.stringify(method)}) {
        return send(url, options);
      }
      window.requestCount++;
      if (gate) await gate;
      window.fetch = send;
      return ${fail} ? new Response(null, {status: 503}) : send(url, options);
    };
  }`;
}

export async function fits(page) {
  if (await evaluate(`document.documentElement.scrollWidth > innerWidth ||
    [...document.querySelectorAll("dialog[open], :popover-open")].some(d => {
      const bounds = d.getBoundingClientRect();
      return d.scrollWidth > d.clientWidth || bounds.left < 0 || bounds.right > innerWidth;
    })`)) {
    throw new Error('Horizontal overflow in ' + page);
  }
}

// Run against the rendered document, including any open dialog or popover.
// Return rule IDs and selectors only. Page text may contain a one-time link.
export async function checkPage(page) {
  await fits(page);
  if (!await evaluate('!!window.axe')) await evaluate(axe + '\nvoid 0');
  const problems = await evaluate(`axe.run(document, {
    runOnly: {type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']},
    resultTypes: ['violations']
  }).then(result => result.violations.flatMap(rule =>
    rule.nodes.map(node => rule.id + ' on ' + node.target.join(' '))))`);
  for (const problem of problems) failures.add(page + ': ' + problem);
}

export async function atHome(css) {
  await visible(css);
  if (await evaluate('location.href') !== origin + '/') throw new Error('Expected workshop root for ' + css);
}

export async function signin(personal = false) {
  await visible('#personal');
  if (await evaluate('document.querySelector("form input:not([type=checkbox])") !== null || document.querySelector("#personal").checked')) {
    throw new Error('Expected only the opt-in persistence choice');
  }
  if (personal) await click('#personal');
  await click('form button');
  await atHome('#vehicles a');
}

export async function profile(item) {
  await click('#avatar');
  await visible('#user-menu:popover-open');
  await fits('profile');
  await click('#user-menu ' + item);
}

export async function section(name) {
  await click('.sections a[href$="/' + name + '"]');
  await until('location.pathname.endsWith("/' + name + '")', name);
  await visible('.detail');
}

export async function security() {
  await profile('a[href="/app/preferences"]');
  await section('security');
}

export async function press(key, code) {
  for (const type of ['keyDown', 'keyUp']) {
    // Native buttons activate on Enter's keypress, which needs character data.
    const text = key === 'Enter' && type === 'keyDown' ? '\r' : '';
    await call('Input.dispatchKeyEvent', {type, key, code: key, windowsVirtualKeyCode: code, text});
  }
}

export async function touch(type, css) {
  const point = css && await evaluate(`(() => {
    const r = ${selector(css)}.getBoundingClientRect();
    return {x: r.left + r.width / 2, y: r.top + r.height / 2};
  })()`);
  await call('Input.dispatchTouchEvent', {type, touchPoints: point ? [point] : []});
}

export async function phone() {
  await call('Emulation.setDeviceMetricsOverride', {width: 375, height: 812, deviceScaleFactor: 1, mobile: true});
  await call('Emulation.setTouchEmulationEnabled', {enabled: true, maxTouchPoints: 5});
}

export async function coupe() {
  await click('#vehicles a:has(img)');
  await text('#vehicle', 'Test coupe');
  await visible('#switcher .thumb img');
}

async function enroll() {
  const {targetId} = await call('Target.createTarget', {url: 'about:blank'});
  ({sessionId} = await call('Target.attachToTarget', {targetId, flatten: true}));
  await call('Page.enable');
  await call('Runtime.enable');
  await call('Emulation.setDeviceMetricsOverride', desktop);
  await call('Emulation.setEmulatedMedia', {features: [{name: 'prefers-color-scheme', value: 'light'}]});
  await call('WebAuthn.enable');
  await call('WebAuthn.addVirtualAuthenticator', {options: {
    protocol: 'ctap2', transport: 'internal', hasResidentKey: true,
    hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true
  }});
  await navigate(origin + '/');
  await atHome(process.env.TEST_AREA === 'guest' ? '#vehicles a' : '#personal');
  await navigate(invitation);
  await visible('#recovery');
  await text('form button', 'Create passkey');
  await checkPage('enrollment');
  if (await evaluate('!!location.hash')) throw new Error('Link remained visible');
  await signin();
  await visible('#vehicles .thumb img');
}

async function waitForTargets(find, description) {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    const {targetInfos} = await call('Target.getTargets');
    const result = find(targetInfos);
    if (result) return result;
    await delay(40);
  }
  throw new Error('Timed out waiting for ' + description);
}

// The new tab can have the same URL as the page that opened it.
export async function waitForTab(matches, description) {
  const {targetInfo} = await call('Target.getTargetInfo');
  return waitForTargets(tabs => tabs.find(t =>
    t.type === 'page' && t.targetId !== targetInfo.targetId && matches(t.url)), description);
}

export async function withTab(targetId, check, {expectClose = false} = {}) {
  const workshop = sessionId;
  try {
    ({sessionId} = await call('Target.attachToTarget', {targetId, flatten: true}));
    await check();
  } finally {
    sessionId = workshop;
    if (!expectClose) await call('Target.closeTarget', {targetId});
  }
  if (expectClose) await waitForTargets(tabs => tabs.every(t => t.targetId !== targetId), 'the second tab to close');
}

export async function run(workflow, onRequest) {
  intercept = onRequest;
  try {
    await enroll();
    await workflow();
  } finally {
    for (const failure of failures) process.stderr.write(failure + '\n');
    const stopped = once(browser, 'exit');
    sessionId = undefined;
    await call('Browser.close');
    await stopped;
  }
  if (failures.size) throw new Error('Browser checks failed');
}
