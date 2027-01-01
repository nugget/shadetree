import {call, checkPage, click, coupe, evaluate, fill, input, interceptOnce, navigate, origin, phone, press, run, selector,
  text, touch, until, visible, waitForTab, withTab} from './driver.mjs';

async function choose(css, label) {
  await visible(css);
  await evaluate(`{
    const select = ${selector(css)};
    select.value = [...select.options].find(option => option.text === ${JSON.stringify(label)} && !option.disabled).value;
    select.dispatchEvent(new Event('change', {bubbles:true}));
  }`);
}

async function open(label) {
  await click('#add-measurement');
  await choose('#measurement-kind', label);
}

const timestamp = () => evaluate(selector('#measurement-time time') + '.dateTime');

async function dateOnly(day) {
  await click('#measurement-time');
  await input('#edit-time [name=day]', day);
  if (await evaluate(selector('#edit-time [name=clock]') + '.value')) throw new Error('Changed day kept the current clock');
  await click('#edit-time .primary');
  if (await timestamp() !== day) throw new Error('Date-only entry acquired a time');
}

async function editTime() {
  const opened = await timestamp();
  await evaluate(selector('#measurement-time') + '.focus()');
  await press('Enter', 13);
  await visible('#edit-time[open]');
  await checkPage('measurement date and time on phone');
  await input('#edit-time [name=day]', '2025-12-01');
  await press('Escape', 27);
  await visible('#measurement-time:focus');
  if (await timestamp() !== opened) throw new Error('Cancel changed the measurement time');
  await click('#measurement-time');
  await click('#date-only');
  if (await timestamp() !== opened.slice(0, 10)) throw new Error('Date only kept the clock');
  await click('#measurement-time');
  for (const [day, clock] of [['2026-03-08', '02:30'], ['2026-11-01', '01:30']]) {
    await input('#edit-time [name=day]', day);
    await input('#edit-time [name=clock]', clock);
    await click('#edit-time .primary');
    await visible('#time-source:invalid');
  }
  await choose('#time-source', 'Second · UTC-06:00');
  await click('#edit-time .primary');
  if (Date.parse(await timestamp()) !== Date.parse('2026-11-01T07:30:00Z')) throw new Error('Wrong repeated hour');
  await click('#measurement-time');
  const before = await evaluate('Date.now()');
  await click('#now');
  if (!(Date.parse(await timestamp()) >= before)) throw new Error('Use now did not refresh the timestamp');
}

// Let the write commit, then lose its response and optionally the first confirming read.
async function loseResponse(suffix, method, confirmPath) {
  await evaluate(`{
    const send = window.fetch;
    window.lostResponse = false;
    window.fetch = async (url, options) => {
      const result = await send(url, options);
      if (!url.endsWith(${JSON.stringify(suffix)}) || options.method !== '${method}' || !result.ok) return result;
      window.fetch = send;
      window.lostResponse = true;
      ${confirmPath ? interceptOnce(confirmPath) : ''}
      return new Response(null, {status: 503});
    };
  }`);
}

// Close and reopen the dialog to make sure a retry continues the original submission.
async function interruptedSave(suffix) {
  const original = await timestamp();
  await loseResponse(suffix, 'POST');
  await click('#save-measurement');
  await text('#measurement-status', 'Could not confirm');
  await click('#cancel-measurement');
  await click('#add-measurement');
  await text('#save-measurement', 'Retry measurement');
  if (!await evaluate(selector('#measurement-kind') + '.matches(":disabled")')) throw new Error('Retry allowed changing the type');
  if (!await evaluate(selector('#measurement-time') + '.matches(":disabled")') || await timestamp() !== original) {
    throw new Error('Retry changed or unlocked the measurement time');
  }
  await click('#save-measurement');
}

async function vehicleReadings() {
  await click('#logbook-link');
  await click('#write');
  await fill('#note textarea', 'Keep this draft');
  await evaluate(interceptOnce('/api/v1/metrics'));
  await click('#add-measurement');
  await click('button[aria-label="Retry measurement choices"]');
  await visible('#measurement-meter');
  if (await evaluate(selector('#measurement-checkpoint') + '.getClientRects().length')) throw new Error('Vehicle offered a job checkpoint');
  await fill('#measurement-meter', '-1');
  await click('#save-measurement');
  await text('#measurement-status', 'nonnegative');
  await fill('#measurement-meter', '12345.6');
  await dateOnly('2026-01-02');
  await checkPage('vehicle odometer');
  await interruptedSave('/odometer-readings');
  await text('#meter', '12,345.6 mi');
  await visible('#logbook-link[aria-current=page]');
  await visible('#note textarea');
  if (await evaluate(selector('#note textarea') + '.value !== "Keep this draft"')) throw new Error('Measurement erased a note');
  await fill('#note textarea', '');
  await click('#write');
  await click('#back-to-overview');
}

