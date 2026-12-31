import {checkPage, click, coupe, evaluate, fill, interceptOnce, navigate, phone, press, run, selector,
  text, touch, until, visible} from './driver.mjs';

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
  await click('[data-key=work]');
  await text('#open-jobs', 'No open jobs');
  await click('#start-work');
  await text('#new-job-title', 'Test coupe');
  await checkPage('start work');
  await fill('#job-summary', 'Clunk at right rear');
  await fill('#job-notes', 'Only over bumps');
  await evaluate(interceptOnce('/work-records', {method: 'POST'}));
  await click('#create-job');
  await text('#create-job', 'Retry start');
  await click('#cancel-job');
  await click('#start-work');
  await evaluate(selector('#create-job') + '.focus()');
  await press('Enter', 13);
  await text('#work-state', 'In progress');
  await text('#work-notes', 'Only over bumps');
  await text('#journal', 'No updates yet');
  await text('#provider', 'In-house');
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
  if (await evaluate('!!document.querySelector("#post-update fieldset :is(input,button):enabled")')) {
    throw new Error('Unconfirmed post allowed a change of files');
  }
  await click('#refresh-journal');
  await text('#journal', 'Loose bracket');
  await click('#send-update');
  await text('#update-status', 'Update posted');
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
  const camera = '.attachment-picker input[capture=environment]';
  const library = '.attachment-picker input[accept][multiple]';
  await visible(camera);
  // Exercise the touch targets without opening the host's native chooser.
  await evaluate(`{
    window.pickers = [];
    for (const input of document.querySelectorAll('.attachment-picker input')) {
      input.onclick = event => {
        event.preventDefault();
        window.pickers.push(input.closest('label').textContent.trim());
      };
    }
  }`);
  for (const input of [camera, library, '.attachment-picker input:not([accept])']) {
    await evaluate(selector(input) + '.scrollIntoView({block: "center"})');
    await touch('touchStart', input);
    await touch('touchEnd');
  }
  await until('window.pickers.join() === "Camera,Library,Files"', 'three independent touch targets');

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
  await postFiles();
  await phone();
  await navigate(vehicle);
  await click('[data-key=work]');
  await text('#open-jobs', 'Clunk at right rear');
  await checkPage('open jobs on phone');
  await click('#open-jobs a');
  await text('#journal', 'Loose bracket');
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
  await click('#subject a.activity-row:last-child');
  await text('#work-state', 'Complete');
  await click('#journal button');
  await text('#journal details', '9007199254740993');
  await checkPage('measurements in completed work');
  await navigate(vehicle);
  await click('#open-work');
  await text('#work-title', 'Clunk at right rear');
  await navigate(vehicle);
  await click('[data-key=work]');
  await click('#start-work');
  await fill('#job-summary', 'Oil change');
  await click('#create-job');
  await text('#work-title', 'Oil change');
  await navigate(vehicle);
  await click('#open-work');
  await text('#open-jobs', 'Oil change');
  await text('#open-jobs', 'Clunk at right rear');
  if (await evaluate('document.querySelectorAll("#open-jobs a").length !== 2')) {
    throw new Error('Open jobs must omit completed visits');
  }
});
