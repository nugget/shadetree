import {call, checkPage, click, coupe, evaluate, fill, input, interceptOnce, navigate, phone, press, run, selector,
  text, touch, until, visible} from './driver.mjs';
import {checkFillupTarget, checkPanelRows} from './controls.mjs';

async function chooseFiles(...files) {
  await evaluate(`{
    const transfer = new DataTransfer();
    for (const name of ${JSON.stringify(files)}) {
      transfer.items.add(new File(['%PDF-1.4 ' + name], name, {type: 'application/pdf'}));
    }
    const input = document.querySelector('#post-update input[type=file]:not([accept])');
    input.files = transfer.files;
    input.dispatchEvent(new Event('change'));
  }`);
}

async function startJob() {
  await click('[data-key=oil][data-state=due]');
  await click('#start-work');
  await visible('#due-options input:not(:checked)');
  if (await evaluate(selector('#job-summary') + '.value') !== 'Oil and filter') throw new Error('Missing oil suggestion');
  await click('#cancel-job');
  // An unavailable queue must still offer a retry, even with a zero count.
  await evaluate(interceptOnce('/open-work-records?'));
  await click('[data-key=work]');
  await visible('#start-work[title="Add work record"] .control-label');
  await click('#work-queue button[aria-label="Retry open work records"]');
  await until(selector('#work-queue') + '.hidden', 'empty work queue hidden');
  await click('#start-work[aria-label="Add work record"]');
  await text('#new-job-title', 'Test coupe');
  await text('#create-job', 'Create work record');
  if (await evaluate('document.querySelector("#job-summary").value || document.querySelector("#due-options input")')) {
    throw new Error('Work kept suggestions from the previous lamp');
  }
  await checkPage('add work record');
  await fill('#job-summary', 'Clunk at right rear');
  await fill('#job-notes', 'Only over bumps');
  await evaluate(interceptOnce('/work-records', {method: 'POST'}));
  await click('#create-job');
  await text('#create-job', 'Retry save');
  await click('#cancel-job');
  await checkFillupTarget('_blank');
  await click('#start-work');
  await evaluate(selector('#create-job') + '.focus()');
  await press('Enter', 13);
  await text('#work-state', 'In progress');
  await text('.job-vehicle #vehicle-link', 'Test coupe');
  await text('.job-vehicle .model-description', '2020');
  await text('#work-notes', 'Only over bumps');
  await text('#journal', 'No updates yet');
  await text('#provider', 'In-house');
  await visible('#log-fillup');
  if (!await evaluate(`document.querySelector('#log-fillup').pathname ===
      document.querySelector('#vehicle-link').pathname + '/fuel/new'`)) throw new Error('Job fillup targets the wrong vehicle');
  // Resizing or changing label mode would mask a bad initial measurement.
  await visible('#lamps .lamp-name');
  await checkPanelRows([5]);
  await click('#lamp-format');
  await visible('#lamps.compact button[data-key=journal][aria-label="Activity"][aria-current=page][aria-controls=activity]');
  await checkPanelRows([5]);
}

async function returnFromFillup() {
  const job = await evaluate('location.pathname');
  await click('#work-timeline');
  await click('#kind-list a[href*="kind=work"]');
  await click('#activity a[href="' + job + '#kind=work"]');
  for (const [key, section] of [['job', 'record'], ['odometer', 'measurements'], ['squawk', 'squawks'], ['photos', 'photos']]) {
    await click('#lamps [data-key=' + key + ']');
    if (await evaluate('location.pathname + location.hash') !== job + '/' + section + '#kind=work') {
      throw new Error('Incorrect work record path or timeline filters for ' + section);
    }
  }
  await click('#log-fillup');
  await visible('#fillup');
  await click('#cancel-fillup');
  await visible('#lamps button[data-key=photos][aria-current=page][aria-controls=photos]');
  await visible('#photos');
  if (await evaluate('location.pathname + location.hash') !== job + '/photos#kind=work') {
    throw new Error('Closing Fillup lost the selected work section or timeline filters');
  }
  await visible('#work-timeline[href$="#kind=work"]');
  await evaluate(selector('#lamps [data-key=journal]') + '.focus()');
  await press(' ', 32);
  await visible('#lamps [data-key=journal][aria-current=page]:focus');
  await visible('#activity');
  if (await evaluate('location.pathname + location.hash') !== job + '#kind=work') {
    throw new Error('Activity did not restore the work record path and timeline filters');
  }
  if (await evaluate('document.querySelectorAll("#lamps [aria-current]").length !== 1 || !document.querySelector("#photos").hidden')) {
    throw new Error('Switching back to Activity left another job section selected');
  }
}