async function fourWheels(name) {
  await open(name);
  await visible('#wheel-readings');
  if (!await evaluate(`!document.querySelector('#measurement-layout:not(:disabled) option[value=single]') &&
    document.querySelectorAll('#wheel-values input:required').length === 4 &&
    !document.querySelector('#one-reading').getClientRects().length`)) {
    throw new Error(name + ' allowed a partial check');
  }
}

async function pressureCheck() {
  await fourWheels('Tire pressure');
  await text('#pressure-heading', 'Add recommended cold pressures');
  await click('#measurement-pressure [value=bar]');
  await input('[data-position=left_front]', '2.20');
  const original = await timestamp();
  await click('#edit-pressures');
  const tab = await waitForTab(url => url.endsWith('/edit#tire-pressures'), 'tire pressure editor');
  // Check the first gauge reading before finishing the edit in the other tab.
  await call('Page.bringToFront');
  await visible('#pressure-reference');
  await call('Target.activateTarget', {targetId: tab.targetId});
  await withTab(tab.targetId, async () => {
    await visible('#tire-pressures h2');
    await input('[name=front_tire_pressure]', '32');
    await input('[name=rear_tire_pressure]', '36');
    await input('[name=tire_pressure_source]', 'Door jamb label · normal load');
    await click('#vehicle-editor .primary');
    await visible('#meter[href]');
    await click('#details-link');
    await text('#subject', 'Recommended cold tire pressures');
    await text('#subject', '32 psi');
    await text('#subject', '36 psi');
  });
  await text('#pressure-source', 'Door jamb label · normal load');
  await text('#pressure-values > div:first-child', '≈ 2.21 bar');
  await text('#pressure-values > div:first-child', '32 psi');
  await text('#pressure-values > div:last-child', '≈ 2.48 bar');
  await text('#pressure-values > div:last-child', '36 psi');
  await evaluate(selector('#measurement-pressure [value=bar]') + '.focus()');
  await press('ArrowRight', 39);
  await text('#pressure-values', '≈ 220.6 kPa');
  await click('#measurement-pressure [value=bar]');
  if (await timestamp() !== original ||
      await evaluate(`[...document.querySelectorAll('#wheel-values input')].map(i => i.value).join()`) !== '2.20,,,') {
    throw new Error('Setting recommended pressures changed the open observation or filled a reading');
  }
  await checkPage('tire pressure with converted recommendations');
  await fill('[data-position=right_front]', '2.30');
  await fill('[data-position=left_rear]', '2.40');
  await click('#save-measurement');
  await visible('[data-position=right_rear]:invalid');
  await fill('[data-position=right_rear]', '2.40');
  await click('#save-measurement');
  await text('#measurement-saved', 'Tire pressure');
}

async function treadCheck() {
  await evaluate(interceptOnce('/wheel-equipment'));
  await open('Tire tread depth');
  await text('#wheel-status', 'Could not check');
  await evaluate(interceptOnce('/wheel-equipment', {hold: true, fail: false}));
  await click('button[aria-label="Retry wheel positions"]');
  await choose('#measurement-layout', '6 · Dually');
  await click('#measurement-tread [value="32nds"]');
  await input('[data-position=right_front]', '7.00');
  await input('[data-position=left_rear_inner]', '0');
  await evaluate('window.releaseRequest()');
  await until('!document.querySelector("#wheel-status").textContent', 'wheel lookup');
  await choose('#measurement-layout', '4 · Car');
  if (!await evaluate(`document.querySelector('[data-position=right_front]').value === '7.00' &&
    !document.querySelector('[data-position=left_rear]').value`)) throw new Error('Reassigned a tread reading');
  await choose('#measurement-layout', '6 · Dually');
  await input('#measurement-point', 'Center');
  await input('#measurement-notes', 'Center grooves');
  await click('#save-measurement');
  await text('#measurement-saved', 'Tire tread depth');
  if (!await evaluate(`import('/app/activity.js').then(async ({measurementData}) => {
    const vehicle = location.pathname.split('/').pop();
    const {measurement_sets: sets} = await measurementData('vehicles/' + vehicle + '/measurement-sets');
    return sets.some(({readings}) => readings.length === 2 && readings.every(r => r.unit === '32nds' && r.point === 'Center') &&
      readings.some(r => r.position === 'right_front' && r.value === '7.00') &&
      readings.some(r => r.position === 'left_rear_inner' && r.value === '0'));
  })`)) throw new Error('Lost manual layout, tread depth units or point');
  await correctTreadCheck();
}

