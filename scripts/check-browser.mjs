// Exercise the embedded pages with Chromium's virtual authenticator. Use a
// private pipe, a disposable profile and only the test server's certificate.
import {spawn} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {once} from 'node:events';
import {setTimeout as delay} from 'node:timers/promises';

const axe = readFileSync(new URL('../tools/_web/node_modules/axe-core/axe.min.js', import.meta.url), 'utf8');
const failures = new Set();
const desktop = {width: 2560, height: 1440, deviceScaleFactor: 2, mobile: false};
const invitation = readFileSync(0, 'utf8');
const {origin} = new URL(invitation);
const browser = spawn(process.env.SHADETREE_TEST_CHROME, [
  '--headless', '--enable-unsafe-swiftshader', '--remote-debugging-pipe', '--no-first-run', '--disable-background-networking',
  '--no-proxy-server', '--host-resolver-rules=MAP garage.example 127.0.0.1, MAP * ~NOTFOUND',
  '--ignore-certificate-errors-spki-list=' + process.env.TEST_CERT,
  '--user-data-dir=' + process.env.TEST_PROFILE
], {stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe']});

const pending = new Map();
let incoming = '';
let seq = 0;
let sessionId;
async function call(method, params = {}) {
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
    if (event.method === 'Fetch.requestPaused') serveMap(event.params);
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

async function evaluate(expression) {
  const result = await call('Runtime.evaluate', {expression, returnByValue: true, userGesture: true, awaitPromise: true});
  if (result.exceptionDetails) throw new Error('Browser script failed');
  return result.result.value;
}

async function until(expression, description) {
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

const selector = css => 'document.querySelector(' + JSON.stringify(css) + ')';
const visible = css => until(selector(css) + '?.getClientRects().length && !' + selector(css) + '.disabled', css);
const click = async css => {
  await visible(css);
  await evaluate(selector(css) + '.click()');
};
const fill = (css, value) => evaluate(selector(css) + '.value = ' + JSON.stringify(value));
async function input(css, value) {
  await fill(css, value);
  await evaluate(selector(css) + '.dispatchEvent(new Event("input", {bubbles:true}))');
}
const navigate = url => call('Page.navigate', {url});
const text = (css, value) => until(selector(css) + '?.textContent.includes(' + JSON.stringify(value) + ')', css);

// Install in the current document or on the next navigation. A held
// request counts duplicate attempts until the test explicitly releases it.
function failOnce(fragment, method = 'GET', hold = false) {
  return `{
    const send = window.fetch;
    const gate = ${hold} ? new Promise(resolve => { window.releaseRequest = resolve; }) : null;
    window.requestCount = 0;
    window.fetch = async (url, options) => {
      if (!String(url).includes(${JSON.stringify(fragment)}) || (options?.method || 'GET') !== '${method}') {
        return send(url, options);
      }
      window.requestCount++;
      if (gate) await gate;
      window.fetch = send;
      return new Response(null, {status: 503});
    };
  }`;
}

async function fits(page) {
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
async function checkPage(page) {
  await fits(page);
  if (!await evaluate('!!window.axe')) await evaluate(axe + '\nvoid 0');
  const problems = await evaluate(`axe.run(document, {
    runOnly: {type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']},
    resultTypes: ['violations']
  }).then(result => result.violations.flatMap(rule =>
    rule.nodes.map(node => rule.id + ' on ' + node.target.join(' '))))`);
  for (const problem of problems) failures.add(page + ': ' + problem);
}

async function atHome(css) {
  await visible(css);
  if (await evaluate('location.href') !== origin + '/') throw new Error('Expected workshop root for ' + css);
}

async function signin(personal = false) {
  await visible('#personal');
  if (await evaluate('document.querySelector("form input:not([type=checkbox])") !== null || document.querySelector("#personal").checked')) {
    throw new Error('Expected only the opt-in persistence choice');
  }
  if (personal) await click('#personal');
  await click('form button');
  await atHome('#vehicles a');
}

async function profile(item) {
  await click('#avatar');
  await visible('#user-menu:popover-open');
  await fits('profile');
  await click('#user-menu ' + item);
}

async function section(name) {
  await click('.sections a[href$="/' + name + '"]');
  await until('location.pathname.endsWith("/' + name + '")', name);
  await visible('.detail');
}

async function security() {
  await profile('a[href="/app/preferences"]');
  await section('security');
}

async function checkEdge() {
  await visible('#switcher');
  if (!await evaluate(`Math.abs(document.querySelector('.toolbar .brand').getBoundingClientRect().x * 2 +
      document.querySelector('.toolbar .brand').offsetWidth - document.documentElement.clientWidth) < 2`)) {
    throw new Error('Workshop name is off center');
  }
  if (!await evaluate(`[1, 32, 64].every(y => document.elementFromPoint(0, y)?.closest('#switcher'))`)) {
    throw new Error('Vehicle picker missed the left edge');
  }
  if (!await evaluate(`[1, 32, 64].every(y =>
    document.elementFromPoint(document.documentElement.clientWidth - 1, y)?.closest('#avatar'))`)) {
    throw new Error('Profile menu missed the right edge');
  }
}

async function checkMenuAlignment() {
  if (!await evaluate(`(() => {
    const menu = document.querySelector('.header-menu:popover-open');
    const button = document.querySelector('[popovertarget="' + menu.id + '"]');
    const frame = getComputedStyle(button, '::before');
    const bounds = menu.getBoundingClientRect();
    const trigger = button.getBoundingClientRect();
    const box = css => document.querySelector(css).getBoundingClientRect();
    const aligned = (a, b) => Math.abs(a - b) < 1;
    if (!aligned(bounds.top, box('.masthead').bottom)) return false;
    if (menu.id === 'user-menu') return aligned(bounds.right, trigger.right - parseFloat(frame.right));
    const icon = box('#switcher :is(.mark, .thumb)');
    return aligned(bounds.left, trigger.left + parseFloat(frame.left)) &&
      ['.picker-head .mark', '#choices .thumb'].every(css =>
        aligned(icon.left, box(css).left) && aligned(icon.width, box(css).width)) &&
      ['.picker-head a > span', '#choices strong'].every(css => aligned(box('#context').left, box(css).left));
  })()`)) throw new Error('Header menu and trigger are misaligned');
}

async function checkCurrentRow() {
  await visible('#picker:popover-open [aria-current] #picker-check');
  if (!await evaluate(`(() => {
    const mark = document.querySelector('#picker-check');
    const box = mark.getBoundingClientRect();
    const row = mark.closest('a').getBoundingClientRect();
    const center = rect => rect.top + rect.height / 2;
    return document.querySelectorAll('#picker-check').length === 1 &&
      Math.abs(center(box) - center(row)) < 1 && box.height > parseFloat(getComputedStyle(mark).fontSize) &&
      getComputedStyle(mark).stroke === getComputedStyle(mark.closest('a')).color;
  })()`)) throw new Error('Misaligned or mismatched picker check mark');
}

async function openSettingsPicker(name, image) {
  await checkEdge();
  await visible('#switcher[popovertarget=picker] > .icon:last-child');
  await visible('#switcher ' + image);
  await text('#context', name);
  await click('#switcher');
  await checkCurrentRow();
  await checkMenuAlignment();
  await text('#picker a[aria-current=true]', name === 'Fleet' ? 'All vehicles' : name);
  await fits('settings vehicle picker');
}

async function press(key, code) {
  for (const type of ['keyDown', 'keyUp']) {
    // Native buttons activate on Enter's keypress, which needs character data.
    const text = key === 'Enter' && type === 'keyDown' ? '\r' : '';
    await call('Input.dispatchKeyEvent', {type, key, code: key, windowsVirtualKeyCode: code, text});
  }
}

async function checkTint(mode, percent, color) {
  const actual = await evaluate(`({
    mode: document.querySelector('#tint-mode span').textContent,
    percent: document.querySelector('#tint').valueAsNumber,
    output: document.querySelector('#picker output').value,
    color: getComputedStyle(document.querySelector('#choices .colored')).backgroundColor
  })`);
  if (actual.mode !== mode || actual.percent !== percent || actual.output !== percent + '%' || actual.color !== color) {
    throw new Error(`Expected ${mode} at ${percent}% (${color}), got ${JSON.stringify(actual)}`);
  }
}

async function checkDrawer() {
  await click('#tune');
  await visible('#picker-drawer:not([inert]) #tint');
  // Headless Chrome can report no hover even at desktop dimensions.
  // Check its input-based default before exercising both modes.
  if (!await evaluate("matchMedia('(hover: hover)').matches")) {
    await checkTint('All rows', 100, 'rgb(121, 77, 225)');
    await click('#tint-mode');
  }
  await checkTint('On hover', 44, 'rgb(196, 177, 242)');
  await fill('#tint', '63');
  await evaluate(`for (const type of ['input', 'change']) document.querySelector('#tint').dispatchEvent(new Event(type))`);
  await click('#tint-mode');
  await checkTint('All rows', 100, 'rgb(121, 77, 225)');
  await click('#tune');
  await visible('#picker:popover-open #tune[aria-expanded=false]');
  await click('#tune');
  await press('Escape', 27);
  await visible('#picker:popover-open #tune[aria-expanded=false]:focus');
  if (!await evaluate(`(() => {
    const saved = JSON.parse(localStorage.getItem('shadetree.picker.tint'));
    return document.querySelector('#picker-drawer').inert && Object.keys(saved).length === 3 &&
      saved.mode === 'all' && saved.hover === 63 && saved.all === 100;
  })()`)) throw new Error('Unexpected picker state');
  await press('Escape', 27);
  await until('!document.querySelector(":popover-open")', 'dismissed vehicle picker');
}

async function touch(type, css) {
  const point = css && await evaluate(`(() => {
    const r = ${selector(css)}.getBoundingClientRect();
    return {x: r.left + r.width / 2, y: r.top + r.height / 2};
  })()`);
  await call('Input.dispatchTouchEvent', {type, touchPoints: point ? [point] : []});
}

async function tapAttachment(name) {
  // Other sections can still move the file list after it first appears.
  // Reacquire the named link until its label stays put and wins the hit
  // test. Dispatch exactly one physical tap.
  const target = await until(`(async () => {
    const label = [...document.querySelectorAll('#files .file-link strong')]
      .find(node => node.textContent === ${JSON.stringify(name)});
    if (!label) return null;
    const link = label.closest('a');
    link.scrollIntoView({block: 'center', behavior: 'instant'});
    const before = label.getBoundingClientRect();
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const r = label.getBoundingClientRect();
    if (!label.isConnected || !r.width || !r.height ||
      before.x !== r.x || before.y !== r.y || before.width !== r.width || before.height !== r.height) return null;
    const point = {x: r.left + r.width / 2, y: r.top + r.height / 2};
    if (!link.contains(document.elementFromPoint(point.x, point.y))) return null;
    return {point, path: link.pathname};
  })()`, 'a stable touch target for ' + name);
  await call('Input.dispatchTouchEvent', {type: 'touchStart', touchPoints: [target.point]});
  await touch('touchEnd');
  await until('location.pathname === ' + JSON.stringify(target.path), 'attachment navigation');
  await text('#filename', name);
}

async function checkTouchPicker() {
  await touch('touchStart', '#avatar');
  await touch('touchEnd');
  await visible('#user-menu:popover-open');
  await checkMenuAlignment();
  await checkPage('touch profile menu');
  await touch('touchStart', '#switcher');
  await touch('touchEnd');
  await visible('#picker:popover-open');
  await checkMenuAlignment();
  await touch('touchStart', '#tune');
  await touch('touchEnd');
  await visible('#picker-drawer:not([inert]) #tint');
  await until('document.querySelector("#picker-drawer").offsetHeight >= 63', 'expanded drawer');
  await checkTint('All rows', 100, 'rgb(121, 77, 225)');
  await checkPage('touch picker');
  await checkCurrentRow();
  if (!await evaluate(`(() => {
    const [, white, black] = document.querySelectorAll('#choices .colored');
    return getComputedStyle(white).color === 'rgb(23, 23, 23)' &&
      getComputedStyle(black).color === 'rgb(232, 232, 232)' &&
      document.querySelector('#choices').scrollHeight > document.querySelector('#choices').clientHeight;
  })()`)) throw new Error('Expected readable light and dark rows in a scrolling list');
  await touch('touchStart', '#switcher');
  await touch('touchMove', '#tint');
  await touch('touchEnd');
  await visible('#picker:popover-open a[aria-current][href="/"]');
  await touch('touchStart', '#switcher');
  const bottom = await evaluate(`document.querySelector('#choices').getBoundingClientRect().bottom - 10`);
  await call('Input.dispatchTouchEvent', {type: 'touchMove', touchPoints: [{x: 85, y: bottom}]});
  await visible('#choices a:last-child.preview');
  await touch('touchCancel');
  await until('document.querySelector("#choices").scrollTop === 0 && !document.querySelector(".preview")', 'canceled drag');
  await touch('touchStart', '#switcher');
  await touch('touchMove', '#choices .colored');
  await visible('#choices .colored.preview');
  await visible('#switcher .preview canvas');
  if (!await evaluate(`document.querySelector('#switcher canvas').getContext('2d').getImageData(0, 0, 1, 1).data[3] &&
      performance.getEntriesByType('resource').filter(e => e.name.endsWith('/content')).length === 1`)) {
    throw new Error('Drag preview did not reuse the decoded thumbnail');
  }
  await touch('touchEnd');
  await text('#vehicle', 'Test coupe');
  await click('.masthead .brand');
  await atHome('#vehicles a');
}

async function checkTintStorage() {
  // Malformed values and denied storage must leave the picker usable.
  await evaluate("localStorage.setItem('shadetree.picker.tint', '{')");
  await navigate(origin + '/');
  await atHome('#vehicles a');
  await click('#switcher');
  await checkTint('All rows', 100, 'rgb(121, 77, 225)');
  await evaluate("localStorage.removeItem('shadetree.picker.tint')");
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: "Object.defineProperty(window, 'localStorage', {get() { throw new DOMException('blocked', 'SecurityError'); }})"
  });
  await navigate(origin + '/');
  await atHome('#vehicles a');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await click('#switcher');
  await click('#tune');
  await click('#tint-mode');
  await checkTint('On hover', 44, 'rgb(71, 52, 117)');
  await click('#choices .colored');
  await text('#vehicle', 'Test coupe');
  await click('.masthead .brand');
  await atHome('#vehicles a');
}

// Give the browser's own viewer a valid document. The fixture renderer
// separately supplies an 80-page response for the inline reader.
function samplePDF() {
  const pages = Array.from({length: 80}, (_, i) => (i + 3) + ' 0 R');
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [' + pages.join(' ') + '] /Count 80 >>',
    ...pages.map((_, i) => '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ' +
      (i === 1 || i === 77 ? '792 396' : '594 792') + '] /Resources << >> >>')
  ];
  let pdf = '%PDF-1.4\n';
  let table = 'xref\n0 83\n0000000000 65535 f \n';
  for (const [i, entry] of objects.entries()) {
    table += String(pdf.length).padStart(10, '0') + ' 00000 n \n';
    pdf += (i + 1) + ' 0 obj\n' + entry + '\nendobj\n';
  }
  return pdf + table + 'trailer\n<< /Size 83 /Root 1 0 R >>\nstartxref\n' + pdf.length + '\n%%EOF\n';
}

async function checkPDF() {
  const file = await evaluate('location.href');
  await visible('#preview img');
  await text('#page-count', '80');
  await visible('#open-pdf');
  await checkPage('phone PDF with generic metadata');
  if (await evaluate(`performance.getEntriesByType('resource').some(e =>
    e.name.endsWith(location.pathname.replace('/app/', '/api/v1/') + '/content') ||
    e.name.includes('/preview?page=80'))`)) throw new Error('Reader eagerly fetched the original or final page');
  await click('#expand');
  await visible('dialog[open] #preview:focus');
  await touch('touchStart', '#next-page');
  await touch('touchEnd');
  await until('document.querySelector("#page-number").value === "2"', 'next page by touch');
  await visible('[data-page="2"] img');
  await touch('touchStart', '#zoom-in');
  await touch('touchEnd');
  await until('document.querySelector("#preview").scrollWidth > document.querySelector("#preview").clientWidth', 'touch zoom');
  await checkPage('expanded PDF');
  await evaluate('document.querySelector("#preview").focus()');
  await press('PageDown', 34);
  await until('document.querySelector("#page-number").value === "3"', 'page down');
  await press('PageUp', 33);
  await until('document.querySelector("#page-number").value === "2"', 'page up');
  await press('Escape', 27);
  await visible('#expand:focus');
  // Interrupt just the last page. The rest of the document stays usable.
  await evaluate(failOnce('/preview?page=80&'));
  await evaluate('document.querySelector("#page-number").focus()');
  await call('Input.insertText', {text: '80'});
  await press('Enter', 13);
  await visible('[data-page="80"] button');
  await checkPage('interrupted page');
  await click('[data-page="80"] button');
  await visible('[data-page="80"] img');
  await until('document.querySelector("#next-page").disabled', 'last page');
  // Hold the next prefetch until the viewport moves. Its decode can
  // finish before the browser delivers the corresponding scroll event.
  await visible('[data-page="79"] img');
  await evaluate(`{
    const decode = HTMLImageElement.prototype.decode;
    HTMLImageElement.prototype.decode = async function () {
      await decode.call(this);
      if (this.alt !== 'Page 78 of 80') return;
      HTMLImageElement.prototype.decode = decode;
      await new Promise(resolve => { window.finishDecode = resolve; });
    };
  }`);
  await click('#previous-page');
  await until('document.querySelector("#page-number").value === "79"', 'previous page');
  await until('!!window.finishDecode', 'prefetch of page 78');
  await evaluate(`{
    const stage = document.querySelector('#preview');
    stage.scrollTop = stage.querySelector('[data-page="61"]').offsetTop;
    window.finishDecode();
  }`);
  await until('document.querySelector("#page-number").value === "61"', 'scroll across page window');
  await visible('[data-page="61"] img');
  if (await evaluate('document.querySelectorAll("#preview img").length > 6')) throw new Error('Distant images were retained');
  await evaluate(`{
    const scale = document.querySelector('#scale');
    scale.value = 'page';
    scale.dispatchEvent(new Event('change'));
  }`);
  await checkPage('fit page');

  // Follow a bookmark from the fleet, then share the same file with a
  // second car and revisit it with the first car selected.
  await navigate(origin + '/');
  await atHome('#vehicles a');
  await call('Emulation.setDeviceMetricsOverride', desktop);
  await navigate(file);
  await text('#context', 'Test coupe');
  await text('#switcher .thumb', 'Te');
  await click('#zoom-in');
  await click('#zoom-in');
  await visible('[data-page="1"][data-size="4096"] img');
  await checkPage('desktop PDF zoom');
  await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const van = (await read('vehicles?status=active')).data.vehicles.find(v => v.display_name === 'Test van');
    await creator('media-attachments')({vehicle_id: van.id, media_id: location.pathname.split('/').pop()});
  })`);
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: `{
      const fetchFile = window.fetch;
      window.fetch = (path, options) => path.endsWith('/preview') ?
        Promise.resolve(new Response(null, {status: 204})) : fetchFile(path, options);
    }`
  });
  await navigate(file);
  await text('#preview-status', 'Open PDF');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await text('#context', 'Fleet');
  await visible('#switcher .mark');
  await checkPage('shared PDF without renderer');
  await evaluate(`{
    const revoke = URL.revokeObjectURL;
    window.released = new Set();
    URL.revokeObjectURL = url => {
      window.released.add(url);
      revoke(url);
    };
  }`);
  await click('#open-pdf');
  await visible('#open-pdf');
  const deadline = Date.now() + 8000;
  let tab;
  while (!tab && Date.now() < deadline) {
    tab = (await call('Target.getTargets')).targetInfos.find(t => t.type === 'page' && t.url.startsWith('blob:' + origin + '/'));
    if (!tab) await delay(40);
  }
  if (!tab) throw new Error('Browser did not open the original as a private PDF');
  const workshop = sessionId;
  try {
    ({sessionId} = await call('Target.attachToTarget', {targetId: tab.targetId, flatten: true}));
    await until('document.contentType === "application/pdf" && !window.opener', 'native PDF tab');
    await evaluate('window.beforeReload = true');
    await call('Page.reload');
    await until('!window.beforeReload && document.contentType === "application/pdf"', 'reloaded PDF');
  } finally {
    sessionId = workshop;
    await call('Target.closeTarget', {targetId: tab.targetId});
  }
  await until('window.released.has(' + JSON.stringify(tab.url) + ')', 'closed PDF URL cleanup');
  await call('Emulation.setDeviceMetricsOverride', {width: 375, height: 812, deviceScaleFactor: 1, mobile: true});
}

// File metadata can arrive before the picker is ready. Leave for settings
// after a failed active list or while the retired list is still pending.
async function checkInterruptedPicker(file, list, expected) {
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: `{
      const list = ${JSON.stringify(list)};
      const original = window.fetch;
      window.fetch = async (path, options) => {
        if (path !== '/api/v1/vehicles?status=' + list) return original(path, options);
        window.interrupted = true;
        if (list === 'active') return new Response(null, {status: 503});
        return new Promise((_, reject) => {
          options.signal.addEventListener('abort', () => reject(options.signal.reason), {once: true});
        });
      };
    }`
  });
  await navigate(file);
  await until('window.interrupted', 'interrupted fleet lookup');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await visible('#filename');
  if (list === 'active') await text('#status', 'Could not confirm');
  await profile('a[href="/app/preferences"]');
  await visible('.sections');
  await visible('#switcher');
  await text('#context', expected);
}

async function checkFilePage() {
  const vehicle = await evaluate('location.href');
  const link = '#files .file-link';
  await visible(link + ' img');
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: `{
      const fetchFile = window.fetch;
      window.fetch = async (path, options) => {
        if (path.endsWith('/preview')) {
          window.fetch = fetchFile;
          return new Response('', {status: 503});
        }
        return fetchFile(path, options);
      };
    }`
  });
  await evaluate(selector(link) + '.focus()');
  await press('Enter', 13);
  await visible('#retry-preview');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await visible('#download');
  await checkPage('renderer unavailable');
  await click('#retry-preview');
  await visible('#preview img');
  await text('#context', 'Test coupe');
  await visible('#switcher .thumb img');
  await checkPage('file preview');
  await click('#zoom');
  await visible('.file-preview.actual');
  await checkPage('actual size');
  await click('#zoom');
  // Keep the system clipboard untouched. Exercise both clipboard outcomes.
  await evaluate(`Object.defineProperty(navigator, 'clipboard', {configurable:true, value:{
    writeText: async value => { window.copiedReference = value; }
  }}); void 0`);
  await evaluate("history.replaceState(null, '', '#excluded')");
  await click('#copy-reference');
  await text('#copy-status', 'copied');
  if (!await evaluate(`(() => {
    const id = location.pathname.split('/').pop();
    const path = location.origin + '/api/v1/media/' + id;
    return window.copiedReference === [
      'Shadetree media ID ' + id,
      'SHA-256 ' + document.querySelector('#metadata div:last-child dd').textContent,
      'Metadata GET ' + path, 'Original GET ' + path + '/content', 'File page ' + location.origin + location.pathname
    ].join('\\n');
  })()`)) throw new Error('Unexpected agent handoff');
  await evaluate("Object.defineProperty(navigator, 'clipboard', {value: null}); void 0");
  await click('#copy-reference');
  await visible('#manual-copy textarea:focus');
  await checkPage('manual handoff');

  // Open an unlinked upload while a car is selected, then link it to
  // a retired vehicle. The new context must follow us to settings.
  const upload = await evaluate(`import('/app/shell.js').then(async ({request}) => {
    const body = new FormData();
    body.set('file', new File(['sample'], 'notes.txt'));
    const response = await request('media', {method: 'POST', key: crypto.randomUUID(), body});
    return (await response.json()).id;
  })`);
  const file = origin + '/app/media/' + upload;
  await checkInterruptedPicker(file, 'active', 'Fleet');
  await navigate(file);
  await text('#filename', 'notes.txt');
  await visible('#switcher .mark');
  await text('#context', 'Fleet');
  await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const [truck] = (await read('vehicles?status=retired')).data.vehicles;
    await creator('media-attachments')({vehicle_id: truck.id, media_id: location.pathname.split('/').pop()});
  })`);
  await checkInterruptedPicker(file, 'retired', 'Retired support truck');
  await navigate(file);
  await text('#context', 'Retired support truck');
  await click('#switcher');
  await text('#choices [aria-current] small', 'Retired');
  await click('#switcher');
  await profile('a[href="/app/preferences"]');
  await visible('.sections');
  await text('#context', 'Retired support truck');
  await navigate(vehicle);
  await visible('#files .file-link img');
}