const match = '#service-options > :not([hidden])';
const checked = match + ' input:checked';

async function findService(name) {
  await visible('#service-search');
  await input('#service-search', name);
  await text(match, name);
}

async function openServices() {
  await fill('#update-notes', 'Unsaved diagnosis');
  await click('[data-key=job][aria-label="Work record"]');
  await text('#job h2', 'Work record');
  await evaluate(`import('/app/shell.js').then(({creator}) => creator('services')({name: 'Bracket repair'}))`);
  await evaluate(interceptOnce('/service-reminders?'));
  await click('#edit-work-services');
  await click('button[aria-label="Retry service choices"]');
  await findService('Brake inspection');
  await click(match + ' input');
  await click('#cancel-services');
  await text('#work-services', 'No services recorded');

  await click('#edit-work-services');
  await findService('Brake inspection');
  await evaluate(selector(match + ' input') + '.focus()');
  await press(' ', 32);
  await visible(checked);
  if (await evaluate('!!document.querySelector("#service-options select")')) throw new Error('Open job offered milestone credit');
  await findService('Battery check');
  await click(match + ' label');
  await findService('Bracket repair');
  await click(match + ' label');
  await input('#service-search', 'missing');
  await text('#service-empty', 'No matching services');
  await input('#service-search', '');
  await checkPage('choose services on open job');
  await evaluate(interceptOnce('/work-records/', {method: 'PUT'}));
  await click('#save-services');
  await text('#service-save-status', 'Try again');
  await click('#save-services');
  await text('#work-services', 'Brake inspection');
  await text('#work-services', 'Battery check');
  await text('#work-services', 'Bracket repair');
  await visible('#service-credit');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const {data} = await read('work-records/' + location.pathname.split('/')[3]);
    const {data: {reminders}} = await read('service-reminders?vehicle_id=' + data.vehicle_id);
    return data.services.length === 3 && !data.completed_on &&
      reminders.some(rule => rule.service_name === 'Battery check' && !rule.work_record_id) &&
      reminders.some(rule => rule.service_name === 'Brake inspection' && rule.occurrence === 1) &&
      document.querySelector('#update-notes').value === 'Unsaved diagnosis';
  })`)) throw new Error('Tagging open work changed credit, completion or journal draft');

  await click('#edit-work-services');
  await click(checked);
  await click(checked);
  await click(checked);
  await click('#save-services');
  await text('#work-services', 'No services recorded');
  await click('[data-key=journal]');
  await fill('#update-notes', '');
}

async function loseVisitResponse() {
  // Lose both the response and the first confirming read.
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (path, options) => {
      const response = await send(path, options);
      if (!path.includes('/work-records/') || options.method !== 'PUT' || !response.ok) return response;
      window.fetch = send;
      ${interceptOnce('/work-records/')}
      return new Response(null, {status: 503});
    };
  }`);
}