async function correctTreadCheck() {
  await text('#recent-activity', 'Center grooves');
  await evaluate(`[...document.querySelectorAll('#recent-activity summary')]
    .find(row => row.textContent.includes('Center grooves')).click()`);
  const edit = '#recent-activity details[open] [data-edit-measurement]';
  await click(edit);
  await visible('#wheel-values [data-position=left_rear_inner]');
  if (!await evaluate(`document.querySelectorAll('#wheel-values input').length === 2 &&
    document.querySelector('#measurement-layout').disabled &&
    document.querySelector('[data-position=right_front]').value === '7.00' &&
    document.querySelector('[data-position=left_rear_inner]').value === '0' &&
    document.querySelector('#measurement-tread :checked').value === '32nds'`)) {
    throw new Error('Correction replaced the two recorded dually positions with the current layout');
  }
  await input('[data-position=left_rear_inner]', '5.50');
  await dateOnly('2025-11-03');
  const path = 'measurement-sets/' + await evaluate(selector(edit) + '.dataset.editMeasurement');
  await loseResponse(path, 'PUT', path);
  await click('#save-measurement');
  await text('#measurement-status', 'Could not confirm');
  await click('#cancel-measurement');
  if (!await evaluate(selector(edit) + '.disabled')) throw new Error('Correction available during a pending save');
  await click('#add-measurement');
  await text('#save-measurement', 'Retry measurement');
  await click('#save-measurement');
  await text('#measurement-saved', 'Measurement corrected.');
  if (!await evaluate(`import('/app/activity.js').then(async ({measurementData}) => {
    const set = await measurementData('${path}');
    return set.observed_on === '2025-11-03' && !set.observed_at && !set.time_zone && set.readings.length === 2 &&
      set.readings.every(r => r.unit === '32nds' && r.point === 'Center') &&
      set.readings.some(r => r.position === 'left_rear_inner' && r.value === '5.50') &&
      set.readings.some(r => r.position === 'right_front' && r.value === '7.00');
  })`)) throw new Error('Lost the corrected date or dually readings on retry');
}

