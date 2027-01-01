import {call, checkPage, click, coupe, evaluate, fill, input, interceptOnce, navigate, origin, phone,
  press, run, text, touch, until, visible} from './driver.mjs';
import {checkFillupTarget, checkPanelRows, closeCrop, saveCrop, selectImage} from './controls.mjs';

const brakes = '.lamp[data-key=brakes]';
const oil = '.lamp[data-key=oil]';
const battery = '.lamp[data-key=battery]';
const plate = '.lamp[data-key=registration]';
const work = '.lamp[data-key=work]';
const squawk = '.lamp[data-key=squawk]';

async function checkOverview() {
  await visible('#active-squawks');
  await visible('.recent');
  await visible('#all-services[href$="/services"]');
  if (await evaluate(`location.href !== document.querySelector('h1 #vehicle').href || !!document.querySelector('#back-to-overview')`)) {
    throw new Error('Vehicle overview lost its canonical path or retained the redundant breadcrumb');
  }
  if (await evaluate(`document.querySelector('#reminders').childElementCount ||
    [...document.querySelectorAll('.service-selection, #cost-history, #logbook-history, #file-history, #write, #attach, .lamp[aria-current]')]
      .some(item => item.offsetHeight)`)) throw new Error('Overview retained a selected view or its controls');
  if (!await evaluate(`[...document.querySelectorAll('.lamp-tools > *')].every(control => {
    const marker = document.querySelector('#schedule-link').getBoundingClientRect();
    const bounds = control.getBoundingClientRect();
    return !bounds.height || bounds.top < marker.bottom && bounds.bottom > marker.top;
  })`)) throw new Error('Vehicle controls wrapped onto a second line at ' + await evaluate('innerWidth'));
}

async function checkInitialReminders() {
  const held = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: interceptOnce('/service-reminders?', {hold: true})
  });
  await coupe();
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier: held.identifier});
  await until('window.requestCount === 1', 'pending initial reminders');
  await visible('.service-panel');
  await checkPrimary();
  await until('document.querySelector("#all-services").hidden', 'service list hidden while loading');
  await evaluate('window.releaseRequest()');
  await visible('#service-status.error');
  await until('document.querySelector("#all-services").hidden', 'service list hidden after load failure');
  await click('#details-link');
  await text('#subject', 'Keep this note');
  await click('#vehicle');
  await visible('.recent');
  await click('#service-status + button');
  await click('#all-services');
  await text('#service-title', 'All services');
  await text('#reminders', 'Battery check');
  await visible('#manage-services');
  await click('#vehicle');
  await visible('#overview:focus');
  await checkOverview();
}

async function checkBannerPosition(url) {
  const gap = () => evaluate(`document.querySelector('#overview').getBoundingClientRect().top -
    document.querySelector('.masthead').getBoundingClientRect().bottom`);
  await navigate(origin + '/');
  await visible('#vehicles a');
  await navigate(url);
  await visible(oil);
  const start = await gap();
  async function check(step) {
    const current = await gap();
    const offset = await evaluate('scrollY');
    if (Math.abs(current - start) > 1 || offset) {
      throw new Error(step + ' moved the banner from ' + start + ' to ' + current + 'px at scrollY ' + offset);
    }
  }
  await navigate(origin + '/');
  await visible('#vehicles a');
  await navigate(url + '/oil');
  await visible(oil + '[aria-current=page]');
  await text('.credits', 'Replaced filter');
  await check('Opening a lamp directly');
  await click('#switcher #context');
  await visible('#picker:popover-open');
  await press('Escape', 27);
  await visible(oil + '[aria-current=page]');
  await check('Opening the picker from the vehicle name');
  await click('#vehicle');
  await visible('#overview:focus');
  await check('Returning through the vehicle banner');
  await click(oil);
  await visible('#service-title:focus');
  await check('Selecting oil');
  await click('#vehicle');
  await visible('#overview:focus');
  await check('Returning from oil');
}

async function checkBannerResize() {
  const gradient = () => evaluate("getComputedStyle(document.querySelector('.fascia')).backgroundImage");
  await call('Emulation.setDeviceMetricsOverride', {width: 832, height: 960, deviceScaleFactor: 1, mobile: false});
  const narrow = await gradient();
  if (!await evaluate(`(() => {
    const banner = document.querySelector('.fascia');
    const style = getComputedStyle(banner);
    return !banner.querySelector('.thumb').getClientRects().length &&
      Math.abs(banner.querySelector('.vehicle-identity').getBoundingClientRect().right -
        banner.getBoundingClientRect().right + parseFloat(style.paddingInlineEnd)) < 1;
  })()`)) throw new Error('Narrow banner kept space for the vehicle artwork');
  await call('Emulation.setDeviceMetricsOverride', {width: 833, height: 960, deviceScaleFactor: 1, mobile: false});
  await visible('.fascia .thumb');
  if (!narrow.includes('radial-gradient') || narrow !== await gradient()) {
    throw new Error('Vehicle tint changed when the artwork appeared');
  }
}

async function checkBannerPhoto() {
  await visible('.fascia .thumb img');
  await call('Emulation.setDeviceMetricsOverride', {width: 1240, height: 960, deviceScaleFactor: 1, mobile: false});
  if (!await evaluate(`(() => {
    const rect = css => document.querySelector(css).getBoundingClientRect();
    const summary = rect('.vehicle-summary');
    const name = document.querySelector('#vehicle');
    const saved = name.textContent;
    try {
      name.textContent = 'Workshop pickup with an unusually long garage name for the vehicle overview';
      return !document.querySelector('.fascia :is(button, a.lamp)') &&
        rect('.vehicle-identity').width === summary.width && rect('#vehicle').right <= summary.right &&
        summary.right < rect('.fascia .thumb').left && rect('.fascia').bottom <= rect('#primary-lamps').top;
    } finally {
      name.textContent = saved;
    }
  })()`)) throw new Error('Vehicle identity competed with the lamps or thumbnail');
  await checkBannerResize();
  if (!await evaluate(`(() => {
    const banner = document.querySelector('.fascia');
    const photo = banner.querySelector('.thumb img');
    return photo.src === document.querySelector('#switcher .thumb img').src &&
      photo.width === photo.height && photo.width === 144 &&
      getComputedStyle(photo.parentElement).boxShadow.includes('rgb(121, 77, 225)') &&
      !getComputedStyle(document.querySelector('#lamps')).getPropertyValue('--vehicle-color');
  })()`)) throw new Error('Dashboard lost its shared square photo or vehicle tint');
}