async function chooseFilter(css, value) {
  await fill(css, value);
  await evaluate(selector(css) + '.dispatchEvent(new Event("change"))');
}

async function checkActivityCorrection() {
  const {vehicle, fill, meter} = await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle = (await read('vehicles')).data.vehicles.find(v => v.display_name === 'Truck 0').id;
    const id = await creator('fuel-fills')({vehicle_id: vehicle, station: 'Original stop',
      filled_on: '2025-01-01', volume: 10, volume_unit: 'L', odometer: {reading: 100, unit: 'mi'}});
    const fill = 'fuel-fills/' + id;
    const meter = 'odometer-readings/' + (await read(fill)).data.odometer_reading_id;
    return {vehicle, fill, meter};
  })`);
  const correct = (path, changes) => evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = ${JSON.stringify(path)};
    const {data, version} = await read(path);
    await request(path, {method: 'PUT', version, value: {...data, ...${JSON.stringify(changes)}}});
  })`);
  await navigate(origin + '/app/vehicle/' + vehicle + '/timeline');
  await text('#activity', 'Original stop');
  await click('#activity summary');
  await text('#activity .record-body', '100 mi');
  await click('#activity summary');
  await correct(meter, {reading: 125});
  await click('#activity summary');
  await text('#activity .record-body', 'This record changed');
  await checkPage('corrected checkpoint');
  await click('#refresh-activity');
  await text('#activity summary', '125 mi');
  await correct(fill, {station: 'Corrected stop', filled_on: '2025-01-02', filled_at: '2025-01-02T12:00:00Z'});
  await click('#activity summary');
  await text('#activity .record-body', 'This record changed');
  if (await evaluate('!!document.querySelector("#activity dd")')) throw new Error('Mixed stale and current fillup details');
  await click('#activity .record-body button');
  await text('#activity', 'Corrected stop');
  await click('#activity summary');
  for (const value of ['Jan 2, 2025', '12:00:00', 'UTC', 'Jan 1, 2025', '125 mi', 'Corrected stop']) {
    await text('#activity .record-body', value);
  }
  await click('#kind-list a[href*="kind=odometer"]');
  await text('#activity', 'Odometer reading');
  await correct(meter, {reading: 130});
  await click('#activity summary');
  await text('#activity .record-body', 'This record changed');
  await click('#refresh-activity');
  await text('#activity summary', '130 mi');
  await click('#activity summary');
  await text('#activity .record-body', '130 mi');
  const job = await evaluate(`import('/app/shell.js').then(async ({creator}) => {
    const shop = await creator('workshops')({name: 'Test Workshop'});
    return creator('work-records')({vehicle_id: '${vehicle}', summary: 'Wheel alignment',
      provider_kind: 'external', workshop_id: shop, odometer_in_id: '${meter.split('/')[1]}'});
  })`);
  const url = origin + '/app/work/' + job;
  await navigate(url);
  await text('#work-state', 'Pending');
  await text('#provider', 'Test Workshop');
  await text('#work-facts', '130 mi');
  await text('.work-evidence', 'No files attached');
  await checkPage('pending work');
  await correct('work-records/' + job, {started_on: '2025-01-03', cost: 0, currency: 'USD'});
  await navigate(url);
  await text('#work-state', 'In progress');
  await text('#work-facts', 'USD');
  await checkPage('work in progress');
  const service = await evaluate(`import('/app/shell.js').then(({creator}) => creator('services')({name: 'Fit tires'}))`);
  await correct('work-records/' + job, {completed_on: '2025-01-04', services: [{service_id: service}]});
  await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const {data} = await read('vehicles/${vehicle}/service-credits');
    const wheel = await creator('wheels')({name: 'Front rim'});
    const tire = await creator('tires')({name: 'Winter tire'});
    const mounting = await creator('tire-mountings')({wheel_id: wheel, tire_id: tire,
      work_record_service_id: data.credits[0].work_record_service_id, mounted_on: '2025-01-04', notes: 'Balanced'});
    await creator('wheel-changes')({vehicle_id: '${vehicle}', performed_on: '2025-01-04',
      performed_at: '2025-01-04T23:30:00-06:00', time_zone: '-06:00',
      work_record_id: '${job}', service_id: '${service}',
      positions: [{position: 'left_front', wheel_id: wheel, tire_mounting_id: mounting}]});
  })`);
  await navigate(url);
  await text('#work-state', 'Complete');
  await text('#work-changes', 'Fit tires');
  await click('#work-changes summary');
  await text('#work-changes', 'Front rim');
  await text('#work-mountings', 'Winter tire');
  await click('#work-mountings summary');
  await text('#work-mountings', 'Balanced');
  await checkPage('wheel service');
  await navigate(origin + '/app/vehicle/' + vehicle + '/timeline#kind=wheels');
  await text('#activity .activity-kind', 'Wheels');
  await click('#activity summary');
  await text('#activity .record-body', 'Front rim');
  await text('#activity .record-body', 'Jan 4, 2025');
  await text('#activity .record-body', '11:30:00');
  await text('#activity .record-body', 'UTC-06:00');
  if (await evaluate(`performance.getEntriesByType('resource').some(entry =>
    ['/app/fuel.css', '/app/fuel.js', '/app/fill-draft.js'].includes(new URL(entry.name).pathname))`)) {
    throw new Error('Timeline loaded fuel page resources');
  }
  await checkPage('wheel change in timeline');
}

async function checkActivity() {
  await text('#meter', '12,000 mi');
  await text('#record-count', '57 records');
  await text('#last-work', 'Winter service');
  await text('#squawks', 'No track use');
  await text('#recent-activity', 'Winter service');
  await text('#recent-activity', 'Crack observed · No');
  await text('#years a[href$="year=2025"]', '55');
  await click('#squawks summary');
  await text('#squawks .record-body', 'Check inner pad wear');
  await checkPage('active restriction');
  await click('#timeline');
  await text('#activity-range', '1–50 of 57');
  await text('#context', 'Test coupe');
  await checkPage('activity timeline');
  await click('#next-page');
  await text('#activity-range', '51–57 of 57');
  await text('#activity', '2024');
  await click('#prev-page');
  await text('#activity-range', '1–50 of 57');
  await click('#kind-list a[href*="kind=work"]');
  await text('#activity-range', '1–1 of 1');
  await text('#activity', 'Winter service');
  const filtered = await evaluate('location.href');
  await evaluate('document.querySelector("#activity a.activity-row").focus()');
  await press('Enter', 13);
  await text('#work-title', 'Winter service');
  await text('#work-state', 'Complete');
  await text('#provider', 'In-house · other');
  await text('#work-services', 'Oil and filter');
  await text('#work-services', 'Replaced filter');
  await text('#work-squawks', 'No track use');
  await text('#work-squawks', 'Pads ordered');
  await text('#work-bill', '00042-A');
  await text('#work-bill', 'Repair · Unexpected');
  await text('#work-files', 'Lab report');
  await text('#work-files', 'Workshop invoice');
  await visible('#work-files .file-link img');
  await checkPage('work record');
  await click('#work-squawks summary');
  await text('#work-squawks .record-body', 'Check inner pad wear');
  await evaluate(`Object.defineProperty(navigator, 'clipboard', {value:{
    writeText: async value => { window.activityReference = value; }
  }}); void 0`);
  await click('#work-reference button');
  await text('#work-reference [role=status]', 'copied');
  if (!await evaluate(`window.activityReference === 'Shadetree vehicle ID ' + document.querySelector('#vehicle-link').pathname.split('/')[3] +
    '\\nRecord GET ' + location.origin + '/api/v1/work-records/' + location.pathname.split('/').pop()`)) {
    throw new Error('Unexpected record handoff');
  }
  const work = await evaluate('location.href');
  await click('#work-files .file-link');
  await visible('#preview img');
  await text('#context', 'Test coupe');
  await navigate(work);
  await text('#work-title', 'Winter service');
  await click('#work-timeline');
  await text('#activity-range', '1–1 of 1');
  await text('#activity', 'Winter service');
  if (await evaluate('location.href') !== filtered) throw new Error('Lost timeline filters');
  await chooseFilter('#activity-year', '2024');
  await text('#activity-range', 'No matching records');
  await checkPage('empty timeline');
  await click('#activity a');
  await text('#activity-range', '1–50 of 57');
  await chooseFilter('#activity-sort', 'oldest');
  await text('#activity h2', '2024');
  const vehicle = await evaluate('document.querySelector("#vehicle-link").href');
  await checkActivityCorrection();
  await navigate(vehicle);
  await text('#vehicle', 'Test coupe');
  await visible('#fuel-history[href]');
}

async function checkPhoneActivity() {
  await text('#squawks', 'No track use');
  await text('#recent-activity', 'Club day');
  await checkPage('phone overview');
  const job = '#recent-activity a.activity-row';
  await evaluate(selector(job) + '.scrollIntoView({block: "center", behavior: "instant"})');
  await touch('touchStart', job);
  await touch('touchEnd');
  await text('#work-title', 'Winter service');
  await text('#work-measurements', 'Particles');
  await checkPage('phone work record');
  await click('#work-measurements details:last-child summary');
  await text('#work-measurements', '9007199254740993 particles');
  await text('#work-measurements', '< 0.0000100 ppm');
  await checkPage('linked measurement');
  await click('#vehicle-link');
  await text('#vehicle', 'Test coupe');
  await visible('#timeline[href]');
  await click('#timeline');
  await text('#activity', 'Club day');
  await chooseFilter('#activity-kind', 'measurement');
  await text('#activity-range', '1–2 of 2');
  await chooseFilter('#activity-year', '2025');
  await text('#activity-range', '1–1 of 1');
  await chooseFilter('#activity-sort', 'added');
  await text('#activity h2', 'Added in');
  const filtered = await evaluate('location.href');
  await navigate(filtered);
  await text('#activity h2', 'Added in');
  await text('#activity-range', '1–1 of 1');
  await checkPage('phone timeline');
  await touch('touchStart', '#activity summary');
  await touch('touchEnd');
  await text('#activity .record-body', 'Crack observed');
  await until(`[...document.querySelectorAll('#activity dd')].some(dd => dd.textContent === 'No')`, 'explicit false result');
  await checkPage('phone measurement detail');
  await chooseFilter('#activity-year', '2024');
  await text('#activity', '2 readings');
  await click('#activity summary');
  await text('#activity .record-body', '< 0.0000100 ppm');
  await text('#activity .record-body', '9007199254740993 particles');
  await checkPage('exact measurement values');
  await click('#activity .record-body a[href^="/app/work/"]');
  await text('#work-state', 'Complete');
  await click('#vehicle-link');
  await text('#vehicle', 'Test coupe');
}

// Hold the logbook open until the other sections have recovered. Splitting a
// real attachment page lets us fail the next page without seeding 50 files.
async function checkVehicleRecovery() {
  const vehicle = await evaluate('location.href');
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: `{
      const send = window.fetch;
      const failed = new Set();
      window.fileRetries = 0;
      window.fetch = async (path, options) => {
        if (path.endsWith('/logbook-entries?offset=0') && !window.releaseLogbook) {
          await new Promise(resolve => { window.releaseLogbook = resolve; });
          return new Response(null, {status: 503});
        }
        if (path.includes('/media-attachments?offset=') || path.endsWith('/overview')) {
          if (!failed.has(path)) {
            failed.add(path);
            return new Response(null, {status: 503});
          }
          if (path.endsWith('/overview')) {
            await new Promise(resolve => { window.releaseOverview = resolve; });
          }
          if (path.endsWith('?offset=0')) {
            if (++window.fileRetries === 1) {
              await new Promise(resolve => { window.failFiles = resolve; });
              return new Response(null, {status: 503});
            }
            const data = await (await send(path, options)).json();
            window.linkCount = data.attachments.length;
            return Response.json({attachments: data.attachments.slice(0, 1), next_offset: 1});
          }
        }
        return send(path, options);
      };
    }`
  });
  await navigate(vehicle);
  await until('!!window.releaseLogbook', 'pending logbook');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await visible('#log-fillup[href]');
  await text('#recent-activity', 'Winter service');
  await text('#entries-status', 'Checking');
  await text('#files-status.error', 'original files');
  await text('#overview-status.error', 'vehicle status');
  await checkPage('vehicle with interrupted sections');
  await evaluate('document.querySelector("#overview-status + button").focus()');
  await press('Enter', 13);
  await until('!!window.releaseOverview', 'pending overview retry');
  await evaluate('document.querySelector("#log-fillup").focus(); window.releaseOverview()');
  await text('#meter', '12,000 mi');
  await text('#squawks', 'No track use');
  await visible('#log-fillup:focus');
  await evaluate('document.querySelector("#files-status + button").focus()');
  await press(' ', 32);
  await until('!!window.failFiles', 'pending file retry');
  if (!await evaluate('document.activeElement.matches("#files-status + button[aria-disabled=true]")')) {
    throw new Error('Retry lost keyboard focus while checking files');
  }
  await press('Enter', 13);
  await checkPage('pending file retry');
  if (await evaluate('window.fileRetries') !== 1) throw new Error('Retry duplicated a pending request');
  await evaluate('window.failFiles()');
  await text('#files-status.error', 'original files');
  await visible('#files-status + button:focus:not([aria-disabled=true])');
  await press(' ', 32);
  await visible('#older-files');
  await visible('#files .file-link:focus');
  await click('#older-files');
  await text('#files-status.error', 'original files');
  if (await evaluate('document.querySelectorAll("#files .file-link").length') !== 1) {
    throw new Error('Failed pagination removed the first file');
  }
  await evaluate('document.querySelector("#files-status + button").focus()');
  await press(' ', 32);
  await until('window.linkCount > 1 && document.querySelectorAll("#files .file-link").length === window.linkCount', 'recovered file page');
  await visible('#files > :nth-child(2) .file-link:focus');
  await evaluate('window.releaseLogbook()');
  await text('#entries-status.error', 'logbook entries');
  await evaluate('document.querySelector("#entries-status + button").focus()');
  await press('Enter', 13);
  await text('#entries', 'Nothing recorded');
  await visible('#entries:focus');
  if (await evaluate('document.querySelector(".error[role=status], #status:not(:empty), #older-files:not([hidden])") !== null')) {
    throw new Error('Vehicle retained a failed section after retry');
  }
  await checkPage('recovered vehicle sections');

  // Unlike an offline wake, a changed role or rejected session must lock.
  for (const [code, message] of [[200, 'permissions changed'], [401, 'session ended']]) {
    await evaluate(`{
      const send = window.fetch;
      window.fetch = async (path, options) => path === '/api/v1/me'
        ? Response.json({role: 'viewer'}, {status: ${code}}) : send(path, options);
      document.dispatchEvent(new Event('visibilitychange'));
    }`);
    await visible('#continue');
    await text('#status', message);
    if (await evaluate('!!document.querySelector("main > *, #identity > *, #workspace > *")')) {
      throw new Error('Private content survived an account change');
    }
    await navigate(vehicle);
    await text('#vehicle', 'Test coupe');
  }
}

async function failDownload() {
  await visible('#files button');
  const href = await evaluate(`(async () => {
    const row = document.querySelector('#files .row');
    const link = row.querySelector('.file-link');
    const send = window.fetch;
    const path = '/api/v1/media/' + link.pathname.split('/').pop() + '/content';
    window.fetch = async (url, options) => url === path ? new Response(null, {status: 503}) : send(url, options);
    try {
      await row.querySelector('button').onclick();
      return link.href;
    } finally {
      window.fetch = send;
    }
  })()`);
  await visible('#status.error');
  return href;
}

async function checkDownloadRetry(href) {
  // Uploading another file rebuilt the rows. Find the original again.
  // Stop at the blob link so the synthetic file never reaches disk.
  if (!await evaluate(`(async () => {
    const click = HTMLAnchorElement.prototype.click;
    const files = [...document.querySelectorAll('#files .file-link')];
    const failed = ${JSON.stringify(href)};
    const first = files.find(link => link.href === failed);
    const second = files.find(link => link.href !== failed);
    const status = document.querySelector('#status');
    let downloads = 0;
    HTMLAnchorElement.prototype.click = function () {
      if (this.href.startsWith('blob:')) downloads++;
      else click.call(this);
    };
    try {
      if (!status.matches('.error:not(:empty)')) return false;
      await second.nextElementSibling.onclick();
      if (!status.matches('.error:not(:empty)')) return false;
      await first.nextElementSibling.onclick();
      return downloads === 2 && status.matches(':empty:not(.error)');
    } finally {
      HTMLAnchorElement.prototype.click = click;
    }
  })()`)) throw new Error('Download retry cleared the wrong page error');
}

async function checkOfflineWake() {
  // Keep the operator's scroll position, focus and values across a failed
  // account check and the next successful check on reconnect.
  const keptPlace = await evaluate(`(async () => {
    const input = document.querySelector('[name=cost]');
    input.focus({preventScroll: true});
    input.scrollIntoView({block: 'center', behavior: 'instant'});
    const top = scrollY;
    const send = window.fetch;
    const status = document.querySelector('#status');
    let checks = 0, reconnected;
    window.fetch = async (path, options) => {
      if (path !== '/api/v1/me') return send(path, options);
      if (++checks === 1) throw new TypeError('Offline');
      reconnected = send(path, options).then(async response => Response.json(await response.json(), {status: response.status}));
      return reconnected;
    };
    const frame = () => new Promise(resolve => requestAnimationFrame(resolve));
    const unchanged = () => scrollY === top && top > 0 && document.activeElement === input &&
      !status.textContent && !status.classList.contains('error') && input.value === '34.29';
    document.dispatchEvent(new Event('visibilitychange'));
    await frame();
    if (checks !== 1 || !unchanged()) return false;
    window.dispatchEvent(new Event('online'));
    const response = await reconnected;
    await frame();
    window.fetch = send;
    return checks === 2 && response?.ok && unchanged();
  })()`);
  if (!keptPlace) throw new Error('Offline wake or reconnect disturbed the fillup');
  await checkPage('offline fillup recovery');
}

async function checkFuelHistory() {
  await checkVehicleRecovery();
  await text('#last-fill', 'US gal');
  await text('#last-fill', 'USD');
  await checkPage('vehicle with fuel');
  await checkActivity();
  await click('#fuel-history');
  await visible('#older-fills');
  await text('#context', 'Test coupe');
  await visible('#switcher .thumb img');
  if (!await evaluate(`document.querySelectorAll('#fills details').length === 50 &&
    document.querySelector('#fills summary').textContent.includes('mi') &&
    !performance.getEntriesByType('resource').some(r => r.name.includes('/odometer-readings'))`)) {
    throw new Error('Expected one page of fillups with linked mileage');
  }
  await checkPage('fuel history');
  await evaluate(failOnce('/fuel-fills?offset='));
  await evaluate('document.querySelector("#older-fills").focus()');
  await press('Enter', 13);
  await visible('#fuel-status.error + button:focus');
  if (await evaluate('document.querySelectorAll("#fills details").length') !== 50) {
    throw new Error('Failed pagination lost earlier fillups');
  }
  await checkPage('interrupted fuel history');
  await press('Enter', 13);
  await visible('#fills details:nth-child(51) summary:focus');
  await press(' ', 32);
  await visible('#fills details:last-child[open]');
  await text('#fills details:last-child', 'Earlier receipt');
  if (!await evaluate(`document.querySelector('#older-fills').hidden &&
    document.querySelector('#fills details:last-child summary').textContent.includes('imp gal') &&
    document.querySelector('#fills details:last-child summary').textContent.match(/—/g)?.length === 4`)) {
    throw new Error('Unknown fillup values or pagination changed');
  }
  await checkPage('older fillup');
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: failOnce('/fuel-fills?offset=0', 'GET', true)
  });
  await click('#log-fillup');
  await visible('#fillup');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await text('#baseline', 'Checking recent');
  await input('#reading', '12250');
  await click('.fill-options summary');
  await input('[name=currency]', 'CAD');
  await evaluate('window.releaseRequest()');
  await text('#history-status.error[role=status]', 'Could not check recent fillups');
  if (await evaluate(`document.querySelector('#baseline').textContent.includes('No earlier') ||
    document.querySelector('#trip').value !== '—' || document.querySelector('#purchase').disabled`)) {
    throw new Error('Unavailable history looked empty or blocked entry');
  }
  await checkPage('unavailable recent fuel history');
  await evaluate('document.querySelector("#history-status + button").focus()');
  await press('Enter', 13);
  await text('#trip', '250 mi');
  await visible('#reading:focus');
  await until('document.querySelector("#history-status:empty:not(.error)") && document.querySelector("#history-status + button").hidden', 'cleared fillup retry');
  await text('#money-unit', 'CAD');
  await text('#pump-unit', 'US gal');
  await checkPage('log fillup');
  const opened = await evaluate(selector('#when time') + '.dateTime');
  await click('#when');
  await visible('#edit-time[open]');
  await checkPage('date correction');
  await press('Escape', 27);
  if (await evaluate(selector('#when time') + '.dateTime') !== opened) throw new Error('Cancel changed stop time');
  await click('#when');
  await input('[name=day]', '2025-11-30');
  await evaluate(`document.querySelector('[name=day]').dispatchEvent(new Event('change'))`);
  await click('#edit-time .primary');
  await text('#baseline', 'Same-day');
  await click('#when');
  await input('[name=day]', '2025-12-02');
  await input('[name=clock]', '13:10');
  await input('[name=offset]', '-06:00');
  await click('#edit-time .primary');
  await until(selector('#when time') + '.dateTime === "2025-12-02T13:10:00-06:00"', 'manual timestamp');
  await text('#draft-state', 'Draft saved');
  await click('#discard-draft');
  await until('!document.querySelector("#discard-draft")?.offsetWidth', 'discarded time adjustment');
  await visible('#fillup');
  if (!await evaluate(`import('/app/fill-draft.js').then(async ({openDraft, hasDraft}) => {
    async function stale(tab) {
      try {
        await tab.save({photos: [], submission: {key: crypto.randomUUID()}});
        return false;
      } catch (error) {
        if (!error.message.includes('another tab')) throw error;
        return true;
      }
    }
    const first = await openDraft('one', 'car');
    const second = await openDraft('one', 'car');
    const idle = await openDraft('one', 'car');
    await first.save({photos: []});
    if (!await hasDraft('one', 'car') || await hasDraft('two', 'car') || await hasDraft('one', 'van')) return false;
    if (!await stale(second)) return false;
    await first.save(null);
    if (await hasDraft('one', 'car') || !await stale(idle)) return false;
    const fresh = await openDraft('one', 'car');
    const other = await openDraft('one', 'car');
    if (fresh.draft || other.draft) return false;
    const photo = {key: crypto.randomUUID(), file: new Blob(['photo'])};
    await fresh.save({photos: [photo]});
    const restored = await openDraft('one', 'car');
    if (await restored.draft.photos[0].file.text() !== 'photo') return false;
    await restored.save(null);
    return !await hasDraft('one', 'car') && await stale(other);
  })`)) failures.add('Fillup draft isolation failed after clearing a draft');
  await click('#cancel-fillup');
  await text('#vehicle', 'Test coupe');
  await visible('#files .file-link img');
}

// Synthetic JPEG APP1. The camera recorded Jan 2 at 23:12:04 -06:00,
// 0.5 north, 1.25 west, 4.25 m accuracy, -3.5 m elevation and 12.5 °C.
const pumpExif = '/+EBFkV4aWYAAElJKgAIAAAAAgBphwQAAQAAACYAAAAliAQAAQAAAFAAAAAAAAAAAwADkAIAFAAAAKoAAAARkAIABwAAAL4AAAAAlAoAAQAAAMYAAAAAAAAABwABAAIAAgAAAE4AAAACAAUAAwAAAM4AAAADAAIAAgAAAFcAAAAEAAUAAwAAAOYAAAAFAAEAAQAAAAEAAAAGAAUAAQAAAP4AAAAfAAUAAQAAAAYBAAAAAAAAMjAyNjowMTowMiAyMzoxMjowNAAtMDY6MDAAABkAAAACAAAAAAAAAAEAAAAeAAAAAQAAAAAAAAABAAAAAQAAAAEAAAAPAAAAAQAAAAAAAAABAAAABwAAAAIAAAARAAAABAAAAA==';

// Feed the real renderer and its worker a synthetic vector tile with one
// building covering the entire tile. External DNS stays disabled.
const tiles = 'https://tiles.openfreemap.org';
function serveMap({requestId, request}) {
  const headers = Object.keys(request.headers).map(name => name.toLowerCase());
  if (headers.some(name => ['referer', 'cookie', 'authorization', 'x-shadetree-session'].includes(name))) {
    failures.add('Private headers sent to the map provider');
  }
  const metadata = request.url === tiles + '/planet';
  if (!metadata && !/^\/test\/\d+\/\d+\/\d+\.pbf$/.test(new URL(request.url).pathname)) {
    failures.add('Unexpected map resource');
  }
  const body = metadata ? Buffer.from(JSON.stringify({
    tilejson: '3.0.0', tiles: [tiles + '/test/{z}/{x}/{y}.pbf'], maxzoom: 14
  })).toString('base64') : 'GiMKCGJ1aWxkaW5nEhIYAyIOCQAAGoBAAACAQP8/AA8ogCB4Ag==';
  call('Fetch.fulfillRequest', {requestId, responseCode: 200, body, responseHeaders: [
    {name: 'Access-Control-Allow-Origin', value: '*'},
    {name: 'Content-Type', value: metadata ? 'application/json' : 'application/x-protobuf'}
  ]});
}

async function mapped(page, overlay) {
  await visible('.mapped .map-credit a');
  await until(`(() => {
    const base = document.querySelector('.mapped .streets canvas')?.getBoundingClientRect();
    const pin = ${selector(overlay)}.getBoundingClientRect();
    const credit = document.querySelector('.mapped .map-credit').getBoundingClientRect();
    return base && ['x', 'y', 'width', 'height'].every(k => Math.abs(base[k] - pin[k]) < 1) &&
      pin.bottom <= credit.top && document.querySelectorAll('.streets').length === 1;
  })()`, page + ' alignment');
  await checkPage(page);
}

async function checkStreets() {
  if (await evaluate("!!document.querySelector('.streets') || performance.getEntriesByType('resource').some(r => r.name.includes('maplibre'))")) {
    throw new Error('Loaded street tiles before a location was available');
  }
  await call('Fetch.enable', {patterns: [{urlPattern: tiles + '/*'}]});
  await click('#here');
  await mapped('location preview', '#map canvas');
  await touch('touchStart', '#map');
  await touch('touchEnd');
  await mapped('street editor', '.local-map');
  await text('#map-scale', '120 m across');
  await press('ArrowRight', 39);
  await text('#pin', '4 m from original');
  await click('#closer');
  await text('#map-scale', '60 m across');
  const point = await evaluate(`(() => {
    const r = document.querySelector('.local-map').getBoundingClientRect();
    return {x: r.left + r.width * .75, y: r.top + r.height / 2};
  })()`);
  await touch('touchStart', '.local-map');
  await call('Input.dispatchTouchEvent', {type:'touchMove', touchPoints:[point]});
  await touch('touchEnd');
  await text('#pin', '11 m from original');
  await press('Escape', 27);
  await mapped('cancelled position', '#map canvas');
  await text('#device', 'Device ±7 m');
  await click('#clear-fix');
  await until("!document.querySelector('.streets')", 'release street map');
  await call('Fetch.disable');
}

async function checkPhotoDraft() {
  await call('Browser.grantPermissions', {origin, permissions: ['geolocation']});
  await call('Emulation.setGeolocationOverride', {latitude: 0.5001, longitude: -1.25, accuracy: 7});
  await checkStreets();
  // The provider is now unreachable. Pin editing must still work.
  await click('#here');
  await text('#device', '±7 m');
  await text('#stations', 'Example Stop');
  await text('#device', '11 m from Example Stop');
  await click('.nearby summary');
  await text('#stations', 'Premium');
  await checkPage('nearby stops');
  await click('#stations button');
  if (await evaluate(selector('[name=station]') + '.value') !== 'Example Stop') throw new Error('Station suggestion lost');
  await click('#map');
  await visible('#edit-position[open] canvas:focus');
  await press('ArrowRight', 39);
  await text('#pin', '4 m from original');
  await click('#closer');
  await text('#map-scale', '10 m per square');
  await checkPage('adjust location');
  await click('#place');
  await text('#device', 'Manual pin');
  if (await evaluate(`document.querySelector('#device').textContent.includes('±')`)) throw new Error('Pin retained GPS accuracy');
  await click('#clear-fix');
  await text('#device', 'No location yet');
  await click('#here');
  await text('#device', '±7 m');
  await evaluate(`(async () => {
    const file = await new Promise(resolve => document.createElement('canvas').toBlob(resolve, 'image/jpeg'));
    const tags = Uint8Array.from(atob('${pumpExif}'), b => b.charCodeAt(0));
    const transfer = new DataTransfer();
    transfer.items.add(new File([file.slice(0, 2), tags, file.slice(2)], 'pump.jpg', {type:'image/jpeg'}));
    const picker = document.querySelector('#camera');
    picker.files = transfer.files;
    picker.dispatchEvent(new Event('change'));
  })()`);
  if (!await evaluate(`import('/app/photo-data.js').then(async ({photoData}) => {
    const bytes = atob('${pumpExif}').replace('-06:00', '  :  ');
    const tags = Uint8Array.from(bytes, b => b.charCodeAt(0));
    const {date} = await photoData(new Blob([new Uint8Array([255, 216]), tags, new Uint8Array([255, 217])]));
    return date.filled_on === '2026-01-02' && !date.time_zone && !date.filled_at;
  })`)) throw new Error('Photo without an offset acquired a time zone');
  await text('#latest-photo', '1 photo');
  await click('#latest-photo');
  await text('#metadata', 'Jan 2, 2026');
  await text('#metadata', '11:12:04');
  await text('#metadata', 'UTC-06:00');
  await text('#metadata', '0.5, -1.25 ±4.25 m');
  await text('#metadata', '-3.5 m');
  await text('#metadata', '12.5 °C');
  await checkPage('pump photo');
  await press('Escape', 27);
  await evaluate(`(async () => {
    const transfer = new DataTransfer();
    for (const color of ['gray', 'teal', 'orange', 'navy']) {
      const canvas = document.createElement('canvas');
      const context = canvas.getContext('2d');
      context.fillStyle = color;
      context.fillRect(0, 0, 300, 150);
      const file = await new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg'));
      transfer.items.add(new File([file], color + '.jpg', {type:'image/jpeg'}));
    }
    const picker = document.querySelector('#library');
    picker.files = transfer.files;
    picker.dispatchEvent(new Event('change'));
  })()`);
  await visible('#photos button:nth-child(5)');
  await checkPage('five thumbnails');
  await click('#photos button:nth-child(5)');
  await text('#metadata', 'No usable photo data');
  await click('#remove-photo');
  await text('#photo-count', '4');
  await checkPage('four thumbnails');
  await click('#clear-fix');
  await visible('#use-photo');
  await evaluate(`navigator.geolocation.getCurrentPosition = callback => { window.gpsReply = callback; }`);
  await click('#here');
  await text('#device', 'Finding');
  await click('#use-photo');
  await evaluate(`window.gpsReply({coords:{latitude:1, longitude:2, accuracy:10}})`);
  await text('#device', 'Photo ±4.25 m');
  await click('#clear-fix');
  await click('#here');
  await evaluate(`window.gpsReply({coords:{latitude:0.5001, longitude:-1.25, accuracy:7}})`);
  await text('#device', 'Device ±7 m');
  await click('#photos button');
  if (await evaluate(`!!document.querySelector('#metadata :checked')`)) throw new Error('EXIF changed device choices');
  await text('#device', '±7 m');
  for (let i = 1; i <= 3; i++) await click('#metadata label:nth-of-type(' + i + ') input');
  await click('#close-photo');
  await text('#device', 'Photo ±4.25 m');
  await text('#temp-value', '12.5 °C');
  await text('#draft-state', 'Draft saved');
  await click('#cancel-fillup');
  await text('#log-fillup', 'Resume');
  await click('#log-fillup');
  await visible('#fillup');
  await text('#draft-state', 'restored');
  await click('#photos button');
  if (!await evaluate(`document.querySelectorAll('#metadata :checked').length === 3 &&
      document.querySelector('#when time').dateTime === '2026-01-02T23:12:04-06:00' &&
      document.querySelector('[name=reading]').value === '0' &&
      document.querySelectorAll('#photos button').length === 4`)) throw new Error('Wrong fillup draft or photo choices');
  await click('#close-photo');
  for (let i = 4; i > 2; i--) {
    await click('#photos button:nth-child(' + i + ')');
    await click('#remove-photo');
  }
  await checkPage('restored photo draft');
}

async function checkFuelEntry() {
  await visible('#log-fillup');
  const vehicle = await evaluate('location.pathname');
  await touch('touchStart', '#log-fillup');
  await touch('touchEnd');
  await visible('#fillup');
  await text('#pump-unit', 'US gal');
  if (!await evaluate(`(() => {
    const f = document.querySelector('#fillup').elements;
    return Math.abs(Date.now() - Date.parse(document.querySelector('#when time').dateTime)) < 60000 &&
      !document.querySelector('.fill-options').open && !f.volume.value && !f.reading.value && !f.cost.value &&
      f.volume_unit.value === 'gal_us' && f.currency.value === 'USD' && f.unit.value === 'mi';
  })()`)) throw new Error('Unexpected prior fill defaults');
  await checkPage('phone log fillup');
  if (!await evaluate(`['#camera','#library','#here'].every(css =>
    document.querySelector(css).getBoundingClientRect().bottom < innerHeight / 2 + 20)`)) {
    throw new Error('Quick actions are out of reach before filling');
  }
  await input('[name=reading]', '12228');
  await text('#trip', '228 mi');
  if (!await evaluate(`import('/app/fill-checks.js').then(({tripCheck}) => {
    const date = {filled_on:'2026-01-02', filled_at:'2026-01-02T10:00:00Z'};
    const earlier = {filled_on:'2026-01-02', filled_at:'2026-01-02T08:00:00Z',
      odometer_reading:{observed_on:'2026-01-02', unit:'mi', reading:100}};
    const later = {...earlier, filled_at:'2026-01-02T11:00:00Z'};
    return tripCheck([later, earlier], date, 'km', 170.9344).trip === '10 km' &&
      !tripCheck([later], date, 'km', 170).trip &&
      !tripCheck([{...earlier, odometer_reading:null}, earlier], date, 'mi', 150).trip &&
      !tripCheck([{...earlier, filled_at:null}], date, 'mi', 150).trip;
  })`)) throw new Error('Trip compared an ambiguous, missing or future reading');
  if (!await evaluate(`import('/app/fill-checks.js').then(({tripCheck}) => {
    const fill = (day, reading, time) => {
      const filled_on = '2026-01-0' + day;
      return {filled_on, filled_at: time && filled_on + 'T' + time,
        odometer_reading: {observed_on: filled_on, unit: 'mi', reading}};
    };
    const recent = [fill(7, 650), fill(6, 550), fill(5, 450), fill(4, 350)];
    const tied = [fill(3, 340, '08:00:00Z'), fill(3, 330, '02:00:00-06:00')];
    const check = fills => tripCheck(fills, {filled_on:'2026-01-08'}, 'mi', 800);
    // Three reliable 100 mi trips. Counting the three short intervals
    // around the tie would bring the median to 55 and flag a 150 mi trip.
    const result = check([...recent, ...tied, fill(2, 320)]);
    const timed = [fill(3, 250, '08:00:00Z'), fill(3, 150, '07:00:00Z')];
    return !result.warning && result.baseline.includes('Typical trip 100 mi') &&
      !check([...recent.slice(1), ...tied, fill(2, 320)]).baseline.includes('Typical trip') &&
      check([recent[3], ...timed, fill(2, 50)]).baseline.includes('Typical trip 100 mi') &&
      !check(tied).trip;
  })`)) failures.add('Tied fillups changed the trip estimate or warning');
  await text('#baseline', '200 mi');
  // Tap from the initial viewport. Forcing the already visible grade to
  // the center scrolls the back link partway behind the sticky header.
  await touch('touchStart', '#grade-hint');
  await touch('touchEnd');
  await text('#grade-value', 'Premium');
  await click('[aria-controls=temp-edit]');
  await input('[name=temperature]', '68');
  await input('[name=temp_unit]', 'F');
  await click('[aria-controls=temp-edit]');
  await text('#temp-value', '68 °F');
  await input('[name=volume]', '10');
  await input('[name=cost]', '34.29');
  await text('#price', '3.429 USD/US gal');
  await checkPage('live fillup');
  await input('[name=reading]', '12900');
  await text('#trip-alert', 'Unusually long');
  await input('[name=reading]', '0');
  await text('#trip-alert', 'Below the previous');
  await checkPage('reading warning');
  await checkOfflineWake();
  await checkPhotoDraft();
  await click('#enter-totals');
  await visible('#volume:focus');
  await click('.fill-options summary');
  await input('[name=volume]', '25.1234');
  await input('[name=volume_unit]', 'L');
  await input('[name=cost]', '0');
  await input('[name=currency]', 'cad');
  await input('[name=unit]', 'km');
  await click('[name=partial]');
  // Return from the totals to the stop before opening its fields. Otherwise
  // focusing a field mid-scroll can strand a button under the fixed header.
  await evaluate("document.querySelector('.stop').scrollIntoView({block:'start'})");
  await click('[aria-controls=station-edit]');
  await input('[name=station]', 'Service stop with a long name');
  await click('[aria-controls=grade-edit]');
  await input('[name=fuel_grade]', 'Regular');
  await fill('[name=notes]', 'Paper receipt');
  await click('[name=fuel_economy_reset]');
  await checkPage('phone fillup details');

  // Lose the first reply after commit. A retry must use the original key.
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (url, options) => {
      const response = await send(url, options);
      if (url.endsWith('/fuel-fills') && options.method === 'POST' && response.ok) {
        window.fetch = send;
        throw new Error('lost reply');
      }
      return response;
    };
  }`);
  await click('#fillup [type=submit]');
  await text('#fill-status', 'Could not confirm');
  await navigate(origin + vehicle + '/fuel/new');
  await visible('#fillup');
  await text('#fillup [type=submit]', 'Retry save');
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (url, options) => {
      const response = await send(url, options);
      if (url.endsWith('/media-attachments') && options.method === 'POST' && response.ok) {
        window.fetch = send;
        throw new Error('lost attachment reply');
      }
      return response;
    };
  }`);
  await click('#fillup [type=submit]');
  await text('#fillup [type=submit]', 'Resume attachments');
  await navigate(origin + vehicle + '/fuel/new');
  await visible('#fillup');
  await text('#fillup [type=submit]', 'Resume attachments');
  await click('#fillup [type=submit]');
  await visible('#saved-fill a');
  await checkPage('saved fillup');
  if (!await evaluate(`Promise.all([import('/app/shell.js'), import('/app/fill-draft.js')])
    .then(async ([{read}, {hasDraft}]) => !await hasDraft((await read('me')).data.id, location.pathname.split('/')[3]))`)) {
    throw new Error('Saved fillup retained a draft');
  }
  await click('#saved-fill a');
  await visible('#fills summary');
  await click('#fills summary');
  await text('#fills details[open]', 'Paper receipt');
  await text('#fills .fill-files', 'pump.jpg');
  await text('#fills .fill-files', 'gray.jpg');
  if (await evaluate('document.querySelectorAll("#fills .file-link").length') !== 2) throw new Error('Duplicate receipt');
  await text('#fills summary', '0 km');
  await text('#fills summary', 'CAD/L');
  await text('#fills summary', 'Partial');
  await text('#fills summary', 'Reset');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const id = location.pathname.split('/')[3];
    const {data: {fills: [saved, previous]}} = await read('vehicles/' + id + '/fuel-fills');
    return saved.filled_on === '2026-01-02' && previous.filled_on === '2025-12-01' &&
      saved.cost === 0 && saved.volume === 25.1234 && saved.odometer_reading.reading === 0 &&
      saved.odometer_reading.unit === 'km' && saved.filled_at === '2026-01-03T05:12:04Z' &&
      saved.time_zone === '-06:00' && saved.currency === 'CAD' && saved.location_source === 'photo' &&
      saved.latitude === 0.5 && saved.longitude === -1.25 && saved.temperature_c === 12.5 &&
      saved.elevation_m === -3.5 && saved.location_accuracy_m === 4.25;
  })`)) throw new Error('Duplicate or incorrect fuel purchase');
  await checkPage('phone fuel history');
  await click('#vehicle-link');
  await text('#last-fill', 'CAD');
  if (await evaluate('location.pathname') !== vehicle) throw new Error('Wrong vehicle after fillup');
}