async function shopChecks() {
  // Use an existing workshop definition and a lab report filed via the API.
  await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle_id = location.pathname.split('/').pop();
    const {data: {work_records}} = await read('vehicles/' + vehicle_id + '/work-records');
    const metric = creator('metrics');
    window.padID = await metric({name: 'Brake Pad Thickness', result_kind: 'numeric'});
    window.pressureID = await metric({name: 'Tire Pressure', result_kind: 'numeric'});
    const oil = await metric({name: 'Engine Oil Copper', result_kind: 'numeric'});
    await creator('measurement-sets')({vehicle_id, work_record_id: work_records[0].id, observed_on: '2025-11-01',
      readings: [{metric_id: oil, value: 7, unit: 'ppm'}]});
  })`);
  await fourWheels('Brake pad thickness');
  if (await evaluate(`/Engine Oil|Brake pad depth/i.test(document.querySelector('#measurement-kind').textContent)`)) {
    throw new Error('Lab panel or duplicate pad choice in measurement form');
  }
  await fill('[data-position=left_front]', '0');
  await fill('[data-position=right_front]', '8.050');
  await fill('[data-position=left_rear]', '7');
  await click('#save-measurement');
  await visible('[data-position=right_rear]:invalid');
  await fill('[data-position=right_rear]', '6');
  await fill('#measurement-point', 'Outer');
  await fill('#measurement-notes', 'All four pads');
  await click('#save-measurement');
  await text('#measurement-saved', 'Brake pad thickness');
  await click('input[name=recent][value=""]');
  await text('#recent-activity', 'All four pads');

  await pressureCheck();
  await treadCheck();

  await open('Tire durometer');
  await visible('[data-position=right_front]');
  if (await evaluate(selector('#pressure-reference') + '.getClientRects().length')) throw new Error('Pressure reference leaked');
  await fill('[data-position=right_front]', '101');
  await click('#save-measurement');
  await text('#measurement-status', 'between 0 and 100');
  await fill('[data-position=right_front]', '61');
  await interruptedSave('/metrics');
  await text('#measurement-saved', 'Tire durometer');
  if (!await evaluate(`import('/app/activity.js').then(async ({measurementData}) => {
    const vehicle = location.pathname.split('/').pop();
    const {measurement_sets: sets} = await measurementData('vehicles/' + vehicle + '/measurement-sets');
    const pads = sets.filter(s => s.readings.some(r => r.metric_id === window.padID));
    const pressures = sets.filter(s => s.readings.some(r => r.metric_id === window.pressureID));
    return pads.length === 1 && !pads[0].work_record_id && pads[0].readings.length === 4 &&
      pads[0].readings.some(r => r.position === 'left_front' && r.point === 'Outer' && r.value === '0') &&
      pads[0].readings.some(r => r.position === 'right_front' && r.unit === 'mm' && r.value === '8.050') &&
      pressures.length === 1 && pressures[0].readings.length === 4 &&
      pressures[0].readings.some(r => r.position === 'left_front' && r.unit === 'bar' && r.value === '2.20') &&
      sets.some(s => s.readings.some(r => r.unit === 'Shore A' && r.value === '61' && r.position === 'right_front'));
  })`)) throw new Error('Vehicle checks lost a position, unit, metric ID or decimal precision');
}

async function brakeFluid() {
  await open('Brake fluid moisture');
  await choose('#measurement-comparison', 'Less than');
  await fill('#measurement-value', '0.5');
  await checkPage('brake fluid tester on phone');
  await click('#save-measurement');
  await text('#measurement-saved', 'Brake fluid moisture');
  await open('Brake fluid copper');
  await fill('#measurement-value', '100');
  await click('#save-measurement');
  await text('#measurement-saved', 'Brake fluid copper');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const path = 'work-records/' + location.pathname.split('/').pop();
    const {data: {metrics}} = await read('metrics');
    const {data: {measurement_sets}} = await read(path + '/measurement-sets');
    const results = measurement_sets.flatMap(set => set.readings);
    const find = name => results.find(r => r.metric_id === metrics.find(m => m.name === name)?.id);
    const moisture = find('Brake fluid moisture');
    const copper = find('Brake fluid copper');
    return moisture?.unit === '%' && moisture.value === 0.5 && moisture.qualifier === '<' &&
      copper?.unit === 'ppm' && copper.value === 100 && !copper.qualifier && find('Engine Oil Copper')?.value === 7;
  })`)) throw new Error('Brake fluid readings mixed units, qualifiers or oil lab results');
}