async function checkBannerStripes() {
  await visible('.fascia .thumb:empty');
  if (!await evaluate(`(() => {
    const stripes = document.querySelector('.fascia .thumb');
    return getComputedStyle(stripes).backgroundImage.includes('linear-gradient') &&
      stripes.offsetHeight === stripes.parentElement.clientHeight;
  })()`)) throw new Error('Missing full-height stripes for an unavailable photo');
}

async function checkLampAccent() {
  if (!await evaluate(`(() => {
    const lamp = document.querySelector('${oil}[aria-current=page]');
    const frame = getComputedStyle(lamp, '::after');
    const icon = getComputedStyle(lamp.querySelector('.icon'));
    const panel = lamp.parentElement;
    const {borderColor, backgroundColor} = frame;
    const warning = icon.color;
    try {
      panel.style.setProperty('--accent', '#315bed');
      return frame.borderStyle === 'solid' && frame.borderColor !== borderColor &&
        frame.backgroundColor !== backgroundColor && icon.color === warning;
    } finally {
      panel.style.removeProperty('--accent');
    }
  })()`)) throw new Error('The workshop accent should change the selected lamp frame and tint while preserving its warning');
}

async function checkPanelAppearance() {
  const system = value => call('Emulation.setEmulatedMedia', {features: [{name: 'prefers-color-scheme', value}]});
  const palette = mode => evaluate(`import('/app/shell.js').then(({applyAppearance}) => {
    applyAppearance('${mode}');
    const style = css => getComputedStyle(document.querySelector(css));
    const slider = style('#distance');
    if (slider.colorScheme !== document.documentElement.style.colorScheme ||
        slider.accentColor !== style('#projection-point').color) throw new Error('Look ahead ignores appearance');
    return {
      panel: style('#overview').backgroundColor, banner: style('.fascia').backgroundImage,
      name: style('#vehicle').color, date: style('#meter small').color,
      primary: style('#primary-lamps').backgroundColor, idle: style('.lamp[data-key=work] .icon').color,
      due: style('.lamp[data-key=oil] .icon').color, hold: style('.lamp[data-key=squawk] .icon').color,
      projection: slider.accentColor
    };
  })`);
  // An explicit account preference must win even on a device in the opposite mode.
  await click(oil);
  await visible(oil + '[aria-current=page][data-state=due]');
  await click('#look-ahead');
  const light = await palette('system');
  await checkLampAccent();
  const dark = await palette('dark');
  await checkLampAccent();
  await checkPage('dark instrument panel and Look ahead');
  await system('dark');
  const systemDark = await palette('system');
  const explicitLight = await palette('light');
  for (const key of Object.keys(light)) {
    if (light[key] === dark[key] || light[key] !== explicitLight[key] || dark[key] !== systemDark[key]) {
      throw new Error('Instrument appearance did not follow the selected mode for ' + key);
    }
  }
  await checkPage('light instrument panel and Look ahead');
  await system('light');
  await palette('system');
  await click('#look-ahead');
  await click('#vehicle');
  await visible('.recent');
}

async function checkPrimary(folded = false) {
  await checkPanelRows(folded ? [4, 4] : [8], '#primary-lamps');
  const expected = folded ? 'details,timeline,work,squawk,fuel,costs,files,logbook' :
    'details,fuel,costs,timeline,files,logbook,work,squawk';
  if (!await evaluate(`(() => {
    const links = [...document.querySelectorAll('#primary-lamps > a[href]')];
    const labels = document.querySelector('#lamp-format').getAttribute('aria-pressed') === 'true';
    const base = document.querySelector('#vehicle').href + '/';
    return links.map(link => link.dataset.key).join() === '${expected}' &&
      links.every(link => link.href === base + (link.dataset.key === 'squawk' ? 'squawks' : link.dataset.key) &&
        link.title && link.getAttribute('aria-label') === link.title &&
        !!link.querySelector('.lamp-name').offsetHeight === labels);
  })()`)) throw new Error('Incorrect primary lamp order or labels at ' + await evaluate('innerWidth'));
}

async function checkLampRows(width, expected, folded = false) {
  await call('Emulation.setDeviceMetricsOverride', {width, height: 1150, deviceScaleFactor: 1, mobile: false});
  await checkPrimary(folded);
  await checkPanelRows(expected);
}

async function checkCompact() {
  await visible('.lamp-name');
  await visible('#look-ahead .control-label');
  await checkLampRows(950, [7]);
  await evaluate('document.querySelector(".lamp[data-key=work]").focus()');
  await checkLampRows(680, [4, 3], true);
  await visible(work + ':focus');
  await press('Tab', 9);
  await visible(squawk + ':focus');
  await press('Tab', 9);
  await visible('#fuel-link:focus');
  await checkLampRows(520, [7]);
  await visible('#fuel-link:focus');
  await checkLampRows(1280, [7]);
  await visible('.lamp-name');
  const height = await evaluate('document.querySelector("#lamps").offsetHeight');
  await evaluate('document.querySelector("#log-fillup").focus()');
  await press('Tab', 9);
  await visible('.masthead #lamp-format:focus[aria-pressed=true][title="Hide labels"]');
  await press('Enter', 13);
  await visible('#lamp-format:focus[aria-pressed=false][title="Show labels"]');
  await visible('.compact ' + brakes + '[aria-label="Brakes · Upcoming"][title="Brakes · Upcoming"]');
  await visible('.compact ' + plate + '[aria-label^="Vehicle registration · Due soon"][title*="Renew by"]');
  if (await evaluate(`document.querySelector("#lamps").offsetHeight >= ${height} ||
    [...document.querySelectorAll(".lamp-name, #look-ahead .control-label")].some(label => label.offsetHeight)`)) {
    throw new Error('Compact panel did not shrink and hide the labels');
  }
  await checkPage('compact dashboard');
  await checkLampRows(375, [7], true);
  await checkLampRows(520, [7]);
  await checkLampRows(1280, [7]);
}