async function checkPicker() {
  await checkEdge();
  await visible('#switcher .mark');
  await visible('.toolbar .brand strong');
  await evaluate("document.querySelector('#avatar').focus()");
  await press(' ', 32);
  await visible('#user-menu:popover-open');
  await checkMenuAlignment();
  await checkPage('profile menu');
  await press('Escape', 27);
  await until('!document.querySelector(":popover-open")', 'dismissed profile menu');
  await evaluate("document.querySelector('#switcher').focus()");
  await click('#switcher');
  await visible('#picker .mark');
  await visible('#picker:popover-open .thumb img');
  await checkMenuAlignment();
  await checkPage('vehicle picker');
  if (!await evaluate(`[...document.querySelectorAll('#vehicles a')].every((link, i) =>
    link.href === document.querySelectorAll('#choices a')[i]?.href)`)) throw new Error('Picker order differs from fleet');
  await checkDrawer();
  await press('ArrowDown', 40);
  await visible('#picker a[aria-current]:focus');
  await press('End', 35);
  await visible('#choices a:last-child:focus');
  await press('Home', 36);
  await visible('#picker a[href="/"]:focus');
  await click('#choices a:has(img)');
  await text('#vehicle', 'Test coupe');
  await visible('#switcher .thumb img');
  await text('#context', 'Test coupe');
  if (!await evaluate(`document.querySelector('#switcher .thumb img').offsetWidth ===
    document.querySelector('#switcher .thumb').offsetWidth`)) throw new Error('Cropped header thumbnail');
  if (!await evaluate("document.title.startsWith('Test coupe · ')")) throw new Error('Vehicle title');
  const downloads = await evaluate(`performance.getEntriesByType('resource').filter(e =>
    e.name.includes('/api/v1/media/') && e.name.endsWith('/content')).length`);
  if (downloads !== 1) throw new Error('Expected one thumbnail download');
  await checkFuelHistory();
  await checkFilePage();
  await click('#switcher');
  await visible('#picker:popover-open #tune[aria-expanded=false]');
  await checkTint('All rows', 100, 'rgb(121, 77, 225)');
  await checkCurrentRow();
  await click('#tune');
  await click('#tint-mode');
  await checkTint('On hover', 63, 'rgb(171, 143, 236)');
  await profile('#site-link');
  await visible('.sections');
  await openSettingsPicker('Test coupe', '.thumb img');
  await visible('#choices [aria-current] .thumb img');
  if (await evaluate("performance.getEntriesByType('resource').filter(e => e.name.endsWith('/content')).length !== 1")) {
    throw new Error('Settings downloaded the selected thumbnail more than once');
  }
  await click('#choices a:not([aria-current])');
  await text('#vehicle', 'Test van');
  await visible('main');
  await text('#last-fill', 'No fillups');
  await text('#meter', 'Unknown');
  await text('#squawks', 'No open reports');
  await text('#recent-activity', 'No activity recorded');
  await checkPage('empty vehicle overview');
  await click('#last-work');
  await text('#activity-range', 'No matching records');
  await checkPage('empty vehicle timeline');
  await click('#vehicle-link');
  await text('#last-fill', 'No fillups');
  await click('#fuel-history');
  await text('#fills', 'No fillups');
  await checkPage('empty fuel history');
  await call('Emulation.setTimezoneOverride', {timezoneId: 'Asia/Kathmandu'});
  await click('#log-fillup');
  await visible('.fill-options[open] [name=volume_unit]');
  const arrival = await evaluate(selector('#when time') + '.dateTime');
  if (!arrival.endsWith('+05:45')) throw new Error('Lost device offset');
  await click('#when');
  await text('#time-source', 'Asia/Kat');
  await click('#cancel-time');
  await text('#distance-unit', 'km');
  await text('#baseline', 'No earlier fillup');
  await checkPage('first fillup');
  await input('[name=volume_unit]', 'L');
  await input('[name=volume]', '32.5');
  await input('[name=reading]', '12643');
  await click('[aria-controls=temp-edit]');
  await input('[name=temp_unit]', 'F');
  await input('[name=temperature]', '32');
  await text('#draft-state', 'Draft saved');
  await call('Emulation.setTimezoneOverride', {timezoneId: 'America/Chicago'});
  await click('#cancel-fillup');
  await text('#log-fillup', 'Resume');
  const unavailable = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: failOnce('/fuel-fills?offset=0')
  });
  await click('#log-fillup');
  await text('#draft-state', 'restored');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier: unavailable.identifier});
  await text('#history-status', 'Could not check');
  await input('[name=volume]', '32.75');
  await text('#draft-state', 'Draft saved');
  await checkPage('manual entry without fuel history');
  await click('#fillup [type=submit]');
  await visible('#saved-fill a');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const {data: {fills: [fill]}} = await read('vehicles/' + location.pathname.split('/')[3] + '/fuel-fills');
    return Date.parse(fill.filled_at) === Date.parse(${JSON.stringify(arrival)}) &&
      ['Asia/Katmandu', 'Asia/Kathmandu'].includes(fill.time_zone) && fill.volume === 32.75 && fill.odometer_reading.unit === 'km' && fill.temperature_c === 0 && !fill.station &&
      !fill.fuel_grade && fill.latitude == null && fill.cost == null;
  })`)) throw new Error('Arrival time, optional fields or temperature changed');
  await call('Emulation.setTimezoneOverride', {timezoneId: ''});
  await security();
  await openSettingsPicker('Test van', '.thumb');
  await text('#switcher .thumb', 'Te');
  await click('#choices [aria-current]');
  await text('#vehicle', 'Test van');
  await click('#switcher');
  await click('#picker a[href="/"]');
  await atHome('#vehicles a');
}

async function checkAccent() {
  const picker = '#settings [type=color]';
  const matches = (background, ink) => `(() => {
    const style = getComputedStyle(document.querySelector('#settings .primary'));
    return style.backgroundColor === '${background}' && style.color === '${ink}';
  })()`;
  await input('#accent_color', '#abc');
  await visible('#accent_color:invalid');
  await input('#accent_color', '#FFFFEE');
  await until(matches('rgb(255, 255, 238)', 'rgb(0, 0, 0)'), 'pale accent preview');
  if (await evaluate(selector(picker) + '.value') !== '#ffffee') throw new Error('Hex did not change swatch');
  await input(picker, '#000000');
  await until(matches('rgb(0, 0, 0)', 'rgb(255, 255, 255)'), 'black accent preview');
  await click('#settings [type=reset]');
  await until(matches('rgb(31, 74, 56)', 'rgb(255, 255, 255)'), 'discarded accent preview');
  await input(picker, '#ffffee');
  if (await evaluate(selector('#accent_color') + '.value') !== '#ffffee') throw new Error('Swatch did not change hex');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) =>
    !(await read('site/settings')).data.accent_color)`)) throw new Error('Preview published an accent');
}

