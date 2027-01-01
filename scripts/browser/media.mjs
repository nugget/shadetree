import {atHome, call, checkPage, click, coupe, desktop, evaluate, interceptOnce, fill,
  navigate, origin, phone, press, profile, run, selector, text, touch, until,
  visible, waitForTab, withTab} from './driver.mjs';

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
  await visible('#switcher .thumb img');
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
  const tab = await waitForTab(url => url.startsWith('blob:' + origin + '/'), 'original PDF in a private tab');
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

async function checkLogbookDraft() {
  await click('#logbook-link');
  await visible('#logbook-link[aria-current=page]');
  await text('#entries', 'Nothing recorded');
  if (await evaluate(selector('#attach') + '.offsetWidth')) throw new Error('Logbook offered a document upload');
  await click('#write[aria-label="Add logbook entry"]');
  await text('#note h2', 'New logbook entry');
  await fill('#note [name=occurred_on]', '2026-01-05');
  await fill('#note [name=body]', 'A note from the workshop');
  await click('#details-link');
  if (await evaluate('document.querySelector("#note").offsetWidth || document.querySelector("#write").offsetWidth')) {
    throw new Error('Vehicle details retained logbook controls');
  }
  const editor = await evaluate(selector('#edit-vehicle') + '.href');
  await click('#edit-vehicle');
  const tab = await waitForTab(url => url === editor, 'vehicle editor in a separate tab');
  await withTab(tab.targetId, () => visible('[name=display_name]'));
  await click('#logbook-link');
  await visible('#write[aria-expanded=true]');
  await visible('#note textarea');
  if (await evaluate(selector('#note textarea') + '.value') !== 'A note from the workshop') {
    throw new Error('Opening the editor discarded the note draft');
  }
  await click('#note button');
  await text('#note [role=status]', 'Logbook entry saved.');
  await text('#entries', 'A note from the workshop');
  await click('#back-to-overview');
  await visible('#logbook-link:focus');
}

async function checkOverview() {
  await visible('#primary-lamps');
  if (await evaluate(`['#file-history', '#logbook-history', '#attach', '#write'].some(css => document.querySelector(css).offsetWidth) ||
    performance.getEntriesByType('resource').some(entry =>
      entry.name.includes('/media-attachments?') || entry.name.includes('/logbook-entries?'))`)) {
    throw new Error('Overview loaded or displayed Files or Logbook');
  }
}

await run(async () => {
  await coupe();
  await checkOverview();
  await click('#files-link');
  await visible('#files-link[aria-current=page]');
  await visible('#attach[aria-label="Add document"]');
  if (await evaluate(selector('#write') + '.offsetWidth')) throw new Error('Files offered a logbook entry');
  await text('#service-title', 'Original files');
  await checkFilePage();
  await phone();
  await text('#files', 'Lab report');
  await click('#back-to-overview');
  await visible('#files-link:focus');
  if (!await evaluate(`(() => {
    const heading = document.querySelector('.recent h2').getBoundingClientRect();
    const link = document.querySelector('#recent-timeline');
    const bounds = link.getBoundingClientRect();
    return bounds.top < heading.bottom && bounds.bottom > heading.top && link.href === document.querySelector('#timeline').href;
  })()`)) throw new Error('Recent history lost its inline timeline link on the phone');
  await checkLogbookDraft();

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
  await click('#logbook-link');
  await visible('#write[aria-expanded=false]');
  await text('#entries', 'A note from the workshop');
  await click('#files-link');
  await until('!!window.releaseFiles', 'pending file page');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await click('#attach');
  await visible('#attach[aria-expanded=true]');
  await click('#upload [type=submit]');
  await text('#upload [role=status]', 'Choose at least one file');
  if (!await evaluate(`(() => {
    const edge = document.querySelector('.masthead').getBoundingClientRect().bottom;
    const hold = document.querySelector('#hold').getBoundingClientRect();
    const upload = document.querySelector('#upload').getBoundingClientRect();
    return (hold.bottom <= edge || hold.top >= edge) && upload.top >= edge && upload.bottom <= innerHeight;
  })()`)) throw new Error('Upload validation clipped the driving restriction or file form');
  await checkPage('vehicle');
  await evaluate(`{
    const transfer = new DataTransfer();
    for (const n of ['a', 'b']) transfer.items.add(new File([n], n + '.txt', {type: 'text/plain'}));
    // The test renderer accepts the PDF signature even with generic upload metadata.
    transfer.items.add(new File([${JSON.stringify(samplePDF())}], 'receipt.bin', {type: 'application/octet-stream'}));
    const picker = document.querySelector('#upload input[type=file]:not([accept])');
    picker.files = transfer.files;
    picker.dispatchEvent(new Event('change'));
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
  await click('#upload [type=submit]');
  await text('#upload [role=status]', 'Retry');
  if (await evaluate('!!document.querySelector("#upload fieldset :is(input,button):enabled, #take-photo:enabled")')) {
    throw new Error('Attachment batch can change during a retry');
  }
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
  await click('#upload [type=submit]');
  await text('#files', 'receipt.bin');
  await text('#files', 'b.txt');
  await text('#files', 'a.txt');
  if (await evaluate("document.querySelectorAll('#files button').length") !== 6) throw new Error('Duplicate attachment');
  await checkDownloadRetry(failedDownload);
  await tapAttachment('b.txt');
  await text('#preview-status', 'No preview');
  await visible('#download');
  await checkPage('phone file without preview');
  await navigate(car + '#originals');
  await visible('#files .file-link');
  await tapAttachment('receipt.bin');
  await checkPDF();
  await navigate(car);
  await visible('#primary-lamps');
  await evaluate(`document.querySelector('#upload input[capture]').onclick = event => {
    event.preventDefault();
    window.cameraOpened = true;
  }`);
  await click('#take-photo');
  await visible('#close-upload');
  await until('window.cameraOpened', 'header camera opens vehicle upload');
  await click('#close-upload');
  await visible('#take-photo:focus');
  if (await evaluate(selector('#upload') + '.offsetWidth')) throw new Error('Photo form remained open');
  await click('#take-photo');
  await visible('#upload');
  await evaluate(`{
    const transfer = new DataTransfer();
    transfer.items.add(new File(['synthetic'], 'overview.heic', {type: 'image/heic'}));
    const picker = document.querySelector('#upload input[accept][multiple]');
    picker.files = transfer.files;
    picker.dispatchEvent(new Event('change'));
  }`);
  await text('#upload .selected-files', 'overview.heic');
  await click('#details-link');
  await visible('#edit-vehicle');
  // Cleared native inputs must still leave the staged upload in this tab.
  if (!await evaluate(`['#edit-vehicle', '#log-fillup', '#timeline', '#fuel-link'].every(css => {
    const link = document.querySelector(css);
    link.addEventListener('click', event => event.preventDefault(), {once: true});
    link.click();
    return link.target === '_blank';
  })`)) throw new Error('Opening another vehicle page would discard the selected file');
  await click('#back-to-overview');
  await click('#upload [type=submit]');
  await text('#upload [role=status]', 'File attached.');
  if (await evaluate('!!document.querySelector("#upload .selected-files > *")')) throw new Error('Saved draft kept files');
  await checkOverview();
  await click('#files-link');
  await text('#files', 'overview.heic');
});
