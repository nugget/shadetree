import {atHome, call, checkPage, click, desktop, evaluate, interceptOnce, fill, fits,
  input, navigate, origin, phone, press, profile, run, section, security, selector,
  signin, text, touch, until, visible} from './driver.mjs';
import {checkCurrentRow, checkEdge, checkMenuAlignment, checkTint, closeCrop, crop, mode, openSettingsPicker, ordered, saveCrop,
  savePicture, selectImage} from './controls.mjs';

async function checkPickerOverflow(edge) {
  await until(`(() => {
    const list = document.querySelector('#choices');
    const bounds = list.getBoundingClientRect();
    const top = bounds.top + list.clientTop;
    const bottom = bounds.bottom;
    const rows = [...list.children].map(row => row.getBoundingClientRect());
    const atStart = ${edge === 'bottom'};
    const whole = atStart ? rows[0] : rows.at(-1);
    return whole.top >= top - 1 && whole.bottom <= bottom + 1 && rows.some(row => {
      const visible = atStart ? bottom - row.top : row.bottom - top;
      return visible >= row.height * .4 && visible <= row.height * .6;
    });
  })()`, 'a partial vehicle row at the ' + edge + ' of the picker');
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
  // A short viewport would otherwise end exactly between two vehicles.
  await call('Emulation.setDeviceMetricsOverride', {width: 375, height: 616, deviceScaleFactor: 1, mobile: true});
  await checkPickerOverflow('bottom');
  await touch('touchStart', '#tune');
  await touch('touchEnd');
  await visible('#picker-drawer:not([inert]) #tint');
  await until('document.querySelector("#picker-drawer").offsetHeight >= 63', 'expanded drawer');
  await checkTint('All rows', 100, 'rgb(121, 77, 225)');
  await checkPickerOverflow('bottom');
  await checkPage('touch picker');
  await phone();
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
  await checkPickerOverflow('bottom');
  await checkPage('vehicle picker');
  if (!await evaluate(`[...document.querySelectorAll('#vehicles a')].every((link, i) =>
    link.href === document.querySelectorAll('#choices a')[i]?.href)`)) throw new Error('Picker order differs from fleet');
  await checkDrawer();
  await press('ArrowDown', 40);
  await visible('#picker a[aria-current]:focus');
  await press('End', 35);
  await visible('#choices a:last-child:focus');
  await checkPickerOverflow('top');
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
  await click('#vehicle');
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
  await visible('#fillup [name=unit][value=km]:checked');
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
  await visible('#fills');
  await text('#log-fillup', 'Resume');
  const unavailable = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: interceptOnce('/fuel-fills?offset=0')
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
  await text('#return-fillup', 'Back to fuel history');
  if (!await evaluate(selector('#saved-history') + '.hidden')) throw new Error('Two return links to fuel history');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const {data: {fills: [fill]}} = await read('vehicles/' + location.pathname.split('/')[3] + '/fuel-fills');
    return Date.parse(fill.filled_at) === Date.parse(${JSON.stringify(arrival)}) &&
      ['Asia/Katmandu', 'Asia/Kathmandu'].includes(fill.time_zone) && fill.volume === 32.75 && fill.odometer_reading.unit === 'km' && fill.temperature_c === 0 && !fill.station &&
      !fill.fuel_grade && fill.latitude == null && fill.cost == null;
  })`)) throw new Error('Arrival time, optional fields or temperature changed');
  await click('#another-fillup');
  await visible('#fillup');
  await click('#cancel-fillup');
  await visible('#fills summary');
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

async function checkInitialFleetFailure() {
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: interceptOnce('/api/v1/vehicles?status=active')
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
  await evaluate(interceptOnce('/api/v1/vehicles?status=retired'));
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
  await checkPickerOverflow('bottom');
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

async function checkInterruptedPicture() {
  // Lose one response after commit, then interrupt the next save before
  // it reaches the server. Only the latter should offer another PUT.
  await evaluate(`{
    const original = window.fetch;
    let writes = 0;
    window.fetch = async (path, options) => {
      if (path.endsWith('/picture') && options.method === 'PUT') {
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
      if (path.endsWith('/picture')) throw new TypeError('Offline');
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
  await evaluate(`import('/app/shell.js').then(async ({picturePath, read, request}) => {
    const path = picturePath((await read('me')).data.id);
    const current = await request(path);
    await request(path, {method: 'DELETE', version: current.headers.get('ETag')});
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

async function openMeasurement(vehicle) {
  await click('#add-measurement');
  await visible('#capture-vehicle[open] #capture-target');
  await evaluate(`{
    const select = document.querySelector('#capture-target');
    select.value = [...select.options].find(item => item.text === ${JSON.stringify(vehicle)}).value;
  }`);
  await click('#capture-vehicle .primary');
  await visible('#measurement-meter');
}

async function checkMeasurementUnit(vehicle, unit) {
  await openMeasurement(vehicle);
  await visible('[name="measurement-distance"][value="' + unit + '"]:checked');
  await click('#cancel-measurement');
}

async function checkDateTime() {
  const preview = '#date-time-preview';
  const select = '#date-time select';
  const choose = async value => {
    await fill(select, value);
    await evaluate(selector(select) + '.dispatchEvent(new Event("change", {bubbles: true}))');
  };
  await call('Emulation.setLocaleOverride', {locale: 'en-US'});
  await section('date-time');
  await checkJoined();
  await visible('#date-time input[value=""]:checked');
  await text(preview, 'Mar 14, 2026 · 4:05 PM');
  await checkPage('date and time settings');
  await evaluate(interceptOnce('/me/preferences', {method: 'PATCH', hold: true}));
  await choose('dmy');
  await visible('#date-time[inert]');
  await evaluate('window.releaseRequest()');
  await visible('#date-time-status.error');
  if (await evaluate(selector(select) + '.value')) throw new Error('Unconfirmed date format remained selected');

  await choose('iso');
  await text(preview, '2026-03-14 · 4:05 PM');
  await evaluate('document.querySelector("#date-time input:checked").focus()');
  await press('ArrowLeft', 37);
  await text(preview, '2026-03-14 · 16:05');
  await openMeasurement('Test coupe');
  await click('#measurement-time');
  await input('#edit-time [name=day]', '2025-12-06');
  await input('#edit-time [name=clock]', '00:15');
  await click('#edit-time .primary');
  await text('#measurement-time time', '2025-12-06 · 00:15');
  await visible('#measurement-time time[datetime^="2025-12-06T00:15:00"]');
  await click('#cancel-measurement');

  await call('Emulation.setLocaleOverride', {locale: 'en-GB'});
  await section('security');
  await text('#date-time-summary', 'Year first · 24-hour');
  if (!await evaluate(`/^\\d{4}-\\d{2}-\\d{2}, \\d{2}:\\d{2}:\\d{2}$/.test(document.querySelector('#browsers time').title)`)) {
    throw new Error('Account activity did not use the saved formats');
  }
  await section('date-time');
  await text(preview, '2026-03-14 · 16:05');
  await phone();
  await checkPage('phone date and time settings');
  await touch('touchStart', '#date-time input[value="12h"]');
  await touch('touchEnd');
  // English locales can differ on padding and the case of the day period.
  await until(`/^2026-03-14 · 0?4:05\\s*pm$/i.test(${selector(preview)}.textContent)`, '12-hour clock on a UK device');
  await choose('dmy_dot');
  await text(preview, '14.03.2026 · ');
  await click('#date-time input[value=""]');
  await visible('#date-time:not([inert]) input[value=""]:checked');
  await text(preview, '14.03.2026 · 16:05');
  await choose('');
  await text('#date-time-summary', 'System');
  await text(preview, '14 Mar 2026 · 16:05');
  await call('Emulation.setLocaleOverride');
  await call('Emulation.setDeviceMetricsOverride', desktop);
  await call('Emulation.setTouchEmulationEnabled', {enabled: false});
}

async function checkUnits() {
  await section('units');
  await checkJoined();
  await visible('#units input[value=""]:checked');
  await checkPage('distance unit preference');
  await evaluate(interceptOnce('/me/preferences', {method: 'PATCH', hold: true}));
  await click('#units input[value=mi]');
  await visible('#units[inert]');
  await evaluate('window.releaseRequest()');
  await visible('#units-status.error');
  await visible('#units input[value=""]:checked');

  // The van has a configured unit. The coupe only has a prior reading
  // in miles, so it uses the account choice as soon as the save finishes.
  await evaluate('document.querySelector("#units input:checked").focus()');
  await press('ArrowRight', 39);
  await text('#units-summary', 'Distance · mi');
  await checkMeasurementUnit('Test van', 'km');
  await click('#units input[value=km]');
  await text('#units-summary', 'Distance · km');
  await checkMeasurementUnit('Test coupe', 'km');
  await section('appearance');
  await text('#units-summary', 'Distance · km');
  await section('units');
  await visible('#units input[value=km]:checked');
  await click('#units input[value=""]');
  await text('#units-summary', 'Distance · Automatic');
  await checkMeasurementUnit('Test coupe', 'mi');
}

const grip = n => '#order-list li:nth-child(' + n + ') button';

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
  await text('#order-list li:first-child .model-description', '2020');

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

async function anotherBrowser() {
  // Keep the old session active on the server and reuse the same passkey.
  await call('Network.clearBrowserCookies');
  await navigate(origin + '/');
  await atHome('#personal');
  await signin(true);
  await security();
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

  await call('Emulation.setUserAgentOverride', {userAgent: ''});
  await anotherBrowser();
  await text('#browsers > div:first-child', 'Personal');
  await text('#browsers > div:first-child', 'Chrome');
  await text('#browsers > div:last-child', 'Lift 2');
  await text('#passkeys', 'Workshop key');
  await click('#browsers button');
  await fill('#label', 'Office');
  await click('#rename .primary');
  await text('#browsers', 'Office');
  await anotherBrowser();
  await text('#access-summary', '3 browsers · 1 passkey');
  const lift = '[aria-label="Sign out Lift 2"]';
  await evaluate(interceptOnce('/me/sessions/', {method: 'DELETE'}));
  await click(lift);
  await visible('[role=status].error');
  await evaluate(interceptOnce('/me/sessions/', {method: 'DELETE', hold: true, fail: false}));
  await click('[aria-label="Sign out Office"]');
  await until('window.requestCount === 1', 'pending Office sign-out');
  const failure = '#browsers > div:has(' + lift + ') [role=status].error';
  await visible(failure);
  await evaluate('window.releaseRequest()');
  await text('#status', 'Signed out Office');
  await visible(failure);
  await checkPage('remote browser sign-out failed');
  await click(lift);
  await text('#status', 'Signed out Lift 2');
  if (await evaluate('!!document.querySelector("#browsers .error")')) throw new Error('Stale session error');
  await text('#access-summary', '1 browser · 1 passkey');
  await click('.masthead .brand');
  await atHome('#vehicles a');
  await security();
  await text('#browsers', 'This browser');
  if (await evaluate('document.querySelectorAll("#browsers > div").length') !== 1) throw new Error('Remote session retained');
  await text('#passkeys', 'Workshop key');
}

await run(async () => {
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
  // Keep the menu open while the notification icon's allotted width changes.
  await click('#avatar');
  await visible('#user-menu:popover-open');
  for (const width of [1920, 992, 993, desktop.width]) {
    await call('Emulation.setDeviceMetricsOverride', {...desktop, width});
    await checkEdge();
    await checkMenuAlignment();
  }
  await press('Escape', 27);
  await section('appearance');
  await checkJoined();
  await click('#appearance input[value=dark]');
  await text('#theme-summary', 'Dark');
  await until('document.documentElement.style.colorScheme === "dark"', 'dark appearance');
  await checkUnits();
  await checkDateTime();
  await checkOrder();
  await evaluate("localStorage.removeItem('shadetree.picker.tint')");
  await profile('#logout');
  await atHome('#personal');
  await phone();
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
    performance.getEntriesByType('resource').filter(e => e.name.endsWith('/picture')).length === 1`)) {
    throw new Error('Missing or duplicate profile picture after signing in again');
  }
  if (await evaluate('document.documentElement.style.colorScheme') !== 'dark') throw new Error('Lost appearance');

  await checkTouchPicker();
  await checkTintStorage();
  await checkInitialFleetFailure();
  await checkRetired();
  await checkTouchOrder();
  await checkPreferences();
});