async function checkVehicleColor() {
  const picker = '#vehicle-color [type=color]';
  const open = async () => {
    await click('#edit-color');
    await visible('#vehicle-color[open] #display_color');
  };
  const save = async () => {
    await click('#vehicle-color .primary');
    await until('!document.querySelector("#vehicle-color").open', 'vehicle color saved');
  };
  const record = () => evaluate(`import('/app/shell.js').then(async ({read}) =>
    (await read('vehicles/' + location.pathname.split('/').pop())).data)`);
  const original = await record();
  if (!original.notes || !original.thumbnail_attachment_id) throw new Error('Expected full profile fixture');
  await open();
  await checkPage('vehicle color editor');
  await input(picker, '#000000');
  await click('#cancel-color');
  await open();
  if (await evaluate(selector(picker) + '.value') !== original.display_color) throw new Error('Color cancel');
  await input(picker, '#000000');
  await evaluate(failOnce('/api/v1/vehicles/', 'PUT', true));
  await evaluate(`{
    const submit = document.querySelector('#vehicle-color .primary');
    submit.focus();
    submit.click();
    submit.form.requestSubmit(submit);
  }`);
  await until('window.requestCount === 1', 'one pending save');
  await press('Escape', 27);
  await visible('#vehicle-color[open] form[inert]');
  if (await evaluate('window.requestCount') !== 1) throw new Error('Duplicate vehicle save');
  await evaluate('window.releaseRequest()');
  await visible('#vehicle-color .error');
  await visible('#vehicle-color .primary:focus');
  await checkPage('vehicle save failed');
  await save();
  await until('!!document.querySelector("#vehicle-color [role=status]:empty:not(.error)")', 'save error cleared');
  await click('#switcher');
  await visible('#choices .colored[aria-current]');
  if (await evaluate(`document.querySelector('#choices [aria-current]').style.getPropertyValue('--vehicle-color')`)
      !== '#000000') throw new Error('Picker lost black');
  await press('Escape', 27);
  await open();
  await click('#vehicle-color .color-field button');
  await save();
  const cleared = await record();
  if ('display_color' in cleared || await evaluate('!!document.querySelector("#choices .colored[aria-current]")')) {
    throw new Error('Color was not cleared');
  }
  await open();
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = 'vehicles/' + location.pathname.split('/').pop();
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, notes:'Concurrent edit'}});
  })`);
  await input('#display_color', '#AABBCC');
  await click('#vehicle-color .primary');
  await text('#vehicle-color [role=status]', 'changed');
  await click('#cancel-color');
  await open();
  await input('#display_color', original.display_color.toUpperCase());
  await save();
  if (JSON.stringify(await record()) !== JSON.stringify({...original, notes:'Concurrent edit'})) {
    throw new Error('Editing the display color changed another profile field');
  }
  if (await evaluate(selector('#note textarea') + '.value') !== 'A note from the workshop') {
    throw new Error('Color change discarded the note draft');
  }
}

async function checkAccountRefresh(manage) {
  // Let the disable commit, then fail the next list and detail reads.
  await evaluate(`{
    const send = window.fetch;
    let failList = true;
    window.fetch = async (path, options) => {
      if (options?.method === 'GET' && path === '/api/v1/admin/users' && failList) {
        failList = false;
        return new Response(null, {status: 503});
      }
      if (options?.method === 'GET' && path.startsWith('/api/v1/admin/users/')) {
        window.fetch = send;
        return new Response(null, {status: 503});
      }
      return send(path, options);
    };
  }`);
  await click('#toggle');
  await text('#users-status.error', 'account list');
  await click(manage);
  await visible('#status.error');
  await click('#users button:not([aria-label="Manage helper"])');
  await click('#close');
  await visible('#status.error');
  await visible('#users-status.error');
  await checkPage('interrupted account reads');
  await evaluate('document.querySelector("#users-status + button").focus()');
  await press(' ', 32);
  await text('#users', 'Disabled');
  await visible('#users button:focus');
  await visible('#status.error');
  await click(manage);
  await text('#toggle', 'Restore account');
  if (!await evaluate(`document.querySelector('#status:empty:not(.error)') &&
    document.querySelector('#users-status:empty:not(.error)') && document.querySelector('#users-status + button').hidden`)) {
    throw new Error('Account retries left stale errors');
  }
}

async function checkInitialFleetFailure() {
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: failOnce('/api/v1/vehicles?status=active')
  });
  await navigate(origin + '/');
  await text('#fleet-status.error', 'vehicle list');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await atHome('#fleet:enabled');
  await checkPage('unavailable active fleet');
  await fill('#fleet', 'retired');
  await evaluate('document.querySelector("#fleet").dispatchEvent(new Event("change"))');
  await text('#vehicles', 'Retired support truck');
  await checkPage('retired fleet without active list');
  await fill('#fleet', 'active');
  await evaluate('document.querySelector("#fleet").dispatchEvent(new Event("change"))');
  await text('#vehicles', 'Test coupe');
  await visible('#switcher');
}

async function checkRetired() {
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (path, options) => {
      if (path !== '/api/v1/vehicles?status=retired') return send(path, options);
      window.fetch = send;
      return new Response(null, {status: 503});
    };
  }`);
  await fill('#fleet', 'retired');
  await evaluate('document.querySelector("#fleet").dispatchEvent(new Event("change"))');
  await text('#fleet-status.error', 'vehicle list');
  if (!await evaluate(selector('#vehicles') + '.hidden')) throw new Error('Active fleet shown as retired');
  await checkPage('interrupted fleet');
  await evaluate('document.querySelector("#fleet-status + button").focus()');
  await click('#fleet-status + button');
  await text('#vehicles', 'Retired support truck');
  await visible('#vehicles a:focus');
  if (!await evaluate(`document.querySelector('#fleet-status:empty:not(.error)') &&
    document.querySelector('#status:empty:not(.error)') && document.querySelector('#fleet-status + button').hidden`)) {
    throw new Error('Fleet retained an error after retry');
  }
  await click('#vehicles a');
  await visible('main');
  await text('#context', 'Retired support truck');
  await fits('long vehicle name');
  await checkEdge();
  await click('#switcher');
  await text('#choices [aria-current] small', 'Retired');
  await checkCurrentRow();
  await visible('#choices .thumb img');
  await fits('retired vehicle picker');
  await profile('a[href="/app/preferences"]');
  await visible('.sections');
  await openSettingsPicker('Retired support truck', '.thumb');
  await text('#choices [aria-current] small', 'Retired');
  await click('#choices a:has(img)');
  await text('#vehicle', 'Test coupe');
  await visible('main');
  await profile('a[href="/app/preferences"]');
  await section('appearance');
  await openSettingsPicker('Test coupe', '.thumb img');
  await click('.masthead .brand');
  await atHome('#vehicles a');
}