async function creditServices() {
  await click('[data-key=job]');
  await text('#work-services', 'Replaced filter');
  await evaluate(`import('/app/shell.js').then(async ({read, creator}) => {
    window.jobPath = 'work-records/' + location.pathname.split('/')[3];
    window.originalJob = (await read(jobPath)).data;
    const service_id = await creator('services')({name: 'Belt inspection'});
    await creator('service-schedules')({vehicle_id: originalJob.vehicle_id, service_id, source: 'owner',
      schedule_kind: 'fixed', interval_distance: 30000, distance_unit: 'mi', enabled: true});
  })`);
  await click('#edit-work-services');
  await findService('Oil and filter');
  await click(checked);
  await visible('#remove-service-notes');
  await click(match + ' input');
  await findService('Battery check');
  await evaluate(selector(match + ' label') + '.scrollIntoView({block: "center"})');
  await touch('touchStart', match + ' label');
  await touch('touchEnd');
  await visible(checked);
  for (const name of ['Brake inspection', 'Belt inspection']) {
    await findService(name);
    await click(match + ' input');
    await visible(match + ' select');
    if (await evaluate(selector(match + ' select') + '.value')) throw new Error('Implicit milestone credit');
    await evaluate(`{
      const select = ${selector(match + ' select')};
      select.selectedIndex = 1;
      select.dispatchEvent(new Event('change', {bubbles:true}));
    }`);
  }
  await input('#service-search', '');
  await checkPage('milestone choices on phone');
  await loseVisitResponse();
  await click('#save-services');
  await text('#service-save-status', 'Could not confirm');
  await click('#cancel-services');
  await checkFillupTarget('_blank');
  await click('#edit-work-services');
  await text('#save-services', 'Check save');
  await click('#save-services');
  await text('#work-services', 'Milestone 1');
  await checkFillupTarget('_self');
  await text('#work-services', 'Replaced filter');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const {data} = await read(jobPath);
    const {data: {reminders}} = await read('service-reminders?vehicle_id=' + data.vehicle_id);
    const oil = data.services.filter(item => item.service_id === originalJob.services[0].service_id);
    return data.services.length === 4 && JSON.stringify({...data, services: oil}) === JSON.stringify(originalJob) &&
      reminders.some(rule => rule.service_name === 'Battery check' && jobPath.endsWith(rule.work_record_id)) &&
      reminders.some(rule => rule.service_name === 'Belt inspection' && rule.occurrence === 2) &&
      !reminders.some(rule => rule.service_name === 'Brake inspection');
  })`)) throw new Error('Service credits or other work details changed unexpectedly');

  await click('#edit-work-services');
  await findService('Brake inspection');
  await text(match + ' select', 'Recorded milestone 1');
  await findService('Battery check');
  await click(checked);
  await click('#save-services');
  await until('!document.querySelector(".work-service-editor").open', 'save after milestone credit');
  if (!await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const {data, version} = await read(jobPath);
    if (data.services.filter(item => item.occurrence === 1).length !== 2) return false;
    await request(jobPath, {method: 'PUT', version, value: {...data, notes: 'Changed elsewhere'}});
    return true;
  })`)) throw new Error('A second edit lost a recorded milestone');
  await click('#edit-work-services');
  await findService('Battery check');
  await click(match + ' input');
  await click('#save-services');
  await text('#service-save-status', 'changed');
  await click('#cancel-services');
}

async function postFiles() {
  await click('#send-update');
  await text('#update-status', 'Write an update');
  await fill('#update-notes', 'Loose bracket');
  await chooseFiles('wrong.pdf', 'before.pdf');
  await evaluate(selector('.selected-files button') + '.focus()');
  await press('Enter', 13);
  await visible('.selected-files button:focus');
  await chooseFiles('after.pdf');
  await text('.selected-files', 'after.pdf');
  // Drop the response after commit. Retrying should reuse both uploads
  // and the post receipt even if another contributor refreshes the page.
  await evaluate(`{
    const send = window.fetch;
    window.uploads = 0;
    let dropped = false;
    window.fetch = async (path, options) => {
      if (path === '/api/v1/media' && options.method === 'POST') window.uploads++;
      const response = await send(path, options);
      if (path === '/api/v1/work-updates' && !dropped && response.ok) {
        dropped = true;
        return new Response(null, {status: 503});
      }
      return response;
    };
  }`);
  await click('#send-update');
  await text('#send-update', 'Retry update');
  if (await evaluate('!!document.querySelector("#post-update fieldset :is(input,button):enabled, #take-photo:enabled")')) {
    throw new Error('Unconfirmed post allowed a change of files');
  }
  await click('#refresh-journal');
  await text('#journal', 'Loose bracket');
  await click('#send-update');
  await text('#update-status', 'Update posted');
  await visible('#take-photo');
  await text('#work-files', 'before.pdf');
  await text('#work-files', 'after.pdf');
  await visible('#journal .avatar img');
  await visible('#journal .thumb img');
  if (!await evaluate(`window.uploads === 2 && document.querySelectorAll('#journal article').length === 1 &&
      document.querySelectorAll('#journal a').length === 2 && document.querySelectorAll('#work-files a').length === 2`)) {
    throw new Error('A journal retry lost or duplicated a post or original');
  }
  await checkPage('work journal with files');
}