async function checkSquawkLamp() {
  await call('Emulation.setEmulatedMedia', {features: [
    {name: 'prefers-color-scheme', value: 'light'}, {name: 'prefers-reduced-motion', value: 'no-preference'}
  ]});
  await click(squawk + '[data-state=hold][aria-controls=active-squawks]');
  await visible('#active-squawks:focus');
  await text('#squawks details[open] .record-body', 'Check inner pad wear');
  if (!await evaluate(`(() => {
    const panel = document.querySelector('#active-squawks');
    const top = parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop);
    const frame = getComputedStyle(panel, '::before');
    return panel.getBoundingClientRect().top >= top && panel.getBoundingClientRect().bottom <= innerHeight &&
      frame.getPropertyValue('--vehicle-color').trim() === '#794de1' &&
      frame.borderStyle === 'solid' && parseFloat(frame.borderRadius) > 0 && frame.pointerEvents === 'none';
  })()`)) throw new Error('Squawk lamp did not bring the active list into view and highlight it');
  if (!await evaluate(`(() => {
    const panel = document.querySelector('#active-squawks');
    const fade = panel.getAnimations({subtree: true}).find(a => a.animationName === 'squawk-highlight');
    if (!fade) return false;
    fade.currentTime = fade.effect.getTiming().duration / 2;
    const halfway = Number(getComputedStyle(panel, '::before').opacity);
    fade.finish();
    return halfway > 0 && halfway < 1 && getComputedStyle(panel, '::before').opacity === '0' &&
      getComputedStyle(panel).opacity === '1' && panel.matches(':focus');
  })()`)) throw new Error('The squawk highlight should fade without dimming the report or moving focus');
  await evaluate('document.querySelector(".lamp[data-key=squawk]").focus()');
  await press('Enter', 13);
  await visible('#active-squawks:focus-visible');
  if (await evaluate('getComputedStyle(document.querySelector("#squawk-title")).borderInlineStartStyle !== "solid"')) {
    throw new Error('Missing keyboard focus marker on the active squawks heading');
  }
  await checkPage('active squawk detail');
  await click('#squawks summary');
  await click('#vehicle');
  await visible('.recent');
}

async function checkVehiclePages() {
  await text('#cost-summary', '1,674.50 USD');
  await text('#hold', 'No track use');
  for (const [width, height] of [[834, 1194], [1366, 1024]]) {
    await call('Emulation.setDeviceMetricsOverride', {width, height, deviceScaleFactor: 1, mobile: true});
    await until(`Math.abs(document.querySelector('.recent').getBoundingClientRect().top -
      document.querySelector('.service-panel').getBoundingClientRect().top) < 1`, 'tablet overview columns');
    await checkOverview();
    await checkPage('tablet overview ' + width);
  }
  await click('#cost-summary');
  await visible('#costs-link[aria-current=page]');
  await text('#service-title', 'Recorded costs');
  await text('#costs', '1,674.50 USD');
  await text('#costs', '2 records excluded');
  await visible('#costs a[href$="kind=work"]');
  await checkPage('recorded costs');
  await click('#vehicle');
  await visible('#overview:focus');
  await click('#costs-link');
  await visible('#cost-history');
  await click('#logbook-link');
  await visible('#logbook-link[aria-current=page]');
  await text('#service-title', 'Logbook');
  await text('#entries', 'Nothing recorded yet');
  await click('#write[aria-label="Add logbook entry"]');
  await visible('#note input[name=occurred_on]:focus');
  await fill('#note textarea', 'Keep this draft');
  await checkPage('vehicle logbook');
  await click('#details-link');
  await visible('#details-link[aria-current=page]');
  if (await evaluate(`document.querySelector('#note').offsetHeight || document.querySelector('#write').offsetHeight`)) {
    throw new Error('Vehicle details retained the logbook form');
  }
  await text('#service-title', 'Vehicle details');
  await visible('#edit-vehicle[href]');
  if (!await evaluate(`location.href === document.querySelector('#vehicle').href + '/details'`)) {
    throw new Error('Vehicle details link did not select its view');
  }
  await text('#subject', 'Keep this note');
  await text('#subject', 'Model year');
  await checkPage('vehicle details');
  await evaluate(interceptOnce('/service-credits?lamp=brakes', {hold: true}));
  await click(brakes);
  await until('window.requestCount === 1', 'pending service credit request');
  if (await evaluate('!document.querySelector("#edit-vehicle").hidden')) throw new Error('Edit vehicle remained on a lamp');
  await visible(squawk + '[data-state=hold]');
  await click(work + '[data-state=idle][aria-label="Work · None in progress"]');
  await visible(work + '[aria-current=page]');
  await text('#subject h3', 'Recent work');
  await text('#subject', 'Winter service');
  await visible('#subject .activity-list a[href^="/app/work/"]');
  await evaluate('window.releaseRequest()');
  await visible('#start-work[aria-label="Add work record"]');
  await until('document.querySelector("#work-queue").hidden', 'empty work queue hidden');
  await checkPage('work lamp');
  if (await evaluate(`document.querySelector('.recent').offsetHeight ||
    document.querySelector('.overview-records').offsetHeight || document.querySelector('#subject .error')`)) {
    throw new Error('Work lamp retained unrelated sections');
  }
  await evaluate('history.back()');
  await visible(brakes + '[aria-current=page]');
  await text('#subject', 'No completed services');
  await evaluate('history.forward()');
  await text('#subject', 'Winter service');
  await click('#vehicle');
  await visible('.recent');
  if (await evaluate(`location.href !== document.querySelector('#vehicle').href ||
    document.querySelector('#note textarea').value !== 'Keep this draft'`)) {
    throw new Error('Returning from a lamp lost the vehicle overview or draft');
  }
  await click('#logbook-link');
  await visible('#note textarea');
  await fill('#note textarea', '');
  await click('#write[aria-expanded=true]');
  await click('#vehicle');
  await visible('#overview:focus');
}

