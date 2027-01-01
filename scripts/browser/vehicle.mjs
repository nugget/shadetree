import {call, checkPage, click, coupe, evaluate, fill, input, interceptOnce, phone, press,
  run, selector, text, touch, until, visible} from './driver.mjs';
import {closeCrop, crop, saveCrop, selectImage} from './controls.mjs';

const record = () => evaluate(`import('/app/shell.js').then(async ({read}) =>
  (await read('vehicles/' + location.pathname.split('/')[3])).data)`);
const submit = '#vehicle-editor .primary';
const saved = async () => {
  await click(submit);
  await visible('#meter[href]');
};

async function editVehicle() {
  await visible('#meter[href]');
  await click('#details-link');
  await text('#service-title', 'Vehicle details');
  await click('#edit-vehicle');
}

const description = '2020 Example Sport GT · B2';

async function checkPreview() {
  const model = selector('#preview .model-description');
  await text('#preview .model-description', description);
  // Size only the description, using the browser's own typeface and scale.
  const widths = await evaluate(`(() => {
    const line = ${model};
    const range = new Range();
    return ['2020 Example Sport GT', '2020 Example Sport', 'Example Sport', 'Sport'].map(label => {
      const start = line.textContent.indexOf(label);
      range.setStart(line.firstChild, start);
      range.setEnd(line.firstChild, start + label.length);
      return [label, Math.ceil(range.getBoundingClientRect().width) + 3];
    });
  })()`);
  for (const [label, width] of widths) {
    await evaluate(model + '.style.maxWidth = "' + width + 'px"');
    await until(`${model}.textContent === ${JSON.stringify(label)} &&
      ${model}.title === ${JSON.stringify(description)} && ${model}.scrollWidth <= ${model}.clientWidth`,
      'whole model fields at ' + width);
  }
  // A multiword model that cannot fit must disappear as a unit.
  await input('[name=model]', 'Sport Tourer');
  await until(`${model}.textContent === '' && ${model}.title === '2020 Example Sport Tourer GT · B2' &&
    ${model}.offsetHeight === 0`, 'no incomplete model line');
  await text('#preview strong', 'Blue coupe');
  await input('[name=model]', 'Sport');
  await text('#preview .model-description', 'Sport');
  await evaluate(model + '.style.maxWidth = ""');
  await text('#preview .model-description', description);
}

async function checkPickerDescription() {
  const model = '#choices [aria-current] .model-description';
  await click('#switcher');
  await text(model, description);
  await click('#switcher');
  // A menu can be hidden when the space for a row changes.
  await evaluate(selector(model) + '.style.maxWidth = "1px"');
  await click('#switcher');
  await visible('#picker:popover-open');
  await until(selector(model) + '.textContent === ""', 'refitted picker description');
  await text('#choices [aria-current] strong', 'Blue coupe');
  await text('#model.model-description', description);
  await evaluate(selector(model) + '.style.maxWidth = ""');
  await text(model, description);
  await click('#switcher');
}

async function checkIdentifiers() {
  await phone();
  await click('#details-link');
  await visible('.identifier');
  // Exercise clipboard permissions without changing the system clipboard.
  await evaluate(`Object.defineProperty(navigator, 'clipboard', {configurable: true,
    value: {writeText: async text => { window.copied = text; }}}); void 0`);
  await click('button[aria-label="Copy VIN"]');
  await text('.identifier [role=status]', 'VIN copied.');
  if (await evaluate('window.copied') !== 'SYNTHETIC00000001') throw new Error('Copied the wrong identifier');
  await evaluate("Object.defineProperty(navigator, 'clipboard', {value: null}); void 0");
  await click('button[aria-label="Copy Manufacturer serial"]');
  await until('window.getSelection().toString() === "00021"', 'manual serial number copy');
  await checkPage('vehicle identifiers');
  await click('#back-to-overview');
  await visible('#details-link:focus');
  await call('Emulation.setDeviceMetricsOverride', {width: 1360, height: 960, deviceScaleFactor: 1, mobile: false});
}