async function mixedAttachments() {
  const camera = '#post-update input[capture=environment]';
  const library = '#post-update input[accept][multiple]';
  await visible(camera);
  // Exercise the touch targets without opening the host's native chooser.
  await evaluate(`{
    window.pickers = [];
    for (const input of document.querySelectorAll('#post-update input[type=file]')) {
      input.onclick = event => {
        event.preventDefault();
        window.pickers.push(input.closest('label').textContent.trim());
      };
    }
  }`);
  for (const input of [camera, library, '#post-update input[type=file]:not([accept])']) {
    await evaluate(selector(input) + '.scrollIntoView({block: "center"})');
    await touch('touchStart', input);
    await touch('touchEnd');
  }
  await until('window.pickers.join() === "Camera,Library,Files"', 'three independent touch targets');
  await click('[data-key=photos]');
  await visible('#photos');
  await touch('touchStart', '#take-photo');
  await touch('touchEnd');
  await visible('#lamps [data-key=journal][aria-current]');
  await visible(camera);
  await until('window.pickers.join() === "Camera,Library,Files,Camera"', 'header camera opens the job composer');

  // Simulate two separate camera shots with the same name, cancelling the
  // next capture, a failed pick and a library selection in a single draft.
  if (!await evaluate(`(async () => {
    const camera = ${selector(camera)};
    const library = ${selector(library)};
    if (camera.multiple || library.hasAttribute('capture') ||
        [camera, library].some(node => node.accept !== 'image/*,video/*')) return false;
    function pick(input, files) {
      const transfer = new DataTransfer();
      for (const file of files) transfer.items.add(file);
      input.files = transfer.files;
      input.dispatchEvent(new Event('change'));
      if (input.files.length) throw new Error('Picker retained selection');
    }
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d');
    window.shots = [];
    for (const color of ['blue', 'orange']) {
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 300, 150);
      const blob = await new Promise(resolve => canvas.toBlob(resolve));
      window.shots.push(blob);
      pick(camera, [new File([blob], 'image.png', {type:'image/png'})]);
    }
    pick(camera, []);
    pick(library, [new File([], 'empty.jpg')]);
    return true;
  })()`)) throw new Error('Unexpected camera or library configuration');
  await text('#update-status', 'nonempty files');
  await evaluate(`{
    const transfer = new DataTransfer();
    transfer.items.add(new File(['clunk'], 'clunk.mov', {type:'video/quicktime'}));
    transfer.items.add(new File(['unused'], 'extra.heic', {type:'image/heic'}));
    const input = ${selector(library)};
    input.files = transfer.files;
    input.dispatchEvent(new Event('change'));
  }`);
  await chooseFiles('receipt.pdf');
  const remove = '.selected-files button[aria-label="Remove extra.heic"]';
  await evaluate(selector(remove) + '.scrollIntoView({block: "center"})');
  await touch('touchStart', remove);
  await touch('touchEnd');
  await until('document.querySelectorAll(".selected-files > div").length === 4', 'removal from draft');
  await until('[...document.querySelectorAll(".selected-files img")].filter(img => img.naturalWidth).length === 2', 'local photo previews');
  await checkPage('mixed attachments on phone');
  await click('#send-update');
  await text('#work-files', 'receipt.pdf');
  await text('#work-files', 'clunk.mov');
  await until('document.querySelectorAll("#journal article:first-child a").length === 4', 'four files in one post');
  if (!await evaluate(`import('/app/shell.js').then(async ({request}) => {
    const links = document.querySelectorAll('#journal article:first-child a');
    const originals = [...window.shots, new Blob(['clunk']), new Blob(['%PDF-1.4 receipt.pdf'])];
    for (const [i, link] of links.entries()) {
      const response = await request('media/' + link.pathname.split('/').pop() + '/content');
      const bytes = new Uint8Array(await response.arrayBuffer());
      const expected = new Uint8Array(await originals[i].arrayBuffer());
      if (bytes.length !== expected.length || !bytes.every((byte, n) => byte === expected[n])) return false;
    }
    return !document.querySelector('.selected-files > *');
  })`)) throw new Error('Files changed order or content, or the saved draft retained files');
}