async function checkProjection() {
  await visible(brakes + '[data-state=upcoming]');
  await call('Emulation.setDeviceMetricsOverride', {width: 1280, height: 1150, deviceScaleFactor: 1, mobile: false});
  await visible(squawk + '[data-state=hold]');
  await text('#active-count', '(1)');
  await visible(plate + '[data-state=soon] [data-symbol=registration]');
  await visible(plate + '[title*="Due soon"]');
  await text('#recent-activity', 'Winter service');
  await click('input[name=recent][value=""]');
  await text('#recent-activity .fill-group', 'fillups');
  await click('.fill-group');
  await text('#recent-activity details[open]', 'Example Stop');
  await click('.fill-group');
  await checkSquawkLamp();
  await checkCompact();
  await visible(battery + '[data-state=upcoming]');
  await click(battery);
  await text('.service-row[open]', 'Within first interval');
  if (await evaluate('!document.querySelector("#start-work").hidden')) throw new Error('Offered work for an upcoming reminder');
  await text('.service-row[open]', 'First interval ends at 13,000 mi');
  await evaluate('window.scrollTo(0, 0); document.querySelector(".lamp[data-key=oil]").focus()');
  await press('Enter', 13);
  await visible('#service-title:focus-visible');
  await visible('.service-row[open] a[href^="/app/work/"]');
  if (await evaluate('scrollY')) throw new Error('Selecting a visible service scrolled the dashboard');
  await text('.service-row[open]', 'Every 6 months');
  await text('.related-services h3', 'Related services');
  await text('.credits', 'Replaced filter');
  await checkPage('credited oil service');
  await press('Tab', 9);
  await visible('#start-work:focus-visible[aria-label="Add work record"]');
  await evaluate('document.querySelector("#vehicle").focus()');
  await press('Enter', 13);
  await visible('#overview:focus-visible');
  await checkOverview();
  await visible('#lamps + .projection #look-ahead[aria-expanded=false][aria-label="Look ahead"]');
  await text('#projection-point', 'Today · ');
  const today = await evaluate('document.querySelector("#projection-point").textContent');
  if (today.split(' · ').length !== 2) throw new Error('Look ahead repeated the recorded odometer');
  await evaluate('window.scrollTo(0, 0); document.querySelector("#look-ahead").focus()');
  await press('Enter', 13);
  await visible('#projection');
  if (await evaluate('scrollY || !document.querySelector("#end-projection").hidden')) {
    throw new Error('Opening Look ahead moved the dashboard or started a projection');
  }
  await press('Tab', 9);
  await visible('#distance:focus');
  await input('#distance', 1000);
  await text('#projection-point', '13,000 mi');
  await visible(battery + '[data-state=upcoming]');
  await input('#distance', 2500);
  await text('#projection-point', '14,500 mi');
  await text('#outlook', 'Newly due · Brake inspection');
  await text('#outlook', 'Check history · Battery check');
  await press('Escape', 27);
  await visible('#look-ahead:focus[aria-expanded=false]');
  await visible('#end-projection');
  await text('#projection-point', 'Projected · ');
  if (await evaluate('scrollY || !document.querySelector("#projection").hidden')) {
    throw new Error('Escape moved the dashboard or left Look ahead open');
  }
  await click(work);
  await visible(work + '[aria-current=page]');
  if (await evaluate('!document.querySelector("#start-work").hidden')) throw new Error('Offered work during projection');
  await click(oil);
  await visible(oil + '[aria-current=page][data-state=due]');
  if (await evaluate('!document.querySelector("#start-work").hidden')) throw new Error('Offered oil service during projection');
  await click(battery);
  await text('.service-row[open]', 'Check history at projection');
  await text('#projection-point', '14,500 mi');
  if (await evaluate('!document.querySelector("#manage-services").hidden')) throw new Error('Offered setup during projection');
  await click('#look-ahead');
  await visible('#look-ahead[aria-expanded=true]');
  if (await evaluate('document.querySelector("#distance").valueAsNumber !== 2500')) throw new Error('Lost projection distance');
  await click('#vehicle');
  await visible(battery + '[data-state=unknown][aria-label*="Check history at projection"] .lamp-mark');
  await text(battery + ' .lamp-mark', '?');
  await text('#meter', '12,000 mi');
  await visible('.compact a' + brakes + '[href$="/brakes"][aria-controls=reminders][data-state=future] .lamp-mark');
  await text(brakes + '[aria-label="Brakes · Coming due"][title="Brakes · Coming due"] .lamp-mark', '+');
  await visible(plate + '[data-state=soon]');
  await visible(squawk + '[data-state=hold]');
  await checkPage('look ahead');
  await evaluate(interceptOnce('&months=4', {hold: true}));
  await input('#months', 4);
  await until('window.requestCount === 1', 'pending projection');
  await click('#look-ahead');
  await click('#end-projection');
  await visible('#look-ahead:focus[aria-expanded=false]');
  await text('#projection-point', today);
  await visible(brakes + '[data-state=upcoming][aria-label="Brakes · Upcoming"][title="Brakes · Upcoming"]');
  await visible(battery + '[data-state=upcoming][aria-label="Battery · Upcoming"]');
  await evaluate('window.releaseRequest(); new Promise(resolve => requestAnimationFrame(() => resolve(true)))');
  if (await evaluate('!!document.querySelector("#service-status.error, .lamp[data-state=future], .lamp[data-state=upcoming] .lamp-mark")')) {
    throw new Error('Stale projection survived return to today');
  }
  await click('#look-ahead');
  await evaluate(interceptOnce('&months=5', {hold: true}));
  await input('#months', 5);
  await until('window.requestCount === 1', 'pending projection before collapse');
  await click('#look-ahead');
  await evaluate('window.releaseRequest()');
  await visible('#service-status.error');
  await text('#projection-point', today);
  if (await evaluate('document.querySelector("#projection-offset").textContent')) {
    throw new Error('Unavailable projection left a trip distance in the bar');
  }
  await evaluate('document.querySelector("#service-status + button").focus()');
  await press('Enter', 13);
  await visible('#look-ahead:focus[aria-expanded=false]');
  await text('#projection-point', 'Projected · ');
  await click('#end-projection');
}

async function checkWheelServices() {
  // Neither service has a reminder or a matching wheel change. The shared
  // symbol places them together without using balancing as a mounting date.
  const visit = await evaluate(`import('/app/shell.js').then(async ({creator}) => {
    const vehicle_id = location.pathname.split('/')[3];
    const service = creator('services');
    const mount = await service({name: 'Mount track tires', indicator: 'tires'});
    const balance = await service({name: 'Balance track wheels', indicator: 'tires'});
    const complete = (completed_on, service_id, notes) => creator('work-records')({
      vehicle_id, completed_on, summary: 'Track preparation', provider_kind: 'in_house', services: [{service_id, notes}]
    });
    await complete('2025-01-01', mount, 'Rear pair');
    await complete('2025-01-10', balance, 'All wheels');
    return complete('2025-02-01', mount, 'Front pair');
  })`);
  await click('.lamp[data-key=tires][href$="/wheels"]');
  await text('#subject .row:has(a[href$="kind=wheels"])', 'Wheel changes');
  await text('#subject .wheel-changes:has(.activity-list) ~ .related-services:last-child h3', 'Related services');
  await text('.credits .interval', '31 days');
  await text('.credits', 'Balance track wheels');
  if (await evaluate(`document.querySelectorAll('.credits a').length !== 3 ||
    document.querySelectorAll('.credits .interval-bar').length !== 1`)) {
    throw new Error('Related services mixed symbols or measured an interval across different services');
  }
  await checkPage('related wheel services');
  await click('.credits a[href="/app/work/' + visit + '"]');
  await text('#work-title', 'Track preparation');
  await text('#work-services', 'Front pair');
  await evaluate('history.back()');
  await visible('.lamp[data-key=tires][aria-current=page]');
  await text('.credits', 'Front pair');
}

