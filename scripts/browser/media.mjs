import {setTimeout as delay} from 'node:timers/promises';
import {atHome, call, checkPage, click, coupe, desktop, evaluate, interceptOnce, fill, input,
  navigate, origin, phone, press, profile, run, selector, text, touch, until,
  visible, withTab} from './driver.mjs';
import {closeCrop, crop, saveCrop, selectImage} from './controls.mjs';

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
  await evaluate(interceptOnce('/preview?page=80&'));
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
  await withTab(tab.targetId, async () => {
    await until('document.contentType === "application/pdf" && !window.opener', 'native PDF tab');
    await evaluate('window.beforeReload = true');
    await call('Page.reload');
    await until('!window.beforeReload && document.contentType === "application/pdf"', 'reloaded PDF');
  });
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
    source: interceptOnce('/preview')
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

async function failDownload() {
  await visible('#files button');
  const href = await evaluate('document.querySelector("#files .file-link").href');
  await evaluate(interceptOnce('/api/v1/media/' + new URL(href).pathname.split('/').pop() + '/content'));
  await click('#files button');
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
  await evaluate(interceptOnce('/api/v1/vehicles/', {method: 'PUT', hold: true}));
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
  if (await evaluate("document.querySelectorAll('#files button').length") !== 4) throw new Error('Duplicate thumbnail');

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

await run(async () => {
  await coupe();
  await checkFilePage();
  await phone();
  await navigate(await evaluate('location.href'));
  await text('#files', 'Lab report');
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
  // Keep the original file list in flight until the upload refresh wins.
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: `{
      const send = window.fetch;
      window.fetch = async (path, options) => {
        if (!path.endsWith('/media-attachments?offset=0')) return send(path, options);
        window.fetch = send;
        const response = await send(path, options);
        const page = await response.json();
        response.json = () => new Promise(resolve => { window.releaseFiles = () => resolve(page); });
        return response;
      };
    }`
  });
  await navigate(car);
  await until('!!window.releaseFiles', 'pending file page');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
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
  if (!await evaluate(`(async () => {
    const prototype = IntersectionObserver.prototype;
    const observe = prototype.observe;
    let registrations = 0;
    prototype.observe = function (target) {
      if (target.hasAttribute('data-original')) registrations++;
      return observe.call(this, target);
    };
    try {
      window.releaseFiles();
      await new Promise(requestAnimationFrame);
      return !registrations && document.querySelector('#files').textContent.includes('a.txt');
    } finally {
      prototype.observe = observe;
    }
  })()`)) throw new Error('Superseded file page registered thumbnails or replaced the current list');
  const failedDownload = await failDownload();
  await click('#upload button');
  await text('#files', 'receipt.bin');
  await text('#files', 'b.txt');
  await text('#files', 'a.txt');
  if (await evaluate("document.querySelectorAll('#files button').length") !== 7) throw new Error('Duplicate attachment');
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
});
