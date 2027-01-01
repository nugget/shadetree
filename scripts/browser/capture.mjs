import {call, checkPage, click, evaluate, fill, interceptOnce, navigate, origin, phone, press, profile,
  run, selector, text, touch, until, visible, withTab} from './driver.mjs';
import {checkEdge} from './controls.mjs';

async function labels() {
  await visible('#lamp-format[aria-pressed=false]');
  if (await evaluate('document.querySelector("#take-photo .control-label").offsetHeight')) {
    throw new Error('Phone showed labels before a choice');
  }
  await touch('touchStart', '#lamp-format');
  await touch('touchEnd');
  await visible('#take-photo .control-label');
  for (const width of [320, 352, 353, 375, 672, 673, 832, 833, 992, 993, 1280]) {
    // Keep the desktop scrollbar out of the right-edge hit test.
    const mobile = width < 500;
    await call('Emulation.setDeviceMetricsOverride', {width, height: mobile ? 820 : 1080, deviceScaleFactor: 1, mobile});
    await checkEdge();
    if (!await evaluate(`[...document.querySelectorAll('.capture > *, .label-toggle')].every(control => {
      const rect = control.getBoundingClientRect();
      return rect.width >= 44 && rect.height >= 44 &&
        control.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
    })`)) throw new Error('Header actions overlap or are too small at ' + width);
  }
  const {targetId} = await call('Target.createTarget', {url: origin + '/'});
  await withTab(targetId, async () => {
    await visible('#lamp-format[aria-pressed=true]');
    await click('#lamp-format');
  });
  await visible('#lamp-format[aria-pressed=false]');
  await phone();
}

async function choose(id) {
  await visible('#capture-vehicle[open] #capture-target');
  await fill('#capture-target', id);
  await click('#capture-vehicle .primary');
}

async function fleetPhoto(van) {
  // Supply a synthetic photo only when the native camera input is invoked.
  await evaluate(`(async () => {
    const image = await new Promise(resolve => document.createElement('canvas').toBlob(resolve));
    window.shots = 0;
    document.querySelector('#upload input[capture]').onclick = event => {
      event.preventDefault();
      window.shots++;
      const transfer = new DataTransfer();
      transfer.items.add(new File([image], 'inspection.png', {type: image.type}));
      event.target.files = transfer.files;
      event.target.dispatchEvent(new Event('change'));
    };
  })()`);
  await touch('touchStart', '#take-photo');
  await touch('touchEnd');
  await visible('#capture-vehicle[open] #capture-target:invalid');
  await checkPage('choose a vehicle for a photo');
  await choose(van);
  await text('#photo-destination', 'Test van');
  await text('#upload .selected-files', 'inspection.png');
  await fill('#upload [name=caption]', 'Front hub');
  await checkPage('stage a photo from the fleet');
  await press('Escape', 27);
  await click('#take-photo');
  await visible('dialog[open] #upload');
  await evaluate(interceptOnce('/media-attachments', {method: 'POST'}));
  await click('#upload [type=submit]');
  await text('#upload [role=status]', 'attachment is unconfirmed');
  await press('Escape', 27);
  await click('#take-photo');
  await visible('dialog[open] #upload fieldset:disabled .selected-files');
  await text('#photo-destination', 'Test van');
  if (await evaluate('window.shots') !== 1) throw new Error('Resuming a staged photo opened the camera again');
  await click('#upload [type=submit]');
  await text('#upload [role=status]', 'File attached');
  const file = await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const {data: {attachments}} = await read('vehicles/${van}/media-attachments');
    const [item] = attachments;
    return attachments.length === 1 && item.vehicle_id === '${van}' && item.caption === 'Front hub' &&
      item.original.original_filename === 'inspection.png' && item.media_id;
  })`);
  if (!file) throw new Error('Fleet photo lost its destination or caption');
  await press('Escape', 27);
  return file;
}

async function settingsMeasurement(van, coupe) {
  await profile('a[href="/app/preferences"]');
  await visible('.settings');
  await visible('#lamp-format[aria-pressed=false]');
  await text('#context', 'Test van');
  await click('#add-measurement');
  await visible('#capture-vehicle[open] #capture-target');
  if (await evaluate(selector('#capture-target') + '.value') !== van) throw new Error('Missing suggested vehicle');
  await choose(coupe);
  await visible('#measurement-meter');
  await text('#measurement-destination', 'Test coupe');
  await fill('#measurement-meter', '12345');
  await checkPage('measurement from personal settings');
  await click('#save-measurement');
  await text('#measurement-saved', '12,345 mi');
  await text('#context', 'Test van');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) =>
    (await read('vehicles/${coupe}/overview')).data.reading === 12345)`)) throw new Error('Measurement used the suggested vehicle');
}

async function settingsPressures(van, coupe) {
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = 'vehicles/${van}';
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, rear_tire_pressure:39, tire_pressure_unit:'psi'}});
  })`);
  for (const id of [van, coupe]) {
    await click('#add-measurement');
    await choose(id);
    await visible('#measurement-kind');
    await fill('#measurement-kind', 'pressure');
    await evaluate(selector('#measurement-kind') + '.dispatchEvent(new Event("change"))');
    await visible('#edit-pressures[href="/app/vehicle/' + id + '/edit#tire-pressures"]');
    if (id === van) {
      await text('#pressure-values dt', 'Rear');
      await text('#pressure-values dd', '39 psi');
      await fill('#measurement-layout', 'dually');
      await evaluate(selector('#measurement-layout') + '.dispatchEvent(new Event("change"))');
      await visible('[data-position=right_rear_outer]');
      await click('#cancel-measurement');
    }
  }
  await text('#pressure-heading', 'Add recommended cold pressures');
  if (await evaluate(selector('#pressure-values') + '.childElementCount')) throw new Error('Another vehicle’s pressures remained');
  await visible('[data-position=right_rear]');
  for (const position of ['left_front', 'right_front', 'left_rear', 'right_rear']) await fill('[data-position=' + position + ']', '31');
  await click('#save-measurement');
  await text('#measurement-saved', 'Tire pressure');
}

await run(async () => {
  const [van, coupe] = await evaluate(`['Test van', 'Test coupe'].map(name =>
    [...document.querySelectorAll('#vehicles a')].find(a => a.querySelector('strong').textContent === name).pathname.split('/').pop())`);
  await phone();
  await visible('#take-photo');
  await labels();
  const file = await fleetPhoto(van);
  await click('#log-fillup');
  await visible('#capture-vehicle[open] #capture-target:invalid');
  await choose(van);
  await visible('#fillup');
  await until(`location.pathname === '/app/vehicle/${van}/fuel/new'`, 'chosen vehicle fillup');
  await click('#cancel-fillup');
  await visible('#vehicles a');
  await navigate(origin + '/app/vehicle/' + van + '/fuel/new#from=' + encodeURIComponent('//outside.example/'));
  await visible('#fillup');
  if (await evaluate(selector('#cancel-fillup') + '.href') !== origin + '/app/vehicle/' + van) {
    throw new Error('Fillup accepted a return outside the workshop');
  }
  await settingsMeasurement(van, coupe);
  await settingsPressures(van, coupe);
  // A file unique to one vehicle supplies a confirmed target on a direct visit.
  await navigate(origin + '/app/media/' + file);
  await text('#filename', 'inspection.png');
  await click('#add-measurement');
  await visible('#measurement-meter');
  await text('#measurement-destination', 'Test van');
  await visible('[name=measurement-distance][value=km]:checked');
});