async function checkChangedInterval() {
  await visible('.lamp[data-key=oil][data-state=due]');
  await click('#all-services');
  await visible('.service-row');
  const recorded = await evaluate('document.querySelector("#reminders").textContent');
  await click('#vehicle');
  await click('#look-ahead');
  await input('#distance', 2500);
  await text('#outlook', 'Brake inspection');
  // Simulate a second editor changing the interval without a new reading.
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const id = location.pathname.split('/')[3];
    const {data} = await read('vehicles/' + id + '/service-schedules');
    const path = 'service-schedules/' + data.schedules.find(s => s.source === 'owner').id;
    const rule = await read(path);
    await request(path, {method: 'PUT', version: rule.version, value: {...rule.data, interval_months: 1200}});
  })`);
  await input('#months', 1);
  await text('#service-status.error', 'Reload');
  await visible('.lamp[data-key=oil][data-state=due]');
  await visible(brakes + '[data-state=upcoming]');
  await click('#end-projection');
  await visible('.lamp[data-key=oil][data-state=due]');
  await click('#all-services');
  if (await evaluate('document.querySelector("#reminders").textContent') !== recorded) {
    throw new Error('Returning to today replaced the original reminders');
  }
  await click('#vehicle');
  await navigate(await evaluate('location.href'));
  await visible('.lamp[data-key=oil][data-state=upcoming]');
}

async function checkInk() {
  const alpha = await evaluate(`(async () => {
    const src = document.querySelector('#symbol-preview .custom-symbol').style.maskImage;
    const image = new Image();
    image.src = src.slice(5, -2);
    await image.decode();
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d');
    ctx.drawImage(image, 0, 0);
    return [...ctx.getImageData(0, 0, 3, 1).data].filter((_, i) => i % 4 === 3);
  })()`);
  if (alpha.join() !== '255,95,0') throw new Error('Incorrect lamp ink opacity: ' + alpha);
}

async function cropOpaqueImage() {
  await evaluate(`(async () => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 3;
    const ctx = canvas.getContext('2d');
    ['black', '#a0a0a0', 'white'].forEach((color, i) => {
      ctx.fillStyle = color;
      ctx.fillRect(i, 0, 1, 3);
    });
    const transfer = new DataTransfer();
    const blob = await new Promise(resolve => canvas.toBlob(resolve));
    transfer.items.add(new File([blob], 'symbol.png', {type: blob.type}));
    const input = document.querySelector('#symbol-file input');
    input.files = transfer.files;
    input.dispatchEvent(new Event('change'));
  })()`);
  await saveCrop();
  await closeCrop();
  await checkInk();
}

async function checkUnknownLamp() {
  await checkOverview();
  if (!await evaluate(`(() => {
    const lamp = document.querySelector('.lamp[data-state=unknown]:has(.custom-symbol)');
    const mark = lamp.querySelector('.lamp-mark');
    const amber = getComputedStyle(document.querySelector('.lamp[data-key=registration] .icon')).color;
    return lamp.getAttribute('aria-label').includes('Incomplete history') &&
      mark?.textContent === '?' && mark.offsetWidth && getComputedStyle(mark).color === amber &&
      getComputedStyle(lamp.querySelector('.custom-symbol')).color === amber &&
      getComputedStyle(document.querySelector('.lamp[data-key=brakes] .icon')).color !== amber;
  })()`)) throw new Error('Missing amber question mark or incorrect service lamp color');
}

// Drop a successful response after the database commit. Count any PUTs
// until the test confirms the retry or simulates another editor.
async function loseSave(form) {
  await evaluate(`{
    const send = window.fetch;
    let writes = 0;
    window.finishLoss = () => {
      window.fetch = send;
      return writes;
    };
    window.fetch = async (url, options) => {
      const response = await send(url, options);
      if (options?.method === 'PUT' && ++writes === 1 && response.ok) {
        window.savedPath = url.slice('/api/v1/'.length);
        throw new TypeError('Lost save response');
      }
      return response;
    };
  }`);
  await click(form + ' button');
  await text(form + ' [role=status]', 'Could not confirm the save');
}

async function checkSymbolRetry() {
  await cropOpaqueImage();
  await loseSave('#symbol-form');
  await click('#close-setup');
  await click('#manage-services');
  await click('#save-symbol');
  await visible('#interval-form button');
  if (await evaluate('window.finishLoss()') !== 1) throw new Error('Duplicated the symbol update');
  await checkInk();
  if (await evaluate('document.querySelector("#interval-form input[name=months]").value') !== '9') {
    throw new Error('Recovering the symbol lost the pending interval');
  }
}

async function checkIntervalConflict() {
  await loseSave('#interval-form');
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    window.finishLoss();
    const {data, version} = await read(window.savedPath);
    await request(window.savedPath, {method: 'PUT', version, value: {...data, notes: 'Concurrent edit'}});
  })`);
  await click('#interval-form button');
  await text('#interval-form [role=status]', 'This item changed');
  if (await evaluate(`import('/app/shell.js').then(async ({read}) => (await read(window.savedPath)).data.notes)`) !== 'Concurrent edit') {
    throw new Error('Retry overwrote another editor’s notes');
  }
}

// Lose the service request before delivery and the interval response
// after commit. Reopening must leave both the draft and receipt intact.
async function retryCreate(form, delivered) {
  await evaluate(`{
    const send = window.fetch;
    let first;
    window.retriedCreate = false;
    window.fetch = async (url, options) => {
      if (options?.method !== 'POST') return send(url, options);
      const key = options.headers['Idempotency-Key'];
      if (first) {
        window.fetch = send;
        window.retriedCreate = !!key && key === first.key && options.body === first.body && url === first.url;
        return send(url, options);
      }
      first = {url, key, body: options.body};
      if (${delivered} && !(await send(url, options)).ok) throw new Error('Setup create failed');
      throw new TypeError('Interrupted create');
    };
  }`);
  await click(form + ' button');
  await text(form + ' [role=status]', 'Could not confirm the save');
  await click('#close-setup');
  await checkFillupTarget('_blank');
  await click('#manage-services');
  await visible('#discard-draft');
  if (await evaluate('!!document.querySelector("#service-setup :is(input, select):enabled")')) {
    throw new Error('Unconfirmed creation can change before a retry');
  }
  if (!delivered) await checkInk();
  await click(form + ' button');
  await until('window.retriedCreate', 'same create body and key');
}