const crop = '.image-editor[open]';
const saveCrop = () => click(crop + ' .primary');
const closeCrop = () => until('!' + selector(crop), 'image editor closed');

async function selectImage(css, width, height = width, dropJPEG = false) {
  await visible(css);
  await evaluate(`(async () => {
    const canvas = document.createElement('canvas');
    canvas.width = ${width};
    canvas.height = ${height};
    const context = canvas.getContext('2d');
    context.fillStyle = '#315b97';
    context.fillRect(0, 0, canvas.width / 2, canvas.height);
    context.fillStyle = '#e04016';
    context.fillRect(canvas.width / 2, 0, canvas.width / 2, canvas.height);
    const input = ${selector(css)};
    const transfer = new DataTransfer();
    if (${dropJPEG}) {
      // A full-size source may exceed the server's presentation limits.
      const jpg = await new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg'));
      transfer.items.add(new File([jpg, new Uint8Array(2 ** 21)], 'photo.jpg', {type: jpg.type}));
      input.dispatchEvent(new DragEvent('drop', {bubbles: true, cancelable: true, dataTransfer: transfer}));
    } else {
      context.clearRect(0, 0, canvas.width / 4, canvas.height);
      const png = await new Promise(resolve => canvas.toBlob(resolve));
      transfer.items.add(new File([png], 'picture.png', {type: png.type}));
      input.files = transfer.files;
      input.dispatchEvent(new Event('change'));
    }
  })()`);
  await visible(crop + ' canvas');
}