async function checkVehicleDetails() {
  await text('#meter abbr', 'ODO');
  if (await evaluate(selector('#edit-vehicle') + '.getClientRects().length')) throw new Error('Edit visible on overview');
  // The fleet summary and editor controls both omit odometer checkpoint links.
  const checkpoint = await evaluate(`import('/app/shell.js').then(async ({creator, read, request}) => {
    const id = location.pathname.split('/')[3];
    const key = await creator('odometer-readings')({vehicle_id:id, observed_on:'2021-01-01', reading:120, unit:'mi'});
    const path = 'vehicles/' + id;
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, odometer_in_id:key}});
    return key;
  })`);
  await editVehicle();
  await visible('[name=display_name]');
  await checkPage('vehicle identity');
  await input('[name=display_name]', 'Blue coupe');
  await input('[name=make]', 'Example');
  await input('[name=model]', 'Sport');
  await input('[name=trim]', 'GT');
  await input('[name=generation_code]', 'B2');
  await text('#preview strong', 'Blue coupe');
  await checkPreview();
  await visible('#preview img');
  await evaluate(selector('.sections [href="#build"]') + '.focus()');
  await press('Enter', 13);
  await visible('#build h2:focus');
  await input('[name=build_month]', '12');
  await input('[name=option_codes]', '001\n021');
  await click('.sections [href="#paint"]');
  await input('[name=paint_name]', 'Ocean blue');
  await input('[name=paint_code]', '031');
  await checkPage('factory paint');
  if (await evaluate('document.querySelectorAll(".change-marker:not([hidden])").length') !== 3) {
    throw new Error('Wrong vehicle draft markers');
  }
  // A constraint in another section must reveal and focus the bad field.
  await click(submit);
  await visible('[name=build_year]:invalid:focus');
  await input('[name=build_year]', '2019');
  await click('.sections [href="#powertrain"]');
  await input('[name=displacement_cc]', '1998');
  await click('.sections [href="#identifiers"]');
  await input('[name=vin]', 'SYNTHETIC00000001');
  await input('[name=manufacturer_serial]', '00021');
  await saved();
  await text('#vehicle', 'Blue coupe');
  await text('#model', description);
  await checkPickerDescription();
  await checkIdentifiers();
  const car = await record();
  if (car.odometer_in_id !== checkpoint || car.paint_code !== '031' || car.paint_name !== 'Ocean blue' || car.build_year !== 2019 ||
      car.build_month !== 12 || car.option_codes !== '001\n021' || car.displacement_cc !== 1998 ||
      car.notes !== 'Keep this note' || car.display_color !== '#794de1') {
    throw new Error('Edited vehicle details did not round trip');
  }
}

async function openSection(id) {
  await editVehicle();
  await visible('#section');
  await fill('#section', id);
  await evaluate(selector('#section') + '.dispatchEvent(new Event("change"))');
  await visible('#' + id);
}

async function checkTirePressures() {
  const front = '[name=front_tire_pressure]';
  const rear = '[name=rear_tire_pressure]';
  const source = '[name=tire_pressure_source]';
  const bar = '[name=tire_pressure_unit][value=bar]:checked';
  await editVehicle();
  await click('.sections [href="#tire-pressures"]');
  await visible(front);
  await evaluate(selector('[name=tire_pressure_unit]:checked') + '.focus()');
  await press('ArrowRight', 39);
  await visible(bar);
  for (const pressure of ['0', '-1', '2.00001']) {
    await input(front, pressure);
    await click(submit);
    await visible(front + ':invalid:focus');
  }
  await input(front, '2.20');
  await input(rear, '2.500');
  await input(source, 'Door jamb label');
  await saved();
  const profile = await record();
  if (profile.front_tire_pressure !== 2.2 || profile.rear_tire_pressure !== 2.5 ||
      profile.tire_pressure_unit !== 'bar' || profile.tire_pressure_source !== 'Door jamb label') {
    throw new Error('Vehicle tire pressures did not round trip');
  }

  // A full replacement for an unrelated change must preserve both decimal scales.
  await editVehicle();
  await visible('[name=trim]');
  await input('[name=trim]', 'GT Limited');
  await saved();
  await phone();
  await openSection('tire-pressures');
  await visible(bar);
  await checkPage('phone tire pressure recommendations');
  if (await evaluate(selector(front) + '.value') !== '2.20' || await evaluate(selector(rear) + '.value') !== '2.500') {
    throw new Error('Editing the vehicle changed the precision of a tire pressure');
  }
  await input(front, '');
  await saved();
  const partial = await record();
  if ('front_tire_pressure' in partial || partial.rear_tire_pressure !== 2.5 ||
      partial.tire_pressure_unit !== 'bar' || partial.tire_pressure_source !== 'Door jamb label') {
    throw new Error('Clearing the front pressure changed the rear reference');
  }
  await openSection('tire-pressures');
  await input(rear, '');
  await saved();
  if (Object.keys(await record()).some(key => key.includes('tire_pressure'))) {
    throw new Error('Clearing the last pressure left a unit or source');
  }
}

async function openAppearance() {
  await openSection('appearance');
  await visible('#display_color');
}