async function checkCustomLamp() {
  await click('#all-services');
  await click('#manage-services');
  await visible('#symbol-form input[name=name]');
  await fill('#symbol-form input[name=name]', 'Track inspection and brake fluid check');
  await selectImage('#symbol-file input', 180);
  await saveCrop();
  await closeCrop();
  await visible('#symbol-preview .custom-symbol');
  await cropOpaqueImage();
  await checkPage('create a service');
  await retryCreate('#symbol-form', false);
  await visible('#interval-form button');
  await checkInk();
  await fill('#interval-form input[name=months]', 6);
  await fill('#interval-form input[name=distance]', 2000);
  await checkPage('set owner interval');
  await retryCreate('#interval-form', true);
  await visible('.compact .lamp[data-state=unknown] .custom-symbol');
  await checkFillupTarget('_self');
  await text('#reminders', '0 services due · 1 unknown');
  await text('#reminders', 'Track inspection');
  await click('#vehicle');
  await checkLampRows(375, [4, 4], true);
  await checkUnknownLamp();
  await checkLampRows(950, [8]);
  await click('#lamp-format');
  await visible('.lamp-name');
  await checkLampRows(950, [8]);
  await checkUnknownLamp();
  await checkLampRows(680, [4, 4], true);
  await checkLampRows(375, [3, 3, 2], true);
  await checkPage('phone with a long custom service label');
  await checkLampRows(1280, [8]);
  await click('#lamp-format');
  const custom = await evaluate('document.querySelector("#vehicle").pathname') + '/track_inspection_and_brake_fluid_check';
  await visible('.lamp[href="' + custom + '"] .custom-symbol');
  const service = await evaluate('document.querySelector(".lamp:has(.custom-symbol)").dataset.key');
  await evaluate(`import('/app/shell.js').then(async ({creator}) => {
    const vehicle_id = location.pathname.split('/')[3];
    for (const [completed_on, reading] of [['2025-03-01', 300], ['2025-04-01', 750]]) {
      const odometer_out_id = await creator('odometer-readings')({vehicle_id, observed_on: completed_on, reading, unit: 'mi'});
      await creator('work-records')({vehicle_id, completed_on, odometer_out_id, summary: 'Track check', provider_kind: 'in_house',
        services: [{service_id: '${service}', notes: 'Track log'}]});
    }
  })`);
  await evaluate(interceptOnce('/service-credits?lamp=' + service));
  await click('.lamp:has(.custom-symbol)');
  if (await evaluate('location.href') !== origin + custom) throw new Error('Custom lamp lost its readable link');
  await visible('#subject .error + button');
  await click('#subject .error + button');
  await text('.credits .interval', '31 days · 450 mi');
  await visible('.credits a[href^="/app/work/"]');
  await checkPage('custom service intervals');
  const bookmark = await evaluate('location.href');
  await navigate(origin + '/');
  await visible('#vehicles a');
  await navigate(bookmark);
  await visible('.lamp[aria-current=page] .custom-symbol');
  await click('#log-fillup');
  await visible('#cancel-fillup[href]');
  if (await evaluate('document.querySelector("#cancel-fillup").href') !== bookmark) throw new Error('Fillup lost the custom lamp');
  await click('#cancel-fillup');
  await visible('.lamp[aria-current=page] .custom-symbol');
  await text('#service-title', 'Track inspection and brake fluid check');
  await text('.credits .interval', '31 days · 450 mi');
  await click('#manage-services');
  await text('#interval-form button', 'Save interval');
  await visible('#interval-form button');
  if (await evaluate('document.querySelector("#service-choice").value') !== service) throw new Error('Lost selected lamp');
  await click('#interval-form input[name=enabled]');
  await fill('#interval-form input[name=distance]', '');
  await loseSave('#interval-form');
  await click('#interval-form button');
  await until('!document.querySelector(".lamp .custom-symbol")', 'disabled service disappeared');
  if (await evaluate('window.finishLoss()') !== 1) throw new Error('Duplicated the interval update');
  await checkPage('changed owner interval');

  await click('.lamp[data-key=oil]');
  await click('#manage-services');
  await visible('#interval-form button');
  await fill('#interval-form input[name=months]', 9);
  await checkSymbolRetry();
  await fill('#service-symbol', 'service');
  await evaluate('document.querySelector("#service-symbol").dispatchEvent(new Event("change"))');
  // An interrupted request can also leave the original version untouched.
  await evaluate(interceptOnce('/api/v1/services/', {method: 'PUT'}));
  await click('#save-symbol');
  await text('#symbol-form [role=status]', 'Could not confirm the save');
  await click('#save-symbol');
  await visible('#interval-form button');
  if (await evaluate('document.querySelector("#interval-form input[name=months]").value') !== '9') {
    throw new Error('Symbol update replaced the interval draft');
  }
  await checkIntervalConflict();
  await click('#close-setup');
  await visible('.lamp[data-key=service]');
  await visible('.lamp[data-key=oil][data-state=unset]');
}

async function checkPhoneSummary(width, labels) {
  if (!await evaluate(`(() => {
    const stats = document.querySelector('.instrument-stats');
    const captions = [...document.querySelectorAll('.instrument-stats small')];
    return captions.length === 2 && captions.every(caption => caption.offsetHeight > 0 && caption.offsetHeight < 22) &&
      Math.abs(document.querySelector('#ownership').offsetTop - document.querySelector('#meter').offsetTop) <= 1 &&
      stats.scrollWidth <= stats.clientWidth && stats.getBoundingClientRect().bottom <=
        document.querySelector('#primary-lamps').getBoundingClientRect().top;
  })()`)) {
    const bounds = await evaluate(`[...document.querySelectorAll('.instrument-stats > *, .instrument-stats small')]
      .map(node => [node.id || node.className, node.offsetTop, node.offsetHeight, node.offsetWidth, node.scrollWidth])`);
    throw new Error('Vehicle summary did not fit at ' + width + 'px with labels ' + labels + ' ' + JSON.stringify(bounds));
  }
}

