import {call, checkPage, click, coupe, evaluate, interceptOnce, fill, navigate, origin, phone, press,
  run, selector, text, touch, until, visible} from './driver.mjs';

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
  await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const other = (await read('vehicles')).data.vehicles.find(v => v.display_name === 'Truck 1').id;
    const id = await creator('odometer-readings')({vehicle_id: '${vehicle}', observed_on: '2025-01-05',
      reading: 190, unit: 'mi', origin: 'synthetic'});
    await creator('events')({kind: 'track_day', name: 'Shared test day', started_on: '2025-01-05',
      location: 'Example Raceway', notes: 'Open session',
      vehicles: [{vehicle_id: other, notes: 'Other participant'}, {vehicle_id: '${vehicle}', attended: true, notes: 'Test laps',
        odometer_readings: [{odometer_reading_id: id, role: 'start'}]}]});
  })`);
  await navigate(origin + '/app/vehicle/' + vehicle + '/timeline#kind=event');
  await text('#activity summary', '190 mi (synthetic)');
  await click('#activity summary');
  await text('#activity .record-body', 'Open session');
  await text('#activity .record-body', '190 mi (synthetic)');
  const eventText = await evaluate('document.querySelector("#activity").innerText');
  if (/Attended|Example Raceway|Test laps|Other participant/i.test(eventText)) {
    throw new Error('Vehicle timeline exposed participation or venue details');
  }
  await checkPage('shared event reading');
  const job = await evaluate(`import('/app/shell.js').then(async ({creator}) => {
    const shop = await creator('workshops')({name: 'Test Workshop'});
    return creator('work-records')({vehicle_id: '${vehicle}', summary: 'Wheel alignment',
      provider_kind: 'external', workshop_id: shop, odometer_in_id: '${meter.split('/')[1]}'});
  })`);
  const url = origin + '/app/work/' + job;
  await navigate(url);
  await text('#work-state', 'Pending');
  await text('#provider', 'Test Workshop');
  await text('#odometer-in', '130 mi');
  await text('.work-evidence', 'No files attached');
  await checkPage('pending work');
  await correct('work-records/' + job, {started_on: '2025-01-03', cost: 0, currency: 'USD'});
  await navigate(url);
  await text('#work-state', 'In progress');
  await text('#work-facts', 'USD');
  await checkPage('work in progress');
  const service = await evaluate(`import('/app/shell.js').then(({creator}) => creator('services')({name: 'Fit tires'}))`);
  await correct('work-records/' + job, {completed_on: '2025-01-04', odometer_out_id: meter.split('/')[1], services: [{service_id: service}]});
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
  await click('[data-key=job]');
  await click('#work-changes summary');
  await text('#work-changes', 'Front rim');
  await text('#work-mountings', 'Winter tire');
  await click('#work-mountings summary');
  await text('#work-mountings', 'Balanced');
  await checkPage('wheel service');
  await navigate(origin + '/app/vehicle/' + vehicle + '/wheels');
  await text('.fitment', 'Winter tire');
  await text('.fitment', 'Front rim');
  await text('.fitment', 'Mounted Jan 4, 2025');
  await text('.fitment', 'Mileage unknown');
  await checkPage('current tires');
  await click('#subject a[href$="kind=wheels"]');
  await text('#activity .activity-kind', 'Wheels');
  await click('#activity summary');
  await text('#activity .record-body', 'Front rim');
  await text('#activity .record-body', 'Jan 4, 2025');
  await text('#activity .record-body', '11:30:00');
  await text('#activity .record-body', 'UTC-06:00');
  // The shared header checks local drafts for Resume. The fillup editor
  // and fuel history stay off the timeline.
  if (await evaluate(`performance.getEntriesByType('resource').some(entry =>
    ['/app/fuel.css', '/app/fuel.js', '/app/fillup.js', '/app/fill-photos.js', '/app/fill-map.js'].includes(new URL(entry.name).pathname))`)) {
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
  await click('input[name=recent][value=""]');
  await text('#recent-activity', 'Crack observed · No');
  await text('#years a[href$="year=2025"]', '55');
  await click('#squawks summary');
  await text('#squawks .record-body', 'Check inner pad wear');
  await checkPage('active restriction');
  await click('#timeline');
  await text('#activity-range', '1–50 of 57');
  await visible('#timeline[aria-current=page]');
  await text('#context', 'Test coupe');
  if (await evaluate('!!document.querySelector("#vehicle-link")')) throw new Error('Timeline retained the overview breadcrumb');
  await checkPage('activity timeline');
  await click('#next-page');
  await text('#activity-range', '51–57 of 57');
  await text('#activity', '2024');
  await click('#prev-page');
  await text('#activity-range', '1–50 of 57');
  // A slow page failure must not replace a more recent filter selection.
  await evaluate(interceptOnce('/activity?offset=', {hold: true}));
  await click('#next-page');
  await until('window.requestCount === 1', 'pending second page');
  await click('#kind-list a[href*="kind=work"]');
  await text('#activity-range', '1–1 of 1');
  await text('#activity', 'Winter service');
  await evaluate('window.releaseRequest(); new Promise(resolve => requestAnimationFrame(() => resolve(true)))');
  if (await evaluate('!!document.querySelector("#activity-status.error")')) throw new Error('Stale page error');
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
  await click('[data-key=photos]');
  await visible('#work-files .file-link img');
  await checkPage('work record');
  await click('[data-key=squawk]');
  await click('#work-squawks summary');
  await text('#work-squawks .record-body', 'Check inner pad wear');
  await evaluate(`Object.defineProperty(navigator, 'clipboard', {value:{
    writeText: async value => { window.activityReference = value; }
  }}); void 0`);
  await click('[data-key=job]');
  await click('#work-reference button');
  await text('#work-reference [role=status]', 'copied');
  if (!await evaluate(`window.activityReference === 'Shadetree vehicle ID ' + document.querySelector('#vehicle-link').pathname.split('/')[3] +
    '\\nRecord GET ' + location.origin + '/api/v1/work-records/' + location.pathname.split('/')[3]`)) {
    throw new Error('Unexpected record handoff');
  }
  const work = await evaluate('location.href');
  await click('[data-key=photos]');
  await click('#work-files .file-link');
  await visible('#preview img');
  await text('#context', 'Test coupe');
  await navigate(work);
  await text('#work-title', 'Winter service');
  await visible('#lamps [data-key=job][aria-current=page]');
  await click('#work-timeline');
  await text('#activity-range', '1–1 of 1');
  await text('#activity', 'Winter service');
  await visible('#timeline[aria-current=page]');
  if (await evaluate('location.href') !== filtered) throw new Error('Lost timeline filters');
  await chooseFilter('#activity-year', '2024');
  await text('#activity-range', 'No matching records');
  await checkPage('empty timeline');
  await click('#activity a');
  await text('#activity-range', '1–50 of 57');
  await chooseFilter('#activity-sort', 'oldest');
  await text('#activity h2', '2024');
  const vehicle = await evaluate('document.querySelector("h1 #vehicle").href');
  await checkActivityCorrection();
  await navigate(vehicle);
  await text('#vehicle', 'Test coupe');
  await visible('#fuel-history[href]');
}

async function correctFinding(filtered) {
  const finding = () => evaluate(`import('/app/shell.js').then(async ({read}) => {
    const vehicle = location.pathname.split('/')[3];
    const {data} = await read('vehicles/' + vehicle + '/measurement-sets');
    return data.measurement_sets.find(set => set.observed_on === '2025-12-06');
  })`);
  const original = await finding();
  await click('#activity button[data-edit-measurement]');
  await visible('#measurement-answer');
  if (await evaluate(selector('#measurement-answer') + '.value') !== 'no') throw new Error('Lost the negative finding');
  await fill('#measurement-answer', 'yes');
  await fill('#measurement-notes', 'Confirmed on inspection');
  await checkPage('phone measurement correction');
  await click('#save-measurement');
  await text('#activity summary', 'Crack observed · Yes');
  await text('#activity summary', 'Confirmed on inspection');
  if (await evaluate('location.href') !== filtered) throw new Error('Correction lost timeline filters');
  const saved = await finding();
  if (saved.id !== original.id || saved.work_record_id !== original.work_record_id ||
      saved.readings.length !== 1 || saved.readings[0].id !== original.readings[0].id ||
      saved.readings[0].boolean_value !== true || saved.notes !== 'Confirmed on inspection') {
    throw new Error('Timeline correction lost the measurement, reading or job link');
  }
}

async function checkPhoneActivity() {
  await text('#squawks', 'No track use');
  await click('input[name=recent][value=""]');
  await text('#recent-activity', 'Club day');
  await checkPage('phone overview');
  const job = '#recent-activity a.activity-row';
  await evaluate(selector(job) + '.scrollIntoView({block: "center", behavior: "instant"})');
  await touch('touchStart', job);
  await touch('touchEnd');
  await text('#work-title', 'Winter service');
  await text('#work-measurements', 'Particles');
  await checkPage('phone work record');
  await click('[data-key=odometer]');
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
  await visible('#timeline[aria-current=page]');
  await visible('#look-ahead');
  await checkPage('phone timeline');
  await evaluate(selector('#activity summary') + '.scrollIntoView({block: "center", behavior: "instant"})');
  await touch('touchStart', '#activity summary');
  await touch('touchEnd');
  await text('#activity .record-body', 'Crack observed');
  await until(`[...document.querySelectorAll('#activity dd')].some(dd => dd.textContent === 'No')`, 'explicit false result');
  // Keep the timeline heading and controls visible above the readings.
  await evaluate(selector('#section-title') + '.scrollIntoView({block: "start", behavior: "instant"})');
  await checkPage('phone measurement detail');
  await correctFinding(filtered);
  await chooseFilter('#activity-year', '2024');
  await text('#activity', '2 readings');
  await click('#activity summary');
  await text('#activity .record-body', '< 0.0000100 ppm');
  await text('#activity .record-body', '9007199254740993 particles');
  await evaluate(selector('#section-title') + '.scrollIntoView({block: "start", behavior: "instant"})');
  await checkPage('exact measurement values');
  await click('#activity button[data-edit-measurement]');
  await visible('#saved-results input');
  await evaluate(`[...document.querySelectorAll('#saved-results input')]
    .find(input => input.value === '9007199254740993').value = '9007199254740994.00'`);
  await fill('#measurement-notes', 'Corrected count');
  await checkPage('mixed measurement correction');
  await click('#save-measurement');
  await text('#activity summary', 'Corrected count');
  await click('#activity summary');
  await text('#activity .record-body', '9007199254740994.00 particles');
  await text('#activity .record-body', '< 0.0000100 ppm');
  await click('#activity .record-body a[href^="/app/work/"]');
  await text('#work-state', 'Complete');
  await click('#vehicle-link');
  await text('#vehicle', 'Test coupe');
}

async function checkTimelineEntry() {
  await visible('#timeline[href]');
  const filtered = await evaluate(selector('#timeline') + '.href') + '#year=2025&kind=logbook&sort=added';
  await navigate(filtered);
  await text('#activity-range', 'No matching records');
  await click('#write[aria-label="Add logbook entry"]');
  await visible('#note [name=occurred_on]:focus');
  await fill('#note [name=occurred_on]', '2025-12-01');
  await fill('#note [name=title]', 'Cold start');
  await fill('#note textarea', 'Idle settled after a minute.');
  await evaluate('window.scrollTo(0, 0)');
  await touch('touchStart', '#timeline[aria-current=page]');
  await touch('touchEnd');
  await visible('#section-title:focus');
  if (await evaluate('location.href') !== filtered || await evaluate(selector('#note textarea') + '.value') !== 'Idle settled after a minute.') {
    throw new Error('Reselecting Timeline lost filters or a logbook draft');
  }
  await checkPage('phone timeline logbook entry');
  // Lose the receipt after the server has saved the entry.
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (path, options) => {
      const result = await send(path, options);
      if (path !== '/api/v1/logbook-entries' || options.method !== 'POST' || !result.ok) return result;
      window.fetch = send;
      return new Response(null, {status: 503});
    };
  }`);
  await click('#note button');
  await text('#note [role=status]', 'Could not confirm');
  await click('#write[aria-expanded=true]');
  await click('#write[aria-expanded=false]');
  await click('#note button');
  await text('#note [role=status]', 'Logbook entry saved.');
  await text('#activity-range', '1–1 of 1');
  await text('#activity summary', 'Cold start');
  await click('#activity summary');
  await text('#activity .record-body', 'Idle settled after a minute.');
  if (await evaluate('location.href') !== filtered) throw new Error('Logbook entry changed timeline filters');
  await click('#logbook-link');
  await visible('#logbook-link[aria-current=page]');
  await text('#entries', 'Idle settled after a minute.');
}