async function startOilService(vehicle) {
  // Two services share the symbol. Only the oil change has been performed.
  await evaluate(`import('/app/shell.js').then(async ({creator}) => {
    const service_id = await creator('services')({name: 'Oil screen inspection', indicator: 'oil'});
    await creator('service-schedules')({vehicle_id: location.pathname.split('/')[3], service_id, source: 'owner',
      schedule_kind: 'one_time', first_distance: 5000, distance_unit: 'mi', enabled: true});
  })`);
  await navigate(vehicle + '/oil');
  await visible('[data-key=oil][aria-current=page][data-state=due]');
  await click('#start-work');
  await visible('#milestone-hint');
  await text('#due-options', 'Oil screen inspection');
  if (!await evaluate(`document.querySelector('#job-summary').value === 'Oil and filter, Oil screen inspection' &&
    document.querySelectorAll('#due-options input').length === 2 && !document.querySelector('#due-options input:checked')`)) {
    throw new Error('Incorrect services suggested or work assumed performed');
  }
  await checkPage('add work from an oil reminder');
  await fill('#job-summary', 'Oil change');
  await click('#due-options label');
  const service = await evaluate(selector('#due-options input:checked') + '.value');
  // Lose the receipt after the create, then reopen from a different lamp.
  await evaluate(`{
    const send = window.fetch;
    window.fetch = async (path, options) => {
      const response = await send(path, options);
      if (path !== '/api/v1/work-records' || options.method !== 'POST' || !response.ok) return response;
      window.fetch = send;
      return new Response(null, {status: 503});
    };
  }`);
  await click('#create-job');
  await text('#create-job', 'Retry save');
  await click('#cancel-job');
  await click('[data-key=work]');
  await click('#start-work');
  await visible('#due-options input:checked:disabled');
  if (await evaluate(selector('#job-summary') + '.value') !== 'Oil change') throw new Error('Retry replaced the work summary');
  await click('#create-job');
  await text('#work-title', 'Oil change');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const id = location.pathname.split('/')[3];
    const {data} = await read('work-records/' + id);
    return !data.completed_on && data.services.length === 1 && data.services[0].service_id === '${service}' &&
      !data.services[0].service_schedule_id && !data.services[0].occurrence;
  })`)) throw new Error('Work saved unconfirmed services or a milestone');
  await navigate(vehicle);
  await visible('[data-key=oil][data-state=due]');
  return service;
}

async function completeJob(oil) {
  await click('#open-jobs a');
  await text('#odometer-out', 'Required to complete');
  await text('#odometer-in', 'Optional');
  await fill('#update-notes', 'Draft diagnosis');
  await checkPage('work header on phone');
  await click('#complete-work');
  await visible('#measurement-meter');
  await text('#measurement-distance-label', 'Odometer out');
  if (await evaluate(`document.querySelector('#measurement-meter').value ||
      !document.querySelector('#same-as-in').hidden`)) throw new Error('Invented outgoing mileage');
  await click('#cancel-measurement');
  await evaluate(selector('#odometer-in') + '.focus()');
  await press('Enter', 13);
  await visible('#measurement-meter');
  await text('#measurement-distance-label', 'Odometer in');
  await fill('#measurement-meter', '12210.125');
  await click('[name=measurement-distance][value=km]');
  await click('#save-measurement');
  await text('#odometer-in', '12,210.125 km');
  await click('#odometer-in');
  await visible('#measurement-meter');
  await text('#save-measurement', 'Save correction');
  if (!await evaluate(`document.querySelector('#measurement-meter').value === '12210.125' &&
      document.querySelector('[name=measurement-distance]:checked').value === 'km'`)) throw new Error('Missing linked reading');
  await fill('#measurement-meter', '12211');
  await click('#save-measurement');
  await text('#odometer-in', '12,211 km');
  await evaluate(selector('#complete-work') + '.scrollIntoView({block: "center"})');
  await touch('touchStart', '#complete-work');
  await touch('touchEnd');
  await visible('#same-as-in');
  await checkPage('record outgoing reading');
  await click('#same-as-in');
  await click('#save-measurement');
  await visible('#completed-on');
  await text('#completion-facts', '12,211 km');
  await checkPage('confirm completion');
  await click('#cancel-completion');
  await text('#work-state', 'In progress');
  await text('#odometer-out', '12,211 km');
  await click('[data-key=job]');
  await click('#edit-work-services');
  await findService('Bracket repair');
  await click(match + ' input');
  await click('#save-services');
  await text('#work-services', 'Bracket repair');
  await click('#complete-work');
  await visible('#completed-on');
  await loseVisitResponse();
  await click('#confirm-completion');
  await text('#completion-error', 'Could not confirm');
  await click('#cancel-completion');
  // The completion retry must protect the tab even without the journal draft.
  const draft = await evaluate(selector('#update-notes') + '.value');
  await fill('#update-notes', '');
  await checkFillupTarget('_blank');
  await fill('#update-notes', draft);
  if (!await evaluate(`['#add-measurement','#odometer-in','#edit-work-services'].every(css =>
      document.querySelector(css).disabled)`)) throw new Error('Unconfirmed completion allowed competing edits');
  await click('#complete-work');
  await text('#confirm-completion', 'Check save');
  await click('#confirm-completion');
  await text('#work-state', 'Complete');
  await text('#work-facts', 'Completed');
  await until(selector('#service-credit') + '.hidden', 'completion updates service credit');
  await click('[data-key=journal]');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const id = location.pathname.split('/')[3];
    const {data: job} = await read('work-records/' + id);
    const {data: {credits}} = await read('vehicles/' + job.vehicle_id + '/service-credits');
    return job.completed_on && job.odometer_in_id !== job.odometer_out_id &&
      credits.some(r => r.work_record_id === id && r.service_id === '${oil}' && r.reading === 12211 && r.unit === 'km') &&
      document.querySelector('#update-notes').value === 'Draft diagnosis' && document.querySelector('#complete-work').hidden;
  })`)) throw new Error('Completion lost the draft, linked mileage or service credit');
  await checkPage('completed job on phone');
}