async function checkVehicleColor() {
  const picker = '#appearance [type=color]';
  const original = await record();
  if (!original.notes || !original.thumbnail_attachment_id) throw new Error('Expected full profile fixture');
  await openAppearance();
  await checkPage('vehicle color editor');
  await input(picker, '#000000');
  await selectImage('#edit-thumbnail input', 32);
  await saveCrop();
  await closeCrop();
  await click('#cancel');
  await visible('#meter[href]');
  if (JSON.stringify(await record()) !== JSON.stringify(original)) throw new Error('Vehicle cancel');
  await click('#files-link');
  await text('#files', 'Lab report');
  if (await evaluate("document.querySelectorAll('#files button').length") !== 3) throw new Error('Uploaded cancelled crop');
  await openAppearance();
  if (await evaluate(selector(picker) + '.value') !== original.display_color) throw new Error('Color cancel');
  await input(picker, '#000000');
  await evaluate(interceptOnce('/api/v1/vehicles/', {method: 'PUT', hold: true}));
  await evaluate(`{
    const submit = document.querySelector('#vehicle-editor .primary');
    submit.focus();
    submit.click();
    submit.form.requestSubmit(submit);
  }`);
  await until('window.requestCount === 1', 'one pending save');
  await press('Escape', 27);
  await visible('#vehicle-editor[inert]');
  if (await evaluate('window.requestCount') !== 1) throw new Error('Duplicate vehicle save');
  await evaluate('window.releaseRequest()');
  await visible('#save-status.error');
  await visible(submit + ':focus');
  await checkPage('vehicle save failed');
  await saved();
  await click('#switcher');
  await visible('#choices .colored[aria-current]');
  if (await evaluate(`document.querySelector('#choices [aria-current]').style.getPropertyValue('--vehicle-color')`)
      !== '#000000') throw new Error('Picker lost black');
  await press('Escape', 27);
  await openAppearance();
  await click('#appearance .color-field button');
  await saved();
  const cleared = await record();
  if ('display_color' in cleared || cleared.paint_code !== '031' || await evaluate('!!document.querySelector("#choices .colored[aria-current]")')) {
    throw new Error('Clearing the display color should preserve the paint code');
  }
  await openAppearance();
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = 'vehicles/' + location.pathname.split('/')[3];
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, notes:'Concurrent edit'}});
  })`);
  await input('#display_color', '#AABBCC');
  await click(submit);
  await text('#save-status', 'changed');
  await click('#cancel');
  await openAppearance();
  await input('#display_color', original.display_color.toUpperCase());
  await saved();
  if (JSON.stringify(await record()) !== JSON.stringify({...original, notes:'Concurrent edit'})) {
    throw new Error('Editing the display color changed another profile field');
  }
}

async function checkThumbnail() {
  const before = await record();
  await openAppearance();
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
  await saveCrop();
  await closeCrop();
  await until(`${selector('#preview img')}?.naturalWidth === 512`, 'staged thumbnail');
  for (const message of ['Could not confirm the request', 'already attached']) {
    await click(submit);
    await text('#save-status', message);
  }
  await saved();
  await until(`['#switcher', '#choices [aria-current]'].every(s =>
    document.querySelector(s + ' .thumb img')?.naturalWidth === 512)`, 'refreshed thumbnail');
  const after = await record();
  if (!after.thumbnail_attachment_id || after.thumbnail_attachment_id === before.thumbnail_attachment_id ||
      JSON.stringify(after) !== JSON.stringify({...before, thumbnail_attachment_id: after.thumbnail_attachment_id})) {
    throw new Error('Unexpected vehicle profile after thumbnail update');
  }
  await click('#files-link');
  await text('#files', 'thumbnail.png');
  if (await evaluate("document.querySelectorAll('#files button').length") !== 4) throw new Error('Duplicate thumbnail');

  // A concurrent removal must not let this page silently install another crop.
  await openAppearance();
  await selectImage('#edit-thumbnail input', 32);
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = 'vehicles/' + location.pathname.split('/')[3];
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, thumbnail_attachment_id:null}});
  })`);
  await saveCrop();
  await closeCrop();
  await click(submit);
  await text('#save-status', 'changed');
  await click('#cancel');
  await click('#files-link');
  await text('#files', 'thumbnail.png');
  if ((await record()).thumbnail_attachment_id || await evaluate("document.querySelectorAll('#files button').length") !== 4) {
    throw new Error('Uploaded a stale crop or replaced concurrent thumbnail selection');
  }
}

await run(async () => {
  await text('#vehicles a:has(img) .model-description', '2020');
  await coupe();
  await call('Emulation.setDeviceMetricsOverride', {width: 1360, height: 960, deviceScaleFactor: 1, mobile: false});
  await checkVehicleDetails();
  await checkTirePressures();
  await checkVehicleColor();
  await checkThumbnail();
});