async function jobReadings() {
  await evaluate(`import('/app/shell.js').then(({creator}) => creator('services')({name: 'Rotor inspection'}))`);
  await click('#primary-lamps [data-key=work]');
  await visible('#primary-lamps [data-key=work][aria-current=page]');
  await click('#subject a.activity-row:last-child');
  await text('#work-state', 'Complete');
  await text('#work-measurements', 'Particles');
  await fill('#update-notes', 'Unsent work update');
  await phone();
  await evaluate(selector('#add-measurement') + '.scrollIntoView({block: "center"})');
  await touch('touchStart', '#add-measurement');
  await touch('touchEnd');
  await visible('#measurement-checkpoint');
  await editTime();
  await dateOnly('2025-12-04');
  await fill('#measurement-meter', '12300');
  await choose('#measurement-origin', 'From another source');
  await checkPage('work checkpoint on phone');
  await interruptedSave('/odometer-readings');
  await text('#odometer-in', '12,300 mi');
  await click('[data-key=job]');
  await visible('#edit-work-services');
  await click('#edit-work-services');
  await visible('#service-search');
  await click('#service-options input:not(:checked)');
  await click('#save-services');
  await text('#work-services', 'Rotor inspection');
  await open('Odometer');
  if (!await evaluate(`document.querySelector('#measurement-checkpoint').value === 'out' &&
    document.querySelector('#measurement-checkpoint option[value=in]').disabled`)) throw new Error('Intake could be overwritten');
  await dateOnly('2025-12-05');
  await fill('#measurement-meter', '12301');
  await click('#save-measurement');
  await text('#odometer-out', '12,301 mi');
  await text('#work-measurements', 'Engine Oil Copper');
  await click('#add-measurement');
  await visible('#measurement-kind');
  await evaluate(interceptOnce('/api/v1/vehicles/'));
  await choose('#measurement-kind', 'Tire pressure');
  await text('#pressure-status', 'Could not check');
  await visible('[data-position=left_rear]');
  await input('[data-position=left_rear]', '35');
  await click('button[aria-label="Retry recommended tire pressures"]');
  await text('#pressure-values', '36 psi');
  await touch('touchStart', '#measurement-pressure [value=kPa]');
  await touch('touchEnd');
  await text('#pressure-values', '≈ 248.2 kPa');
  if (await evaluate(selector('[data-position=left_rear]') + '.value') !== '35') throw new Error('Retry replaced a reading');
  await checkPage('job tire pressure on phone');
  if (!await evaluate(`document.querySelector('#save-measurement').getBoundingClientRect().bottom <=
    document.querySelector('#measurement-editor').getBoundingClientRect().bottom`)) {
    throw new Error('Cold pressures pushed the save button out of the phone dialog');
  }
  await click('#cancel-measurement');
  await fourWheels('Brake pad thickness');
  if (!await evaluate('document.querySelector("#measurement-kind option[value=meter]").disabled')) throw new Error('Both checkpoints already filled');
  await text('#pad-position', 'Left front');
  await checkPage('brake pad gauge on phone');
  for (const [index, position] of [[1, 'Right front'], [4, 'Left rear'], [6, 'Right rear'], [8, 'Right rear']]) {
    const size = '.gauge-sizes button:nth-child(' + index + ')';
    await evaluate(selector(size) + '.scrollIntoView({block: "center"})');
    await touch('touchStart', size);
    await touch('touchEnd');
    await text('#pad-position', position);
  }
  if (!await evaluate(`[...document.querySelectorAll('#wheel-values input')].map(field => field.value).join() === '2,5,8,12'`)) {
    throw new Error('Gauge sizes went to the wrong corners');
  }
  await fill('#measurement-notes', 'Gauge check');
  await interruptedSave('/measurement-sets');
  await text('#work-measurements', 'Gauge check');
  await text('#journal', 'Gauge check');
  await click('[data-key=journal]');
  await click('#journal article:first-child button');
  await text('#journal details', '12 mm');
  await text('#work-services', 'Replaced filter');
  if (await evaluate(selector('#update-notes') + '.value !== "Unsent work update"')) throw new Error('Measurement erased journal draft');

  await open('Crack observed');
  await choose('#measurement-answer', 'No');
  await fill('#measurement-notes', 'Rear rotor');
  await evaluate(selector('#save-measurement') + '.focus()');
  await press('Enter', 13);
  await text('#journal', 'Rear rotor');
  await text('#work-measurements details:first-child', 'No');

  await open('New measurement type…');
  await fill('#metric-name', 'Test count');
  await fill('#measurement-unit', 'particles');
  await fill('#measurement-value', '9007199254740993.00');
  await click('#save-measurement');
  await text('#work-measurements', 'Test count');
  await text('#work-measurements', '9007199254740993.00 particles');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const path = 'work-records/' + location.pathname.split('/').pop();
    const {data: job} = await read(path);
    const intake = (await read('odometer-readings/' + job.odometer_in_id)).data;
    const {data: {metrics}} = await read('metrics');
    const {data: {measurement_sets: sets}} = await read(path + '/measurement-sets');
    return metrics.filter(m => /^brake pad (depth|thickness)$/i.test(m.name)).length === 1 && job.services.length === 2 &&
      intake.origin === 'reported' && intake.reading === 12300 &&
      intake.observed_on === '2025-12-04' && !intake.observed_at && !intake.time_zone &&
      sets.filter(s => s.notes === 'Gauge check').length === 1 && !sets.some(s => s.notes === 'All four pads') &&
      sets.some(s => s.notes === 'Rear rotor' && s.readings[0].boolean_value === false);
  })`)) throw new Error('Mismatched readings, catalog or job links');
  await brakeFluid();
  await checkPage('saved work measurements');
  await correctPadCheck();
}

async function correctPadCheck() {
  const sets = () => evaluate(`import('/app/activity.js').then(async ({measurementData}) => {
    const path = 'work-records/' + location.pathname.split('/').pop() + '/measurement-sets';
    return (await measurementData(path)).measurement_sets;
  })`);
  const before = await sets();
  const pads = before.find(set => set.notes === 'Gauge check');
  const path = 'measurement-sets/' + pads.id;
  await click('[data-key=odometer]');
  await evaluate(`[...document.querySelectorAll('#work-measurements details')]
    .find(row => row.textContent.includes('Gauge check')).open = true`);
  await click('#work-measurements details[open] [data-edit-measurement]');
  await visible('#measurement-notes');
  await input('#measurement-notes', 'Stale edit');
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const {data, version} = await read('${path}');
    await request('${path}', {method: 'PUT', version, value: {...data, notes: 'Gauge check verified'}});
  })`);
  await click('#save-measurement');
  await text('#measurement-status', 'changed');
  await click('#cancel-measurement');

  await click('[data-key=journal]');
  await evaluate(`[...document.querySelectorAll('#journal article')]
    .find(row => row.textContent.includes('Gauge check')).querySelector('button').click()`);
  await click('#journal details [data-edit-measurement]');
  const rear = '#wheel-values [data-position=left_rear]';
  await visible(rear);
  if (await evaluate(selector(rear) + '.value') !== '8' ||
      await evaluate(selector('#measurement-notes') + '.value') !== 'Gauge check verified') {
    throw new Error('Journal correction did not open the latest pad check');
  }
  await input(rear, '8.050');
  await input('#measurement-notes', 'Corrected pad check');
  await checkPage('job pad correction on phone');
  await loseResponse(path, 'PUT');
  await click('#save-measurement');
  await text('#measurement-saved', 'Measurement corrected.');
  await text('#work-measurements', '8.050 mm');
  await text('#journal', 'Corrected pad check');
  const after = await sets();
  pads.readings.find(r => r.position === 'left_rear').value = '8.050';
  pads.notes = 'Corrected pad check';
  if (!await evaluate('window.lostResponse') || before.length !== after.length ||
      JSON.stringify(after.find(set => set.id === pads.id)) !== JSON.stringify(pads)) {
    throw new Error('Correction duplicated the set or changed unrelated readings, IDs or time');
  }
  if (await evaluate(selector('#update-notes') + '.value') !== 'Unsent work update') throw new Error('Correction erased journal draft');
}