// Hold the first logbook page across a visit to Files. Splitting a real
// attachment page lets us fail the next page without seeding 50 files.
async function checkVehicleRecovery() {
  const vehicle = await evaluate('location.href');
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: `{
      const send = window.fetch;
      const failed = new Set();
      window.fileRetries = 0;
      window.fetch = async (path, options) => {
        if (path.endsWith('/logbook-entries?offset=0')) {
          if (!window.releaseLogbook) {
            await new Promise(resolve => { window.releaseLogbook = resolve; });
            return new Response(null, {status: 503});
          }
          if (!failed.has(path)) {
            failed.add(path);
            return new Response(null, {status: 503});
          }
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
  await text('#overview-status.error', 'vehicle status');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await visible('#log-fillup[href]');
  await text('#recent-activity', 'Winter service');
  await checkPage('vehicle with interrupted sections');
  await evaluate('document.querySelector("#overview-status + button").focus()');
  await press('Enter', 13);
  await until('!!window.releaseOverview', 'pending overview retry');
  await evaluate('document.querySelector("#log-fillup").focus(); window.releaseOverview()');
  await text('#meter', '12,000 mi');
  await text('#squawks', 'No track use');
  await visible('#log-fillup:focus');
  if (await evaluate('!!window.releaseLogbook')) throw new Error('Vehicle loaded the logbook before selection');
  await click('#logbook-link');
  await until('!!window.releaseLogbook', 'pending logbook');
  await text('#entries-status', 'Checking');
  await click('#files-link');
  await text('#files-status.error', 'original files');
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
  await click('#logbook-link');
  await text('#entries-status.error', 'logbook entries');
  await evaluate('document.querySelector("#entries-status + button").focus()');
  await press('Enter', 13);
  await text('#entries', 'Nothing recorded');
  await visible('#entries:focus');
  await evaluate('window.releaseLogbook(); new Promise(resolve => requestAnimationFrame(() => resolve(true)))');
  if (await evaluate('document.querySelector(".error[role=status], #status:not(:empty), #older-files:not([hidden])") !== null')) {
    throw new Error('Vehicle retained a failed section after retry');
  }
  await visible('#logbook-link[aria-current=page]');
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

await run(async () => {
  await coupe();
  await checkVehicleRecovery();
  await checkActivity();
  await phone();
  await navigate(await evaluate('location.href'));
  await checkPhoneActivity();
  await checkTimelineEntry();
});