async function checkPhoneComparison(offset = '') {
  await visible('#look-ahead[aria-expanded=false]');
  if (offset) await visible('#end-projection[aria-label="Back to today"]');
  for (const width of [320, 375]) {
    await call('Emulation.setDeviceMetricsOverride', {width, height: 812, deviceScaleFactor: 1, mobile: true});
    for (const labels of [true, false]) {
      await click('#lamp-format');
      await visible('#lamp-format[aria-pressed=' + labels + ']');
      await checkPrimary(true);
      await checkPanelRows(labels ? [3, 3, 2] : [4, 4]);
      if (!offset) await checkPhoneSummary(width, labels);
      if (!await evaluate(`(() => {
        const bar = document.querySelector('.projection-bar');
        const items = [...bar.children].filter(item => item.offsetHeight);
        const summary = items[1];
        const offset = ${JSON.stringify(offset)};
        return bar.offsetHeight === 44 && items.length === (offset ? 3 : 2) &&
          !!bar.querySelector('.control-label').offsetHeight === ${labels} &&
          (offset ? summary.textContent === offset : summary.textContent.startsWith("Today · ")) &&
          summary.offsetHeight < 24 && bar.scrollWidth === bar.clientWidth &&
          items.every((item, i) => item.offsetWidth >= 44 && item.scrollWidth <= item.clientWidth &&
            (!i || item.getBoundingClientRect().left >= items[i - 1].getBoundingClientRect().right));
      })()`)) {
        const bounds = await evaluate(`[...document.querySelectorAll('.projection-bar, .projection-bar > *')]
          .map(e => [e.id || e.className, e.offsetWidth, e.offsetHeight, e.scrollWidth])`);
        throw new Error('Look ahead did not fit at ' + width + 'px with labels ' + labels + ' ' + JSON.stringify(bounds));
      }
      if (!offset) continue;
      await click('#look-ahead');
      await visible('#projection');
      if (!await evaluate(`(() => {
        const bar = document.querySelector('.projection-bar');
        return !bar.querySelector('.projection-offset').offsetHeight && bar.querySelector('.projection-point').offsetHeight &&
          bar.offsetHeight === 44 && bar.scrollWidth === bar.clientWidth;
      })()`)) throw new Error('Expanded Look ahead repeated the sliders or lost the target at ' + width + 'px with labels ' + labels);
      await click('#look-ahead');
    }
  }
}

async function checkPhoneService() {
  await visible('.compact ' + brakes);
  await touch('touchStart', brakes);
  await touch('touchEnd');
  await text('#service-title:focus', 'Brakes');
  await visible(brakes + '[aria-current=page]');
  await text('.service-row[open]', '14,500 mi');
  if (!await evaluate(`(() => {
    const lamp = document.querySelector('${brakes}');
    const frame = getComputedStyle(lamp, '::after');
    return frame.borderStyle === 'solid' && (frame.outlineStyle === 'dashed') === (lamp.dataset.state === 'future');
  })()`)) throw new Error('The selected lamp lost its frame or displayed the wrong Look ahead outline');
  if (!await evaluate(`(() => {
    const rect = css => document.querySelector(css).getBoundingClientRect();
    const top = parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop);
    return rect('#service-title').top >= top && rect('.service-row[open]').bottom <= innerHeight;
  })()`)) throw new Error('Phone service details outside the viewport');
  await checkPage('phone service lamp');
  await evaluate('window.scrollTo(0, 0)');
  await touch('touchStart', 'h1 #vehicle');
  await touch('touchEnd');
  await visible('#overview:focus');
  await checkOverview();
  if (await evaluate('scrollY')) throw new Error('Returning to the overview scrolled past the banner');
}

