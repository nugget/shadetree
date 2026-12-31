import {checkPage, click, coupe, evaluate, fill, interceptOnce, phone, press, run, selector,
  text, touch, visible} from './driver.mjs';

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

// Commit the request, then lose its response. Close and reopen the dialog
// to make sure a retry continues the original submission.
async function interruptedSave(suffix) {
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (url, options) => {
      const result = await send(url, options);
      if (!url.endsWith(${JSON.stringify(suffix)}) || options.method !== 'POST' || !result.ok) return result;
      window.fetch = send;
      return new Response(null, {status: 503});
    };
  }`);
  await click('#save-measurement');
  await text('#measurement-status', 'Could not confirm');
  await click('#cancel-measurement');
  await click('#add-measurement');
  await text('#save-measurement', 'Retry measurement');
  if (!await evaluate(selector('#measurement-kind') + '.matches(":disabled")')) throw new Error('Retry allowed changing the type');
  await click('#save-measurement');
}

async function vehicleReadings() {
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
  await fill('#measurement-day', '2026-01-02');
  await checkPage('vehicle odometer');
  await interruptedSave('/odometer-readings');
  await text('#meter', '12,345.6 mi');
  if (await evaluate(selector('#note textarea') + '.value !== "Keep this draft"')) throw new Error('Measurement erased a note');
  await click('#write');

  await open('Brake pad depth');
  await visible('#corner-readings');
  await click('#save-measurement');
  await text('#measurement-status', 'at least one');
  await fill('[name=left_front]', '0');
  await fill('[name=right_front]', '8.050');
  await fill('#measurement-point', 'Outer');
  await fill('#measurement-notes', 'Front pair');
  await interruptedSave('/metrics');
  await text('#measurement-saved', 'Brake pad depth');
  await click('input[name=recent][value=""]');
  await text('#recent-activity', 'Front pair');
  if (!await evaluate(`import('/app/activity.js').then(async ({measurementData}) => {
    const vehicle = location.pathname.split('/').pop();
    const {measurement_sets: sets} = await measurementData('vehicles/' + vehicle + '/measurement-sets');
    const set = sets.find(s => s.notes === 'Front pair');
    return set && !set.work_record_id && set.readings.length === 2 &&
      set.readings.some(r => r.position === 'left_front' && r.point === 'Outer' && r.value === '0') &&
      set.readings.some(r => r.position === 'right_front' && r.unit === 'mm' && r.value === '8.050');
  })`)) throw new Error('Standalone spot readings lost their position, zero or precision');
}

async function jobReadings() {
  await evaluate(`import('/app/shell.js').then(({creator}) => creator('services')({name: 'Rotor inspection'}))`);
  await click('[data-key=work]');
  await click('#subject a.activity-row:last-child');
  await text('#work-state', 'Complete');
  await text('#work-measurements', 'Particles');
  await fill('#update-notes', 'Unsent work update');
  await phone();
  await evaluate(selector('#add-measurement') + '.scrollIntoView({block: "center"})');
  await touch('touchStart', '#add-measurement');
  await touch('touchEnd');
  await visible('#measurement-checkpoint');
  await fill('#measurement-day', '2025-12-04');
  await fill('#measurement-meter', '12300');
  await choose('#measurement-origin', 'From another source');
  await checkPage('work checkpoint on phone');
  await interruptedSave('/odometer-readings');
  await text('#work-facts', '12,300 mi');
  await visible('#edit-work-services');
  await click('#edit-work-services');
  await visible('#service-search');
  await click('#service-options input:not(:checked)');
  await click('#save-services');
  await text('#work-services', 'Rotor inspection');
  await open('Odometer');
  if (!await evaluate(`document.querySelector('#measurement-checkpoint').value === 'out' &&
    document.querySelector('#measurement-checkpoint option[value=in]').disabled`)) throw new Error('Intake could be overwritten');
  await fill('#measurement-day', '2025-12-05');
  await fill('#measurement-meter', '12301');
  await click('#save-measurement');
  await text('#work-facts', '12,301 mi');
  await open('Brake pad depth');
  if (!await evaluate('document.querySelector("#measurement-kind option[value=meter]").disabled')) throw new Error('Both checkpoints already filled');
  await fill('[name=left_rear]', '6.00');
  await fill('[name=right_rear]', '5.5');
  await fill('#measurement-notes', 'Rear pads');
  await checkPage('brake pad depths on phone');
  await interruptedSave('/measurement-sets');
  await text('#work-measurements', 'Rear pads');
  await text('#journal', 'Rear pads');
  await click('#journal article:first-child button');
  await text('#journal details', '6.00 mm');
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
    return metrics.filter(m => m.name === 'Brake pad depth').length === 1 && job.services.length === 2 &&
      intake.origin === 'reported' && intake.reading === 12300 &&
      sets.filter(s => s.notes === 'Rear pads').length === 1 && !sets.some(s => s.notes === 'Front pair') &&
      sets.some(s => s.notes === 'Rear rotor' && s.readings[0].boolean_value === false);
  })`)) throw new Error('Mismatched readings, catalog or job links');
  await checkPage('saved work measurements');
}

await run(async () => {
  await coupe();
  await vehicleReadings();
  await jobReadings();
});