async function correctReading() {
  const path = await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const job = (await read('work-records/' + location.pathname.split('/').pop())).data;
    const path = 'odometer-readings/' + job.odometer_in_id;
    const {data, version} = await read(path);
    await request(path, {method: 'PUT', version, value: {...data, reading: 12300.5,
      observed_at: '2025-12-04T14:30:00-06:00', time_zone: '-06:00'}});
    return path;
  })`);
  await click('#odometer-in');
  await visible('#measurement-meter');
  await visible('#measurement-time:enabled');
  if (await timestamp() !== '2025-12-04') throw new Error('Correction replaced the original day');
  await fill('#measurement-meter', '12300.75');
  await click('#save-measurement');
  await text('#measurement-status', 'changed');
  await click('#cancel-measurement');
  await navigate(await evaluate('location.href'));
  await text('#odometer-in', '12,300.5 mi');
  await click('#odometer-in');
  await visible('#measurement-meter');
  if (!await evaluate(`document.querySelector('#measurement-time').disabled &&
      Date.parse(document.querySelector('#measurement-time time').dateTime) === Date.parse('2025-12-04T14:30:00-06:00') &&
      document.querySelector('#measurement-origin').value === 'reported'`)) throw new Error('Lost time or source');
  await fill('#measurement-meter', '12300.75');
  await loseResponse(path, 'PUT', '/odometer-readings/');
  await click('#save-measurement');
  await text('#measurement-status', 'Could not confirm');
  await click('#save-measurement');
  await text('#odometer-in', '12,300.75 mi');
  await click('[data-key=odometer]');
  await text('#measurement-odometers', '12,300.75 mi (reported)');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const {data} = await read('${path}');
    return data.reading === 12300.75 && data.origin === 'reported' && data.time_zone === '-06:00' &&
      Date.parse(data.observed_at) === Date.parse('2025-12-04T14:30:00-06:00');
  })`)) throw new Error('Correction lost the original reading ID, time or source');

  // A date-only reading can gain a time. Saving explicit local midnight
  // must accept the equivalent UTC instant returned by the API.
  await click('#odometer-out');
  await visible('#measurement-time:enabled');
  await click('#measurement-time');
  await input('#edit-time [name=clock]', '00:00');
  await click('#edit-time .primary');
  await click('#save-measurement');
  await text('#measurement-saved', 'Odometer corrected');
  await visible('#odometer-out:enabled');
  await click('#odometer-out');
  await visible('#measurement-time:disabled time');
  if (Date.parse(await timestamp()) !== Date.parse('2025-12-05T06:00:00Z')) throw new Error('Midnight lost on correction');
  await click('#cancel-measurement');
}