await run(async () => {
  await checkInitialReminders();
  const coupeURL = await evaluate('location.href');
  await checkBannerPosition(coupeURL);
  await checkBannerPhoto();
  await checkPanelAppearance();
  await checkVehiclePages();
  await checkProjection();
  await checkChangedInterval();
  await checkCustomLamp();
  await evaluate(`import('/app/shell.js').then(({creator}) => creator('squawks')({
    vehicle_id: location.pathname.split('/')[3], observed_on: '2025-12-09', summary: 'Check cabin light'
  }))`);
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const {version} = await read('me/preferences');
    await request('me/preferences', {method: 'PATCH', version, value: {date_format: 'dmy_text'}});
  })`);
  await call('Emulation.setEmulatedMedia', {features: [
    {name: 'prefers-color-scheme', value: 'dark'}, {name: 'prefers-reduced-motion', value: 'reduce'}
  ]});
  await phone();
  await navigate(coupeURL);
  await text('#active-count', '(2)');
  await visible(brakes);
  await visible('#lamp-format[aria-pressed=false]');
  if (await evaluate(`document.querySelector('.lamp-name').offsetHeight || !document.querySelector('#meter small').offsetHeight`)) {
    throw new Error('Compact phone dashboard retained lamp labels or hid the meter date');
  }
  await touch('touchStart', '#lamp-format');
  await touch('touchEnd');
  await visible('#lamp-format[aria-pressed=true]');
  await visible('.lamp-name');
  await visible('#look-ahead .control-label');
  await checkPrimary(true);
  await checkPanelRows([3, 3, 2]);
  await checkPage('phone with labels');
  await touch('touchStart', '#lamp-format');
  await touch('touchEnd');
  await visible('#lamps.compact');
  await touch('touchStart', '#details-link');
  await touch('touchEnd');
  await text('#subject', 'Keep this note');
  await touch('touchStart', '#switcher #context');
  await touch('touchEnd');
  await visible('#picker:popover-open');
  await touch('touchStart', '#switcher .icon');
  await touch('touchEnd');
  await until('!document.querySelector("#picker:popover-open")', 'picker closed by the arrow');
  await visible('#details-link[aria-current=page]');
  await touch('touchStart', '#vehicle');
  await touch('touchEnd');
  await visible('.recent');
  await checkPhoneService();
  await evaluate(`import('/app/overview.js').then(({showMeter}) => showMeter({
    reading: 12000, unit: 'mi', observed_on: '2025-12-09', distance_owned: 9850, acquired_on: '2022-02-01'
  }))`);
  await text('#meter small', 'Recorded 9 Dec 2025');
  await text('#ownership small', 'Since acquisition · 2022');
  await checkPhoneComparison();
  await touch('touchStart', '#look-ahead');
  await touch('touchEnd');
  await visible('#projection');
  await input('#distance', 2500);
  await text('#projection-point', '14,500 mi');
  await text('#travel', '+2,500 mi');
  await checkPage('phone Look ahead');
  await click('#look-ahead');
  await visible('#projection-offset');
  await text('#projection-offset', '+2,500 mi');
  await checkPhoneService();
  await click('#look-ahead');
  await input('#months', 24);
  await input('#distance', 15000);
  await text('#projection-point', '27,000 mi');
  await click('#look-ahead');
  await checkPhoneComparison('+24 mo · +15,000 mi');
  await click('#end-projection');
  await text('#projection-point', 'Today · ');
  await visible(brakes + '[data-state=upcoming]');
  await touch('touchStart', squawk);
  await touch('touchEnd');
  await visible('#active-squawks:focus');
  await text('#active-count', '(2)');
  if (await evaluate(`getComputedStyle(document.querySelector('#active-squawks'), '::before').animationName !== 'none'`)) {
    throw new Error('Squawk highlight ignored reduced motion');
  }
  if (await evaluate('!!document.querySelector("#squawks details[open]")')) {
    throw new Error('The squawk lamp chose one of several active reports');
  }
  await navigate(origin + '/');
  await visible('#vehicles a:has(img)');
  await click('#vehicles a:not(:has(img))');
  await text('#vehicle', 'Test van');
  await checkOverview();
  await visible('.compact ' + brakes);
  await text('#recent-activity', 'Registration');
  await visible('input[name=recent][value=""]:checked');
  await checkPage('phone without service schedules');
  await call('Emulation.setDeviceMetricsOverride', {width: 834, height: 1194, deviceScaleFactor: 1, mobile: true});
  await checkOverview();
  await evaluate('document.querySelector("#lamp-format").focus()');
  await press('Enter', 13);
  await visible('.lamp-name');
  await visible('#lamp-format[aria-pressed=true][title="Hide labels"]');
  await checkPage('empty service panel');
  await checkBannerResize();
  await checkBannerStripes();
  await call('Emulation.setDeviceMetricsOverride', {width: 1280, height: 1150, deviceScaleFactor: 1, mobile: false});
  await visible(plate + '[data-state=upcoming][title*="Renew by"]');
  await click('#look-ahead');
  await text('#projection-point', 'Today · ');
  await text('#outlook', 'No active service reminders');
  const today = await evaluate('document.querySelector("#projection-point").textContent');
  await input('#distance', 1500);
  await text('#projection-point', '9,500 km');
  await visible(plate + '[data-state=upcoming]');
  await input('#months', 1);
  await text('#outlook', 'Registration reminder · Renew by');
  await visible(plate + '[data-state=future][aria-label*="Upcoming reminder"] .lamp-mark');
  await click(brakes);
  await visible(plate + '[data-state=future] .lamp-mark');
  await input('#months', 2);
  await text('#outlook', 'Newly due · Registration');
  await visible(plate + '[data-state=future][aria-label*="Coming due"] .lamp-mark');
  await text('#projection-point', '9,500 km');
  await text('#meter', '8,000 km');
  await checkPage('projection without service schedules');
  await input('#months', 0);
  await input('#distance', 0);
  await text('#projection-point', today);
  await visible('#look-ahead[aria-expanded=true]');
  if (await evaluate('!document.querySelector("#end-projection").hidden')) throw new Error('Zero horizon still projected');
  await visible(plate + '[data-state=upcoming]');
  await input('#months', 2);
  await visible(plate + '[data-state=future]');
  await click('#end-projection');
  await visible(plate + '[data-state=upcoming]');
  await visible('#manage-services');
  await click('#vehicle');
  await click('#all-services');
  await text('#reminders', 'No active service reminders');
  await visible('#manage-services');
  await click(plate);
  await text('#service-title', 'Registration');
  await text('#subject', 'Current coverage ends');
  await text('#subject .activity-list', 'Registration');
  await checkPage('registration lamp');
  await click('#subject a[href$="kind=registration"]');
  await visible('#kind-list a[aria-current=true][href="#kind=registration"]');
  await text('#activity', 'Registration');

  const truck = await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle_id = (await read('vehicles')).data.vehicles.find(v => v.display_name === 'Truck 0').id;
    await creator('work-records')({vehicle_id, started_on: '2025-12-01', summary: 'Fit hitch', provider_kind: 'in_house'});
    return vehicle_id;
  })`);
  await navigate(origin + '/app/vehicle/' + truck);
  await text('#meter', 'Unknown');
  await visible(squawk + '[data-state=idle]');
  await text('#open-work', '1 open work record');
  await click(work + '[data-state=open][aria-label="Work · In progress"]');
  await visible('#work-queue');
  await text('#open-jobs', 'Fit hitch');
  await text('#open-jobs', 'Started 1 Dec 2025');
  await click('#vehicle');
  await visible('#overview:focus');
  await visible(plate + '[data-state=unset][title="Vehicle registration · No renewal date"]');
  await click('#look-ahead');
  await text('#travel', 'No reading');
  if (!await evaluate('document.querySelector("#distance").disabled')) throw new Error('Enabled distance without a reading');
  await text('#outlook', 'No active service reminders');
  await text('#projection-point', 'Today · ');
  if (await evaluate('document.querySelector("#projection-point").textContent.includes("No reading")')) {
    throw new Error('Idle Look ahead repeated the missing odometer');
  }
  const start = await evaluate('document.querySelector("#projection-point").textContent.split(" · ")[1]');
  await input('#months', 2);
  await text('#projection-point', 'Projected · ');
  await text('#projection-point', 'No reading');
  await text('#projection-offset', '+2 mo');
  if (await evaluate(`document.querySelector("#projection-point").textContent.includes(${JSON.stringify(start)})`)) {
    throw new Error('Date did not advance without a reading');
  }
  await checkPage('projection without a reading');
  await visible(squawk + '[data-state=idle][title*="View history"]');
  await evaluate('document.querySelector(".lamp[data-key=squawk]").focus()');
  await press('Enter', 13);
  await text('#subject .activity-list', 'Nothing recorded yet');
  await click('#subject a[href$="kind=squawk"]');
  await visible('#kind-list a[aria-current=true][href="#kind=squawk"]');
  await text('#activity-range', 'No matching records');

  const unavailable = await call('Page.addScriptToEvaluateOnNewDocument', {source: interceptOnce('/content')});
  await navigate(coupeURL);
  await until('window.requestCount === 1', 'unavailable vehicle thumbnail');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier: unavailable.identifier});
  await text('#switcher .thumb', 'Te');
  await checkBannerStripes();
  await checkWheelServices();
});