async function savePicture(size) {
  await selectImage('#profile-picture input', size);
  await saveCrop();
  await closeCrop();
  await text('#profile-picture [role=status]', 'Picture saved');
  if (!await evaluate(`['#avatar', '#profile-picture'].every(selector =>
    document.querySelector(selector + ' img')?.naturalWidth === ${size})`)) throw new Error('Missing updated picture');
}

async function checkInterruptedPicture() {
  // Lose one response after commit, then interrupt the next save before
  // it reaches the server. Only the latter should offer another PUT.
  await evaluate(`{
    const original = window.fetch;
    let writes = 0;
    window.fetch = async (path, options) => {
      if (path === '/api/v1/me/picture' && options.method === 'PUT') {
        writes++;
        if (writes === 1) {
          const response = await original(path, options);
          if (response.ok) throw new TypeError('Lost picture response');
          return response;
        }
        window.fetch = original;
        throw new TypeError('Interrupted picture upload');
      }
      return original(path, options);
    };
  }`);
  await selectImage('#picture-file', 32);
  await saveCrop();
  await closeCrop();
  await text('#profile-picture [role=status]', 'current picture');
  if (!await evaluate('document.querySelector("#avatar img")?.naturalWidth === 32')) {
    throw new Error('Lost response left the old picture visible');
  }
  await selectImage('#picture-file', 64);
  await saveCrop();
  await text(crop + ' .primary', 'Retry');
  await checkPage('interrupted profile picture');
  await saveCrop();
  await closeCrop();
  await text('#profile-picture [role=status]', 'Picture saved');
  if (!await evaluate('document.querySelector("#avatar img")?.naturalWidth === 64')) {
    throw new Error('Picture retry did not save the new crop');
  }

  // Stay offline through the follow-up read. The old version is unusable
  // until a page load can establish the current picture again.
  await evaluate(`{
    const original = window.fetch;
    window.fetch = async (path, options) => {
      if (path === '/api/v1/me/picture') throw new TypeError('Offline');
      return original(path, options);
    };
  }`);
  await selectImage('#picture-file', 72);
  await saveCrop();
  await closeCrop();
  await text('#profile-picture [role=status]', 'Reload');
  if (!await evaluate('document.querySelector("#picture-file").matches(":disabled")')) {
    throw new Error('Picture writes enabled without a confirmed version');
  }
  await navigate(origin + '/app/preferences/profile');
  await visible('#picture-file:enabled');
}

async function checkPictureEditor() {
  await visible('#profile-picture input:enabled');
  await evaluate(`{
    const input = document.querySelector('#picture-file');
    const transfer = new DataTransfer();
    transfer.items.add(new File(['invalid'], 'broken.png', {type:'image/png'}));
    input.files = transfer.files;
    input.dispatchEvent(new Event('change'));
  }`);
  await text(crop + ' [role=status]', 'could not open');
  await checkPage('invalid picture');
  await press('Escape', 27);
  await closeCrop();
  await selectImage('#picture-file', 24, 36);
  await click(crop + ' .cancel');
  await closeCrop();
  if (await evaluate('!!document.querySelector(".avatar img")')) throw new Error('Cancelled picture saved');

  await selectImage('#picture-file', 8064, 6048, true);
  await checkPage('profile crop');
  await input('#image-zoom', 200);
  await text(crop + ' output', '200%');
  await click(crop + ' .reset');
  await text(crop + ' output', '100%');
  await evaluate(selector(crop + ' canvas') + '.focus()');
  await press('ArrowLeft', 37);
  await saveCrop();
  await closeCrop();
  if (!await evaluate(`(() => {
    const image = document.querySelector('#avatar img');
    const context = document.createElement('canvas').getContext('2d');
    context.drawImage(image, 0, 0, 100, 100);
    return image.naturalWidth === 640 && image.naturalHeight === 640 &&
      context.getImageData(49, 50, 1, 1).data[0] > 200;
  })()`)) throw new Error('JPEG was not resized and positioned with the keyboard');
  await checkInterruptedPicture();
  await click('#profile-picture .danger');
  await text('#profile-picture [role=status]', 'Picture removed');
  if (!await evaluate(`!document.querySelector('.avatar img') && document.querySelector('#avatar').textContent ===
    document.querySelector('#person').textContent[0].toUpperCase()`)) throw new Error('Missing initial after removal');
  await savePicture(48);
  // An edit in another client must not be overwritten by the open form.
  await evaluate(`import('/app/shell.js').then(async ({request}) => {
    const current = await request('me/picture');
    await request('me/picture', {method: 'DELETE', version: current.headers.get('ETag')});
  })`);
  await selectImage('#picture-file', 32);
  await saveCrop();
  await text(crop + ' [role=status]', 'changed');
  await click(crop + ' .cancel');
  await closeCrop();
  await navigate(origin + '/app/preferences/profile');
  await visible('#profile-picture input:enabled');
  if (await evaluate('!!document.querySelector(".avatar img")')) throw new Error('Stale picture saved');
  await savePicture(96);
}