await run(async () => {
  await coupe();
  const vehicle = await evaluate('location.href');
  await evaluate(`import('/app/shell.js').then(async ({request, read, picturePath}) => {
    const path = picturePath((await read('me')).data.id);
    const version = (await request(path)).headers.get('ETag');
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 256;
    const body = await new Promise(resolve => canvas.toBlob(resolve));
    await request(path, {method: 'PUT', version, body});
  })`);
  await startJob();
  await returnFromFillup();
  await openServices();
  await postFiles();
  await phone();
  await navigate(vehicle);
  await click('#primary-lamps.compact [data-key=work]');
  await visible('#work-queue');
  await text('#open-jobs', 'Clunk at right rear');
  await visible('#start-work[aria-label="Add work record"] .icon');
  if (await evaluate(selector('#start-work .control-label') + '.offsetWidth')) throw new Error('Compact Work kept its action label');
  await checkPage('open work records on phone');
  await click('#open-jobs a');
  await text('#journal', 'Loose bracket');
  await checkPanelRows([5]);
  await fill('#update-notes', 'Bracket replaced');
  await evaluate(selector('#send-update') + '.scrollIntoView({block: "center"})');
  await touch('touchStart', '#send-update');
  await touch('touchEnd');
  await text('#journal article', 'Bracket replaced');
  await mixedAttachments();
  await until('document.querySelectorAll("#journal article").length === 3', 'file-only update');
  await checkPage('journal on phone');
  await click('#journal a');
  await until('location.pathname.startsWith("/app/media/")', 'journal file');
  await navigate(vehicle);
  await click('[data-key=work]');
  const held = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: interceptOnce('/squawks?offset=', {hold: true, fail: false})
  });
  await click('#subject a.activity-row:last-child');
  await text('#work-state', 'Complete');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier: held.identifier});
  await until('window.requestCount === 1', 'pending job squawks');
  const reports = '#lamps button[data-key=squawk][aria-controls=squawk]';
  await evaluate(selector(reports) + '.focus()');
  await press('Enter', 13);
  await visible('#squawk');
  await evaluate('window.releaseRequest()');
  await visible(reports + '[data-state=hold][aria-label*="Driving restriction"][aria-current=page]:focus');
  await click('[data-key=journal]');
  await click('#journal button');
  await text('#journal details', '9007199254740993');
  await checkPage('measurements in completed work');
  await creditServices();
  await navigate(vehicle);
  await click('#open-work');
  await text('#work-title', 'Clunk at right rear');
  await navigate(vehicle);
  await visible('#vehicle[href]');
  const oil = await startOilService(vehicle);
  await click('#open-work');
  await text('#open-jobs', 'Oil change');
  await text('#open-jobs', 'Clunk at right rear');
  if (await evaluate('document.querySelectorAll("#open-jobs a").length !== 2')) {
    throw new Error('Open jobs must omit completed visits');
  }
  await completeJob(oil);
});
