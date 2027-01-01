import {call, checkPage, click, coupe, evaluate, interceptOnce, failures, fill, input, navigate,
  origin, phone, press, run, selector, text, touch, until, visible, waitForTab, withTab} from './driver.mjs';
import {checkFillupTarget} from './controls.mjs';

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
  await text('#last-fill', 'US gal');
  await text('#last-fill', 'USD');
  await checkPage('vehicle with fuel');
  await click('#fuel-link');
  await visible('#primary-lamps #fuel-link[aria-current=page]');
  if (await evaluate('!!document.querySelector("#vehicle-link")')) throw new Error('Fuel retained the overview breadcrumb');
  await text('#fuel-totals', '51 fillups');
  await text('#fuel-totals', '1,525');
  await text('#fuel-totals', '1 missing price or currency');
  await visible('#older-fills');
  await text('#context', 'Test coupe');
  await visible('#switcher .thumb img');
  if (!await evaluate(`document.querySelectorAll('#fills details').length === 50 &&
    document.querySelector('#fills summary').textContent.includes('mi') &&
    !performance.getEntriesByType('resource').some(r => r.name.includes('/odometer-readings'))`)) {
    throw new Error('Expected one page of fillups with linked mileage');
  }
  await checkPage('fuel history');
  await evaluate(interceptOnce('/fuel-fills?offset='));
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
    source: interceptOnce('/fuel-fills?offset=0', {hold: true})
  });
  await click('#log-fillup');
  await visible('#fillup');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await text('#baseline', 'Checking recent');
  await visible('#fillup [name=unit][value=mi]:checked');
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
  await click('#edit-time .primary');
  await text('#baseline', 'Same-day');
  await click('#when');
  await input('[name=day]', '2025-12-02');
  await input('[name=clock]', '13:10');
  if (!await evaluate(selector('[name=offset]') + '.disabled')) throw new Error('Time required a manual offset');
  await input('#time-source', 'other');
  await visible('[name=offset]');
  await input('[name=offset]', '-00:00');
  await click('#edit-time .primary');
  await visible('[name=offset]:invalid');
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
  await visible('#fills summary');
  await click('h1 #vehicle');
  await visible('#recent-activity');
  await text('#vehicle', 'Test coupe');
  await click('#files-link');
  await visible('#files .file-link img');
  await click('#vehicle');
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
  await evaluate(`document.querySelector('#camera').onclick = event => {
    event.preventDefault();
    window.fillupCamera = true;
  }`);
  await touch('touchStart', '#take-photo');
  await touch('touchEnd');
  await until('window.fillupCamera', 'header camera opens the fillup picker');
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
  await click('#log-fillup');
  await visible('#reading:focus');
  if (!await evaluate(`window.fillupCamera && document.querySelector('#reading').value === '0' &&
      document.querySelectorAll('#photos button').length === 4`)) throw new Error('Fillup action replaced the open draft');
  await click('#cancel-fillup');
  await text('#log-fillup', 'Resume');
  await click('#log-fillup');
  await visible('#fillup');
  await text('#draft-state', 'restored');
  // Inspecting a photo's timestamp and applying it unchanged keeps both
  // the original seconds and the explicit link to that photo.
  await click('#when');
  await click('#edit-time .primary');
  await click('#photos button');
  if (!await evaluate(`document.querySelectorAll('#metadata :checked').length === 3 &&
      document.querySelector('#when time').dateTime === '2026-01-02T23:12:04-06:00' &&
      document.querySelector('[name=reading]').value === '0' &&
      document.querySelector('#fillup').elements.unit.value === 'mi' &&
      document.querySelectorAll('#photos button').length === 4`)) throw new Error('Wrong fillup draft or photo choices');
  await click('#close-photo');
  for (let i = 4; i > 2; i--) {
    await click('#photos button:nth-child(' + i + ')');
    await click('#remove-photo');
  }
  await checkPage('restored photo draft');
}

async function checkPhotoAfterFillup() {
  await evaluate(`document.querySelector('#upload input[capture]').onclick = event => {
    event.preventDefault();
    event.target.onclick = next => next.preventDefault();
    const transfer = new DataTransfer();
    transfer.items.add(new File(['synthetic'], 'inspection.heic', {type: 'image/heic'}));
    event.target.files = transfer.files;
    event.target.dispatchEvent(new Event('change'));
  }`);
  await click('#take-photo');
  await visible('dialog[open] #upload');
  await text('#photo-destination', 'Test coupe');
  await text('#upload .selected-files', 'inspection.heic');
  await press('Escape', 27);

  const fillup = await evaluate('location.href');
  await click('#log-fillup');
  const tab = await waitForTab(url => url === fillup, 'new fillup alongside the staged photo');
  await withTab(tab.targetId, () => visible('#fillup'));
  await click('#take-photo');
  await click('dialog[open] #upload [aria-label="Remove inspection.heic"]');
  await press('Escape', 27);
  await checkFillupTarget('_self');
}