async function checkThumbnail() {
  const profile = () => evaluate(`import('/app/shell.js').then(async ({read}) =>
    (await read('vehicles/' + location.pathname.split('/').pop())).data)`);
  const before = await profile();
  await selectImage('#edit-thumbnail input', 2400, 1200, true);
  await checkPage('phone thumbnail crop');
  const canvas = crop + ' canvas';
  const point = await evaluate(`(() => {
    const r = ${selector(canvas)}.getBoundingClientRect();
    return {x:r.left + r.width * 0.8, y:r.top + r.height / 2};
  })()`);
  await touch('touchStart', canvas);
  await call('Input.dispatchTouchEvent', {type:'touchMove', touchPoints:[point]});
  await touch('touchEnd');
  await until(`(() => {
    const c = ${selector(canvas)};
    return c.getContext('2d').getImageData(c.width * 0.6, c.height / 2, 1, 1).data[0] < 100;
  })()`, 'touch crop repositioned');
  // Both a lost attachment receipt and a lost PUT response must be retryable.
  await evaluate(`{
    const original = window.fetch;
    let lostAttachment = false;
    window.fetch = async (path, options) => {
      const response = await original(path, options);
      if (!lostAttachment && path === '/api/v1/media-attachments' && response.ok) {
        lostAttachment = true;
        throw new TypeError('Lost attachment receipt');
      }
      if (options.method === 'PUT' && response.ok) {
        window.fetch = original;
        throw new TypeError('Lost profile response');
      }
      return response;
    };
  }`);
  for (let i = 0; i < 2; i++) {
    await saveCrop();
    await until(selector(crop + ' form') + '?.inert === false', 'thumbnail attempt');
    await text(crop + ' [role=status]', 'Could not confirm');
  }
  await saveCrop();
  await closeCrop();
  await text('#thumbnail-status', 'Thumbnail saved');
  await until(`['#switcher', '#choices [aria-current]'].every(s =>
    document.querySelector(s + ' .thumb img')?.naturalWidth === 512)`, 'refreshed thumbnail');
  const after = await profile();
  if (!after.thumbnail_attachment_id || after.thumbnail_attachment_id === before.thumbnail_attachment_id ||
      JSON.stringify(after) !== JSON.stringify({...before, thumbnail_attachment_id: after.thumbnail_attachment_id})) {
    throw new Error('Unexpected vehicle profile after thumbnail update');
  }
  if (await evaluate(selector('#note textarea') + '.value') !== 'A note from the workshop') {
    throw new Error('Thumbnail discarded note draft');
  }
  await text('#files', 'thumbnail.png');
  if (await evaluate("document.querySelectorAll('#files button').length") !== 6) throw new Error('Duplicate thumbnail');

  // A concurrent removal must not let this page silently install another crop.
  await selectImage('#edit-thumbnail input', 32);
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = 'vehicles/' + location.pathname.split('/').pop();
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, thumbnail_attachment_id:null}});
  })`);
  await saveCrop();
  await text(crop + ' [role=status]', 'thumbnail changed');
  await click(crop + ' .cancel');
  await closeCrop();
  if ((await profile()).thumbnail_attachment_id) throw new Error('Replaced concurrent thumbnail selection');
}

async function checkJoined() {
  if (!await evaluate(`(() => {
    const current = document.querySelector('.sections a[aria-current]');
    const pane = document.querySelector('.detail');
    return Math.abs(current.getBoundingClientRect().right - pane.getBoundingClientRect().left - 1) < 1 &&
      getComputedStyle(current).backgroundColor === getComputedStyle(pane).backgroundColor &&
      getComputedStyle(current).boxShadow === 'none';
  })()`)) throw new Error('Selected settings section does not join its pane');
}

// Check the settings breakpoint on both sides, including an editor with
// enough vehicles to scroll and a visible Undo button.
async function checkWidths() {
  for (const width of [320, 375, 672, 673, 768, 1024]) {
    await call('Emulation.setDeviceMetricsOverride', {width, height: 812, deviceScaleFactor: 1, mobile: false});
    await fits('vehicle order at ' + width);
    const wide = width > 672;
    if (!await evaluate(`innerWidth === ${width} &&
      !!document.querySelector('.sections').offsetWidth === ${wide} &&
      !!document.querySelector('.settings-home').offsetWidth !== ${wide} &&
      document.querySelector('.detail').offsetWidth > 0 &&
      [...document.querySelectorAll('#modes label, .order-row, .toolbar')].every(e => e.scrollWidth <= e.clientWidth)`)) {
      throw new Error('Clipped controls or incorrect settings layout at ' + width);
    }
    if (wide) await checkJoined();
  }
  await call('Emulation.setDeviceMetricsOverride', desktop);
}

// Reuse the real control outside the settings pane with a different option
// count. An inline chart inside the pane must keep its own dimensions.
async function checkComponents() {
  if (!await evaluate(`(() => {
    const group = document.querySelector('#modes').cloneNode(true);
    group.removeAttribute('id');
    group.lastElementChild.remove();
    for (const input of group.querySelectorAll('input')) input.name = 'sample';
    const chart = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    chart.setAttribute('width', '160');
    chart.setAttribute('height', '72');
    document.querySelector('.detail').append(chart);
    document.querySelector('main').append(group);
    const [a, b] = group.querySelectorAll('label');
    const ok = chart.getBoundingClientRect().width === 160 && chart.getBoundingClientRect().height === 72 &&
      a.offsetTop === b.offsetTop && Math.abs(a.offsetWidth - b.offsetWidth) <= 1 &&
      b.offsetWidth > .45 * group.clientWidth;
    group.remove();
    chart.remove();
    return ok;
  })()`)) throw new Error('Segmented controls or SVG sizing depend on the wrong container');
}

const grip = n => '#order-list li:nth-child(' + n + ') button';
const ordered = (n, name) => text('#order:not([inert]) #order-list li:nth-child(' + n + ') strong', name);
async function mode(value) {
  await click('#modes input[value=' + value + ']');
  await visible('#modes:enabled input[value=' + value + ']:checked');
}

async function checkOrder() {
  await section('vehicles');
  await checkJoined();
  await checkComponents();
  await ordered(1, 'Test van');
  await visible('#order-list .thumb img');
  if (await evaluate(`performance.getEntriesByType('resource').filter(e =>
    e.name.endsWith('/vehicles?status=active')).length !== 1`)) throw new Error('Expected one active fleet request');
  await checkPage('wide vehicle order');
  await evaluate('document.querySelector("#modes input:checked").focus()');
  await press('Tab', 9);
  await visible('#order-list:focus');
  await mode('alphabetical');
  await ordered(1, 'Test coupe');
  await text('#choices a:first-child', 'Test coupe');
  await mode('custom');
  await ordered(1, 'Test coupe');
  await ordered(3, 'Truck 0');
  await checkWidths();

  await click(grip(1));
  await click('#positions:popover-open button:last-child');
  await ordered(11, 'Test coupe');
  await text('#choices a:last-child', 'Test coupe');
  await click('#undo');
  await ordered(1, 'Test coupe');
  await text('#choices a:first-child', 'Test coupe');
  await evaluate(selector(grip(1)) + '.focus()');
  await press('ArrowDown', 40);
  await ordered(2, 'Test coupe');
  await visible(grip(2) + ':focus');
  await press('Home', 36);
  await ordered(1, 'Test coupe');

  const mouse = async (type, n) => {
    const point = await evaluate(`(() => {
      const rect = ${selector(grip(n))}.getBoundingClientRect();
      return {x: rect.x + rect.width / 2, y: rect.y + rect.height / 2};
    })()`);
    await call('Input.dispatchMouseEvent', {type, ...point, button: 'left', clickCount: 1,
      buttons: type === 'mouseReleased' ? 0 : 1});
    return point;
  };
  await mouse('mousePressed', 1);
  const point = await mouse('mouseMoved', 3);
  await visible('#order-list .lift');
  await call('Input.dispatchMouseEvent', {type: 'mouseReleased', ...point, button: 'left', clickCount: 1});
  await ordered(3, 'Test coupe');
  if (await evaluate('!!document.querySelector("#positions:popover-open")')) throw new Error('Drag opened position chooser');
  await mode('recent');
  await ordered(1, 'Test van');
  await mode('custom');
  await ordered(3, 'Test coupe');
  await click('.brand');
  await atHome('#vehicles a');
  await text('#vehicles a:nth-child(3)', 'Test coupe');
  await text('#choices a:nth-child(3)', 'Test coupe');
  // A retired vehicle retains its slot while the active fleet changes around it.
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const saved = (await read('me/preferences')).data;
    const retired = (await read('vehicles?status=retired')).data.vehicles[0].id;
    const ids = [...document.querySelectorAll('#vehicles a')].map(a => a.pathname.split('/').pop());
    ids.splice(1, 0, retired);
    return saved.appearance === 'dark' && saved.vehicle_sort === 'custom' &&
      JSON.stringify(ids) === JSON.stringify(saved.vehicle_order);
  })`)) throw new Error('Custom order lost hidden IDs, unranked vehicles or appearance');

  await profile('a[href="/app/preferences"]');
  await section('vehicles');
  await ordered(3, 'Test coupe');
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const {version} = await read('me/preferences');
    await request('me/preferences', {method: 'PATCH', version, value: {vehicle_sort: 'recent'}});
  })`);
  await click(grip(1));
  await click('#positions button:nth-child(2)');
  await text('#order-status', 'changed');
  await ordered(1, 'Test van');
  await text('#choices a:first-child', 'Test van');
}

async function checkTouchOrder() {
  await profile('a[href="/app/preferences"]');
  await text('#order-summary', 'Recent');
  await section('vehicles');
  await mode('custom');
  await ordered(3, 'Test coupe');
  await checkPage('phone vehicle order');
  const edge = await evaluate(`(() => {
    const rect = document.querySelector('#order-list').getBoundingClientRect();
    return {x: rect.right - 20, y: Math.min(rect.bottom, innerHeight) - 5};
  })()`);
  await touch('touchStart', grip(1));
  await call('Input.dispatchTouchEvent', {type: 'touchMove', touchPoints: [edge]});
  await until('document.querySelector("#order-list").scrollTop > 50', 'scroll during drag');
  await touch('touchCancel');
  await until('!document.querySelector("#order-list .lift")', 'cancelled drag');
  await evaluate('document.querySelector("#order-list").scrollTop = 0');
  await ordered(1, 'Test van');
  await touch('touchStart', grip(1));
  await touch('touchMove', grip(3));
  await visible('#order-list .lift');
  await touch('touchEnd');
  await ordered(3, 'Test van');

  // Confirm the drop persisted and start the tap in a fresh document.
  // A tap at the drop point can be suppressed as part of the drag.
  await click('.settings-home');
  await section('vehicles');
  await ordered(3, 'Test van');
  await visible(grip(3));
  await touch('touchStart', grip(3));
  await touch('touchEnd');
  await visible('#positions:popover-open');
  await checkPage('phone position chooser');
  await click('#positions button:first-child');
  await ordered(1, 'Test van');
  await mode('recent');
  await ordered(1, 'Test coupe');
  await click('.settings-home');
  await text('#order-summary', 'Recent');
}

async function checkPreferences() {
  await security();
  await text('#browsers', 'This browser');
  await text('#browsers', 'Shared');
  await text('#browsers', 'Safari on iPhone');
  await text('#passkeys', 'Passkey ·');
  await checkPage('preferences');

  await click('#browsers button');
  await fill('#label', '   ');
  await click('#rename .primary');
  await text('#rename [role=status]', 'Enter a name');
  await fill('#label', 'Lift 2');
  await fits('rename dialog');
  await click('#rename .primary');
  await text('#browsers', 'Lift 2');
  await click('#passkeys button');
  await fill('#label', 'Workshop key');
  await click('#rename .primary');
  await text('#passkeys', 'Workshop key');

  // Forget the cookie in the disposable profile, leaving the first session
  // active. Use the same passkey to sign in as a second browser.
  await call('Network.clearBrowserCookies');
  await call('Emulation.setUserAgentOverride', {userAgent: ''});
  await navigate(origin + '/');
  await atHome('#personal');
  await signin(true);
  await security();
  await text('#browsers > div:first-child', 'Personal');
  await text('#browsers > div:first-child', 'Chrome');
  await text('#browsers > div:last-child', 'Lift 2');
  await text('#passkeys', 'Workshop key');
  await click('[aria-label="Sign out Lift 2"]');
  await text('#status', 'Signed out Lift 2');
  await text('#access-summary', '1 browser · 1 passkey');
  await click('.masthead .brand');
  await atHome('#vehicles a');
  await security();
  await text('#browsers', 'This browser');
  if (await evaluate('document.querySelectorAll("#browsers > div").length') !== 1) throw new Error('Remote session retained');
  await text('#passkeys', 'Workshop key');
}

async function check() {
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
  await atHome('#personal');
  await navigate(invitation);
  await visible('#recovery');
  await text('form button', 'Create passkey');
  await checkPage('enrollment');
  if (await evaluate('!!location.hash')) throw new Error('Link remained visible');
  await signin();
  await visible('#vehicles .thumb img');
  // Keep this dashboard open across selections, as with opening links in new tabs.
  const keptBoth = await evaluate(`(() => {
    const links = [...document.querySelectorAll('#vehicles a')].slice(0, 2);
    for (const link of links) {
      link.addEventListener('click', event => event.preventDefault(), {once: true});
      link.dispatchEvent(new MouseEvent('click', {cancelable: true, ctrlKey: true}));
    }
    const key = Object.keys(localStorage).find(name => name.startsWith('shadetree.recent.'));
    const expected = links.reverse().map(link => link.pathname.split('/').pop());
    return links.length === 2 && localStorage.getItem(key) === JSON.stringify(expected);
  })()`);
  if (!keptBoth) throw new Error('Lost recent vehicle selections');
  // Another client selects recent order. Both surfaces should use the
  // history recorded on this device before that preference changed.
  await evaluate(`import('/app/shell.js').then(async ({request, read}) => {
    const {version} = await read('me/preferences');
    const [coupe, van] = (await read('vehicles?status=active')).data.vehicles;
    const [truck] = (await read('vehicles?status=retired')).data.vehicles;
    await request('me/preferences', {method: 'PATCH', version,
      value: {vehicle_sort: 'recent', vehicle_order: [coupe.id, truck.id, van.id]}});
  })`);
  await click('.masthead .brand');
  await text('#vehicles a', 'Test van');
  await visible('#vehicles .thumb img');
  await checkPicker();
  await profile('a[href="/app/preferences"]');
  await visible('.sections');
  await visible('#profile-picture');
  await openSettingsPicker('Fleet', '.mark');
  await click('#switcher');
  await checkPage('wide settings');
  await checkJoined();
  await checkPictureEditor();
  await section('appearance');
  await checkJoined();
  await click('#appearance input[value=dark]');
  await text('#theme-summary', 'Dark');
  await until('document.documentElement.style.colorScheme === "dark"', 'dark appearance');
  await checkOrder();
  await evaluate("localStorage.removeItem('shadetree.picker.tint')");
  await profile('#logout');
  await atHome('#personal');
  await call('Emulation.setDeviceMetricsOverride', {width: 375, height: 812, deviceScaleFactor: 1, mobile: true});
  await call('Emulation.setTouchEmulationEnabled', {enabled: true, maxTouchPoints: 5});
  await checkPage('sign-in');
  await text('form button', 'Sign in with a passkey');
  await click('#help summary');
  await fits('sign-in help');
  // Exercise label generation only. The underlying browser is still Chromium.
  await call('Emulation.setUserAgentOverride', {userAgent: 'Mozilla/5.0 (iPhone) Version/18.0 Mobile Safari/604.1'});
  await signin();
  await checkPage('fleet');
  await visible('#avatar img');
  if (!await evaluate(`document.querySelector('#avatar img').naturalWidth === 96 &&
    performance.getEntriesByType('resource').filter(e => e.name.endsWith('/me/picture')).length === 1`)) {
    throw new Error('Missing or duplicate profile picture after signing in again');
  }
  if (await evaluate('document.documentElement.style.colorScheme') !== 'dark') throw new Error('Lost appearance');

  await checkTouchPicker();
  await checkTintStorage();
  await checkInitialFleetFailure();
  await checkRetired();
  await checkTouchOrder();
  await checkPreferences();
  await profile('#site-link');
  await visible('.sections');
  await openSettingsPicker('Fleet', '.mark');
  await click('#switcher');
  if (await evaluate(selector('.detail') + '.offsetWidth')) throw new Error('Mobile index exposed detail');
  await section('accounts');
  await click('#add');
  await fill('[name=username]', 'helper');
  await fill('[name=role]', 'member');
  await click('#save');
  await text('#account-heading', 'helper');
  await checkPage('account editor');
  await fill('[name=display_name]', 'Helper');
  await fill('[name=role]', 'viewer');
  await click('#save');
  await text('#users', 'Helper');
  const manage = '[aria-label="Manage helper"]';
  await click(manage);
  await checkAccountRefresh(manage);
  await click('#toggle');
  await until('!document.querySelector("#editor").open && !document.querySelector("#users").textContent.includes("Disabled")', 'restored account');
  await click(manage);
  await click('#issue');
  await visible('#secret');
  await fits('link dialog');
  await click('#done');
  await click(manage);
  await click('#cancel');
  await until('!document.querySelector("#editor").open && !' + selector(manage) + '.parentElement.textContent.includes("Invited")', 'link cancellation');
  await click(manage);
  await click('#issue');
  await visible('#secret');
  const invite = await evaluate(selector('#secret') + '.value');
  await click('#done');

  await click('.settings-home');
  await section('identity');
  await visible('#settings');
  await checkPage('settings');
  await checkAccent();
  // Keep the save buttons above the artwork clear of the sticky toolbar.
  await evaluate('document.querySelector("#settings .actions").scrollIntoView()');
  await visible('#art .asset:not([inert]) input');
  await until('document.querySelectorAll("#art .asset:not([inert])").length === 4', 'workshop images');
  await fill('[name=name]', 'Test workshop');
  const logo = '#art .asset:nth-child(2)';
  await selectImage(logo + ' input', 2400, 600, true);
  await checkPage('phone logo crop');
  await saveCrop();
  await closeCrop();
  await selectImage('#art input', 16, 32);
  await saveCrop();
  await closeCrop();
  await checkPage('unpublished artwork');
  await click('#art .primary');
  await text('#art', 'published');
  await until('document.querySelector("#switcher .mark").naturalWidth === 16', 'header mark');
  if (!await evaluate(`(() => {
    const context = document.createElement('canvas').getContext('2d');
    context.drawImage(document.querySelector('#switcher .mark'), 0, 0);
    return context.getImageData(0, 0, 1, 1).data[3] === 0 && context.getImageData(9, 0, 1, 1).data[3] === 255;
  })()`)) throw new Error('Workshop mark lost transparency');
  // The newly inherited mark changes the logo's ETag while its draft stays put.
  await visible(logo + ' .primary');
  await until(selector(logo + ' img') + '.naturalWidth === 16', 'inherited mark with a staged logo');
  await click(logo + ' .primary');
  await text(logo, 'published');
  await until(selector(logo + ' img') + '.naturalWidth === 2048 && ' +
    selector(logo + ' img') + '.naturalHeight === 512', 'published logo proportions');
  await click(logo + ' [type=button]');
  await text(logo, 'reset');
  await click('#art [type=button]');
  await text('#art .asset:first-child', 'reset');
  await click('#settings .primary');
  await text('.brand', 'Test workshop');
  await visible('#settings');
  await until(`document.querySelector('meta[name=theme-color]').content === '#ffffee' &&
    getComputedStyle(document.querySelector('#settings .primary')).color === 'rgb(0, 0, 0)'`, 'saved accent');
  await click('#settings .color-field button');
  await click('#settings .primary');
  await until(`document.querySelector('meta[name=theme-color]')?.content === '#1f4a38'`, 'cleared accent');
  await visible('#settings');
  await click('.settings-home');
  await section('contact');
  const contactEmail = '#settings input[name=email][type=email][data-1p-ignore]';
  await fill(contactEmail, 'workshop@example.com');
  await click('#settings .primary');
  await text('#settings [role=status]', 'saved');
  await click('.settings-home');
  await section('defaults');
  await fill('[name=registration_warning_days]', '0');
  await click('#settings .primary');
  await text('#settings [role=status]', 'saved');
  if (await evaluate(selector('[name=registration_warning_days]') + '.value') !== '0') throw new Error('Lost zero');
  await fill('[name=registration_warning_days]', '');
  await click('#settings .primary');
  await text('#settings [role=status]', 'saved');
  await click('.settings-home');
  await section('contact');
  if (await evaluate(selector(contactEmail) + '.value') !== 'workshop@example.com') throw new Error('Lost workshop email');
  await click('.settings-home');
  await section('identity');
  // Simulate a second administrator editing the settings after this page loaded.
  await evaluate(`import('/app/shell.js').then(async ({request, read}) => {
    const {version} = await read('site/settings');
    await request('site/settings', {method: 'PATCH', version, value: {short_name: 'Bay'}});
  })`);
  await fill('[name=short_name]', 'Conflict');
  await click('#settings .primary');
  await text('#settings [role=status]', 'changed');
  await click('.masthead .brand');
  await until('document.querySelector("meta[name=application-name]")?.content === "Bay"', 'preserved concurrent settings');
  await atHome('#vehicles a');
  await visible('.toolbar .brand span');
  await text('.toolbar .brand span', 'Bay');
  if (await evaluate('document.querySelector(".toolbar .brand strong").offsetWidth')) throw new Error('Long name on phone');
  await click('#vehicles a');
  await checkPhoneActivity();
  await checkFuelEntry();
  await click('#write');
  await fill('[name=occurred_on]', '2026-01-05');
  await fill('[name=body]', 'A note from the workshop');
  await click('#customize');
  await checkVehicleColor();
  await checkThumbnail();
  await click('#note button');
  await text('#entries', 'A note from the workshop');

  // Linux Chromium can suppress the next tap after the crop drag. Start
  // the upload in a fresh document and tap the new rows without reloading.
  const car = await evaluate('location.href');
  await navigate(car);
  await click('#write[aria-expanded=false]');
  await text('#entries', 'A note from the workshop');
  await click('#attach');
  await checkPage('vehicle');
  await evaluate(`{
    const transfer = new DataTransfer();
    for (const n of ['a', 'b']) transfer.items.add(new File([n], n + '.txt', {type: 'text/plain'}));
    // The test renderer accepts the PDF signature even with generic upload metadata.
    transfer.items.add(new File([${JSON.stringify(samplePDF())}], 'receipt.bin', {type: 'application/octet-stream'}));
    document.querySelector('#upload input').files = transfer.files;
    // Lose the first success response after the server saved the attachment.
    const original = window.fetch;
    window.fetch = async (path, options) => {
      const response = await original(path, options);
      if (path === '/api/v1/media-attachments' && response.ok) {
        window.fetch = original;
        throw new TypeError('Simulated interruption');
      }
      return response;
    };
  }`);
  await click('#upload button');
  await text('#upload [role=status]', 'Retry');
  await text('#files', 'a.txt');
  const failedDownload = await failDownload();
  await click('#upload button');
  await text('#files', 'receipt.bin');
  await text('#files', 'b.txt');
  await text('#files', 'a.txt');
  if (await evaluate("document.querySelectorAll('#files button').length") !== 9) throw new Error('Duplicate attachment');
  await checkDownloadRetry(failedDownload);
  await tapAttachment('b.txt');
  await text('#preview-status', 'No preview');
  await visible('#download');
  await checkPage('phone file without preview');
  await navigate(car);
  await visible('#files .file-link');
  await tapAttachment('receipt.bin');
  await checkPDF();
  await navigate(car);
  await visible('#files .file-link');
  await click('#switcher');
  await click('#tune');
  await visible('#picker-drawer:not([inert]) #tint');
  await until('document.querySelector("#picker-drawer").offsetHeight >= 63', 'touch slider');
  await touch('touchStart', '#tint');
  await touch('touchEnd');
  await until('document.querySelector("#tint").valueAsNumber === 50', 'touch tint adjustment');
  await profile('#logout');
  await atHome('#personal');
  await text('.brand', 'Test workshop');
  await call('Emulation.setUserAgentOverride', {userAgent: 'Unknown test browser'});
  await navigate(invite);
  await visible('#recovery');
  await text('form button', 'Create passkey');
  await signin();
  await text('#role', 'Viewer');
  if (await evaluate('!!document.querySelector("#avatar img")')) throw new Error('Previous account picture persisted');
  // Device tint survives a change of account. The viewer uses the light canvas.
  await click('#switcher');
  await checkTint('All rows', 50, 'rgb(188, 166, 240)');
  await profile('a[href="/app/preferences"]');
  await section('vehicles');
  await text('#order-summary', 'Alphabetical');
  await mode('recent');
  await ordered(1, 'Test coupe');
  await click('.settings-home');
  await text('#order-summary', 'Recent');
  await section('profile');
  await savePicture(128);
  await checkPage('viewer profile picture');
  await security();
  await visible('#avatar img');
  await text('#browsers', 'Shared');
  await text('#browsers', 'Web browser');
  await text('#passkeys', 'Used for this sign-in');
  if (await evaluate('document.querySelector("main").textContent.includes("Workshop key")')) throw new Error('Another account’s passkey shown');
  await click('.masthead .brand');
  await atHome('#vehicles a');
  if (!await evaluate(selector('#site-link') + '.hidden')) throw new Error('Viewer admin link');
  await click('#vehicles a');
  await text('#files', 'b.txt');
  await text('#entries', 'A note from the workshop');
  await visible('main');
  if (await evaluate(`['#attach', '#write', '#customize', '#edit-color', '#edit-thumbnail', '#log-fillup'].some(css => document.querySelector(css).offsetWidth)`)) {
    throw new Error('Viewer write control');
  }
  await click('#last-work');
  await text('#activity', 'Winter service');
  await click('#activity a.activity-row');
  await text('#work-files', 'Workshop invoice');
  await text('#work-state', 'Complete');
  await checkPage('viewer work record');
  await click('#vehicle-link');
  await visible('#fuel-history[href]');
  await click('#fuel-history');
  await text('#fills', 'CAD');
  await visible('main');
  if (!await evaluate(selector('#log-fillup') + '.hidden')) throw new Error('Viewer can log a fillup');
  await navigate(await evaluate('location.href') + '/new');
  await text('#status', 'Only members');
  if (await evaluate(selector('#fillup') + '.offsetWidth')) throw new Error('Viewer saw the fillup form');
  await navigate(origin + '/app/accounts');
  await text('#status', 'Only administrators');
  if (await evaluate('location.pathname') !== '/app/settings/accounts') throw new Error('Lost Accounts redirect');
  // Revoke the session outside the UI, as if signed out in another tab.
  await evaluate("import('/app/shell.js').then(async ({request}) => { await request('auth/logout', {method:'POST'}); })");
  await profile('#logout');
  await visible('#continue');
  if (await evaluate("document.querySelector('main > *, #identity > *, #workspace > *') !== null")) {
    throw new Error('Private page survived a stale session');
  }
  await click('#continue');
  await atHome('#personal');
  await navigate(origin + '/app/preferences/security');
  await atHome('#personal');
  await click('form button');
  await visible('#passkeys');
  if (!await evaluate("document.title.startsWith('Sign-in and security · Personal settings · ')")) throw new Error('Section title');
  if (await evaluate('location.pathname') !== '/app/preferences/security') throw new Error('Lost sign-in destination');
}

try {
  await check();
} finally {
  for (const failure of failures) process.stderr.write(failure + '\n');
  const stopped = once(browser, 'exit');
  sessionId = undefined;
  await call('Browser.close');
  await stopped;
}
if (failures.size) throw new Error('Browser checks failed');