async function recordDEF() {
  const before = await evaluate('Date.now()');
  await open('Diesel exhaust fluid (DEF)');
  await visible('#def-odometer');
  const opened = await timestamp();
  if (!(Date.parse(opened) >= before && Date.parse(opened) <= await evaluate('Date.now()'))) {
    throw new Error('DEF did not start at the opening time');
  }
  await input('#def-value', '500');
  await input('#def-odometer', '12500');
  await text('#def-hint', 'Estimated limit · 13,000 mi');
  const kilometers = '[name=def-unit][value=km]';
  await touch('touchStart', kilometers);
  await touch('touchEnd');
  await text('#def-hint', '12,810.6856 mi');
  await visible('[name=def-odometer-unit][value=mi]:checked');
  await click('[name=def-odometer-unit][value=km]');
  await text('#def-hint', '13,000 km');
  await evaluate(selector(kilometers) + '.focus()');
  await press('ArrowLeft', 37);
  await text('#def-hint', '13,304.672 km');
  await click('[name=def-odometer-unit][value=mi]');
  await text('#def-hint', '13,000 mi');
  if (!await evaluate(`document.querySelector('#def-value').value === '500' &&
    document.querySelector('#def-odometer').value === '12500'`)) throw new Error('Changing units converted the reading');
  await evaluate(`(async () => {
    const image = await new Promise(resolve => document.createElement('canvas').toBlob(resolve));
    const transfer = new DataTransfer();
    transfer.items.add(new File([image], 'dashboard.png', {type: image.type}));
    const photo = document.querySelector('#def-photo');
    photo.files = transfer.files;
    photo.dispatchEvent(new Event('change'));
  })()`);
  await text('#measure-def .selected-files', 'dashboard.png');
  await checkPage('DEF with odometer and dashboard photo on phone');
  await interruptedSave('/measurement-sets');
  await text('#meter', '12,500 mi');
  return opened;
}