async function checkFuelEntry() {
  await visible('#log-fillup');
  const vehicle = await evaluate('location.pathname');
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: interceptOnce('/overview', {hold: true, fail: false})
  });
  await touch('touchStart', '#log-fillup');
  await touch('touchEnd');
  await visible('#fillup');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await text('#unit-status', 'Checking');
  await text('#pump-unit', 'US gal');
  if (!await evaluate(`(() => {
    const f = document.querySelector('#fillup').elements;
    return Math.abs(Date.now() - Date.parse(document.querySelector('#when time').dateTime)) < 60000 &&
      !document.querySelector('.fill-options').open && !f.volume.value && !f.reading.value && !f.cost.value &&
      f.volume_unit.value === 'gal_us' && f.currency.value === 'USD' && !f.unit.value && f.unit[0].checkValidity();
  })()`)) throw new Error('Unexpected prior fill defaults');
  await input('[name=reading]', '12228');
  await visible('#fillup [name=unit]:invalid');
  await touch('touchStart', '#fillup [name=unit][value=km]');
  await touch('touchEnd');
  await text('#trip-alert', 'Below the previous');
  await evaluate('window.releaseRequest()');
  await until(selector('#unit-status') + '.parentElement.hidden', 'odometer lookup');
  await visible('#fillup [name=unit][value=km]:checked');
  await click('#fillup [name=unit][value=mi]');
  if (await evaluate(selector('#reading') + '.value') !== '12228') throw new Error('Unit switch changed the entered reading');
  await text('#trip', '228 mi');
  await text('#baseline', '200 mi');
  await checkPage('phone log fillup');
  if (!await evaluate(`['#camera','#library','#here'].every(css =>
    document.querySelector(css).getBoundingClientRect().bottom < innerHeight / 2 + 20)`)) {
    throw new Error('Quick actions are out of reach before filling');
  }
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
  await click('#fillup [name=unit][value=km]');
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
  await until(selector('#take-photo') + '.disabled', 'camera locked for fillup retry');
  await navigate(origin + vehicle + '/fuel/new');
  await visible('#fillup');
  if (await evaluate(selector('#cancel-fillup') + '.pathname') !== vehicle) throw new Error('Direct fillup lost the vehicle fallback');
  await text('#fillup [type=submit]', 'Retry save');
  if (!await evaluate('!!document.querySelector("#fillup [name=unit][value=km]:checked:disabled")')) {
    throw new Error('Restored retry changed or unlocked the odometer unit');
  }
  await click('#log-fillup');
  await visible('#fillup [type=submit]:focus');
  if (!await evaluate(selector('#take-photo') + '.disabled')) throw new Error('Restored retry allowed new photos');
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
  // A resumed draft returns to the view that resumed it, even after a reload.
  await navigate(origin + vehicle + '/registration');
  await visible('[data-key=registration][aria-current=page]');
  await text('#log-fillup', 'Resume');
  await click('#log-fillup');
  await visible('#fillup');
  await text('#fillup [type=submit]', 'Resume attachments');
  await evaluate('window.beforeReload = true');
  await call('Page.reload');
  await until('!window.beforeReload', 'reload with the return destination');
  await visible('#fillup');
  await text('#fillup [type=submit]', 'Resume attachments');
  await click('#fillup [type=submit]');
  await visible('#saved-fill a');
  if (!await evaluate(`document.querySelector('#log-fillup').href === location.origin + location.pathname`)) {
    throw new Error('Saved fillup retained the old draft link');
  }
  await checkPhotoAfterFillup();
  await checkPage('saved fillup');
  if (!await evaluate(`Promise.all([import('/app/shell.js'), import('/app/fill-draft.js')])
    .then(async ([{read}, {hasDraft}]) => !await hasDraft((await read('me')).data.id, location.pathname.split('/')[3]))`)) {
    throw new Error('Saved fillup retained a draft');
  }
  await visible('#saved-history');
  await visible('#another-fillup');
  await click('#return-fillup');
  await visible('[data-key=registration][aria-current=page]');
  if (await evaluate('location.href') !== origin + vehicle + '/registration') throw new Error('Lost the registration lamp path');
  await click('#vehicle');
  await click('#fuel-history');
  await visible('#fills summary');
  await click('#fills summary');
  await text('#fills details[open]', 'Paper receipt');
  await text('#fills .fill-files', 'pump.jpg');
  await text('#fills .fill-files', 'gray.jpg');
  if (await evaluate('document.querySelectorAll("#fills .file-link").length') !== 2) throw new Error('Duplicate receipt');
  await text('#fuel-totals', '52 fillups');
  await text('#fuel-totals', 'CAD');
  await text('#fuel-totals', 'USD');
  await text('#fills summary', '0 km');
  await text('#fills summary', 'CAD/L');
  await text('#fills summary', 'Partial');
  await text('#fills summary', 'Reset');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const id = location.pathname.split('/')[3];
    const {data: {fills: [saved, previous]}} = await read('vehicles/' + id + '/fuel-fills');
    return saved.filled_on === '2026-01-02' && previous.filled_on === '2025-12-01' &&
      saved.cost === 0 && saved.volume === 25.1234 && saved.odometer_reading.reading === 0 &&
      saved.odometer_reading.unit === 'km' && saved.odometer_reading.origin === 'observed' && saved.filled_at === '2026-01-03T05:12:04Z' &&
      saved.time_zone === '-06:00' && saved.currency === 'CAD' && saved.location_source === 'photo' &&
      saved.latitude === 0.5 && saved.longitude === -1.25 && saved.temperature_c === 12.5 &&
      saved.elevation_m === -3.5 && saved.location_accuracy_m === 4.25;
  })`)) throw new Error('Duplicate or incorrect fuel purchase');
  await checkPage('phone fuel history');
  await click('#vehicle');
  await text('#last-fill', 'CAD');
  if (await evaluate('location.pathname') !== vehicle) throw new Error('Wrong vehicle after fillup');
}

await run(async () => {
  await coupe();
  await checkFuelHistory();
  await phone();
  await navigate(await evaluate('location.href'));
  await checkFuelEntry();
  await click('#files-link');
  await text('#files', 'pump.jpg');
  await text('#files', 'gray.jpg');
}, serveMap);