async function checkDEFHistory(opened) {
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const path = 'vehicles/' + location.pathname.split('/').pop();
    const {data: {measurement_sets}} = await read(path + '/measurement-sets');
    const reports = measurement_sets.filter(s => s.readings.some(r => r.def_report));
    const first = reports.find(s => s.readings.some(r => r.def_report === 'empty' && r.value === 500));
    const zero = reports.find(s => s.readings.some(r => r.def_report === 'empty' && r.value === 0));
    const {data: {readings}} = await read(path + '/odometer-readings');
    const meters = readings.filter(r => r.reading === 12500 && r.unit === 'mi');
    const {data: {attachments}} = await read(path + '/media-attachments');
    const photos = attachments.filter(a => a.original.original_filename === 'dashboard.png');
    return reports.length === 3 && reports.some(s => s.readings.some(r => r.def_report === 'refill')) &&
      zero && !zero.odometer_reading_id && meters.length === 1 && photos.length === 1 &&
      first?.odometer_reading_id === meters[0].id && photos[0].measurement_set_id === first.id &&
      Date.parse(first.observed_at) === ${Date.parse(opened)} && first.observed_at === meters[0].observed_at &&
      first.time_zone === 'America/Chicago' && meters[0].time_zone === first.time_zone &&
      document.querySelector('#subject a[href="/app/media/' + photos[0].media_id + '"]') !== null;
  })`)) throw new Error('DEF history lost or duplicated a report, odometer or photo');
}

async function defWarning() {
  const lamp = 'a.lamp[data-key=def][href="#lamp=def"]';
  const active = lamp + '[data-state=open][aria-current=page]';
  const job = await evaluate('location.href');
  await click('#vehicle-link');
  await visible('#look-ahead');
  if (await evaluate('!!document.querySelector(".lamp[data-key=def]")')) throw new Error('DEF lamp without a report');
  const opened = await recordDEF();
  await click(lamp + '[data-state=open]');
  await text('#subject', '500 mi');
  await text('#subject', '13,000 mi');
  await visible('#subject a[href*="/app/media/"]');

  // With 120 miles already traveled, a 400-mile trip crosses the original
  // limit. Look ahead must not start a new countdown from the latest meter.
  await open('Odometer');
  await fill('#measurement-meter', '12620');
  await click('#save-measurement');
  await text('#meter', '12,620 mi');
  await click('#look-ahead');
  const crossing = 'DEF · Trip reaches the estimated limit';
  await input('#distance', 350);
  await text('#projection-point', '12,970 mi');
  if (await evaluate(`document.querySelector('#outlook').textContent.includes('${crossing}')`)) {
    throw new Error('Short trip reached the DEF limit early');
  }
  await input('#distance', 400);
  await text('#projection-point', '13,020 mi');
  await text('#outlook', crossing);
  await visible(active);
  await text('#subject', '13,000 mi');
  await checkPage('DEF limit during Look ahead on phone');
  await click('#end-projection');
  await text('#projection-point', 'Today · ');
  await text('#meter', '12,620 mi');
  await visible(active);

  await click('#record-def');
  await visible('#def-odometer');
  if (await evaluate(selector('#def-odometer') + '.value')) throw new Error('DEF prefilled an unobserved odometer');
  await choose('#def-report', 'Low level');
  await input('#def-value', '60');
  await text('#def-hint', 'no distance estimate');
  if (await evaluate(selector('[name=def-unit]') + '.getClientRects().length')) throw new Error('Percentage has distance units');
  await choose('#def-report', 'Distance to empty');
  await input('#def-value', '0');
  await click('#save-measurement');
  await text('#subject', 'Distance estimate unavailable');
  await visible(active);
  await click('#record-def');
  await choose('#def-report', 'Refill confirmed');
  await click('#save-measurement');
  await visible(lamp + '[data-state=idle][aria-current=page]');
  await text('#subject', 'Refill confirmed');
  await text('#subject', '500 mi');
  await visible('#subject a[href*="/app/media/"]');
  await checkDEFHistory(opened);
  await navigate(job);
  await open('Diesel exhaust fluid (DEF)');
  await choose('#def-report', 'Distance to restriction');
  await input('#def-value', '100.50');
  await click('[name=def-unit][value=km]');
  await input('#def-odometer', '12625');
  await click('#measurement-time');
  await input('#edit-time [name=day]', '2025-12-06');
  await input('#edit-time [name=clock]', '23:45');
  await click('#edit-time .primary');
  await fill('#measurement-notes', 'Message on display');
  await click('#save-measurement');
  await text('#journal', 'Message on display');
  await text('#odometer-in', '12,300.75 mi');
  await text('#odometer-out', '12,301 mi');
  await click('[data-key=odometer]');
  await evaluate(`[...document.querySelectorAll('#work-measurements details')]
    .find(row => row.textContent.includes('Message on display')).open = true`);
  await click('#work-measurements details[open] [data-edit-measurement]');
  await visible('#def-value');
  await text('#measurement-guidance', 'linked odometer');
  if (!await evaluate(`document.querySelector('#def-value').value === '100.50' &&
    document.querySelector('[name=def-unit]:checked').value === 'km' &&
    !document.querySelector('#def-odometer').getClientRects().length &&
    document.querySelector('#measurement-time time').dateTime === '2025-12-06T23:45:00-06:00'`)) {
    throw new Error('DEF correction lost the original range, time or unit, or offered a second odometer');
  }
  await input('#def-value', '101.25');
  await click('#save-measurement');
  await text('#measurement-saved', 'Measurement corrected.');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const path = 'work-records/' + location.pathname.split('/').pop();
    const {data: {measurement_sets}} = await read(path + '/measurement-sets');
    const report = measurement_sets.find(set => set.readings.some(r => r.def_report === 'restriction'));
    const {data: meter} = await read('odometer-readings/' + report.odometer_reading_id);
    return report.readings[0].value === 101.25 && report.readings[0].unit === 'km' && report.time_zone === 'America/Chicago' &&
      report.observed_on === '2025-12-06' && Date.parse(report.observed_at) === Date.parse('2025-12-07T05:45:00Z') &&
      report.observed_at === meter.observed_at && meter.reading === 12625 && meter.unit === 'mi';
  })`)) throw new Error('Job DEF report lost its unit, time or matching odometer');
}

async function firstDistance() {
  const id = await evaluate(`import('/app/shell.js').then(({creator}) => creator('vehicles')({display_name:'New van'}))`);
  await navigate(origin + '/app/vehicle/' + id);
  await text('#vehicle', 'New van');
  await open('Diesel exhaust fluid (DEF)');
  if (await evaluate(`!!document.querySelector('#measure-def input:checked')`)) throw new Error('Guessed a distance unit');
  await input('#def-value', '500');
  await click('#save-measurement');
  await visible('[name=def-unit]:invalid');
  await click('[name=def-unit][value=km]');
  await click('#save-measurement');
  await visible('a.lamp[data-key=def][data-state=open]');
  await click('a.lamp[data-key=def]');
  await text('#subject', '500 km');
  await text('#subject', 'Distance estimate unavailable');
}

await run(async () => {
  await call('Emulation.setTimezoneOverride', {timezoneId: 'America/Chicago'});
  await coupe();
  await vehicleReadings();
  await shopChecks();
  await jobReadings();
  await correctReading();
  await defWarning();
  await firstDistance();
});
