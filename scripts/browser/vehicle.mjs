import {call, checkPage, click, coupe, evaluate, fill, input, interceptOnce, phone, press,
  run, selector, text, touch, until, visible} from './driver.mjs';
import {closeCrop, crop, saveCrop, selectImage} from './controls.mjs';

const record = () => evaluate(`import('/app/shell.js').then(async ({read}) =>
  (await read('vehicles/' + location.pathname.split('/')[3])).data)`);
const submit = '#vehicle-editor .primary';
const saved = async () => {
  await click(submit);
  await visible('#edit-vehicle');
};

async function checkVehicleDetails() {
  await text('#meter abbr', 'ODO');
  // The fleet summary and editor controls both omit odometer checkpoint links.
  const checkpoint = await evaluate(`import('/app/shell.js').then(async ({creator, read, request}) => {
    const id = location.pathname.split('/')[3];
    const key = await creator('odometer-readings')({vehicle_id:id, observed_on:'2021-01-01', reading:120, unit:'mi'});
    const path = 'vehicles/' + id;
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, odometer_in_id:key}});
    return key;
  })`);
  await click('#edit-vehicle');
  await visible('[name=display_name]');
  await checkPage('vehicle identity');
  await input('[name=display_name]', 'Blue coupe');
  await input('[name=make]', 'Example');
  await input('[name=model]', 'Sport');
  await input('[name=trim]', 'GT');
  await input('[name=generation_code]', 'B2');
  await text('#preview strong', 'Blue coupe');
  await text('#preview small', '2020 Example Sport GT · B2');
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
  await saved();
  await text('#vehicle', 'Blue coupe');
  await text('#model', '2020 Example Sport GT · B2');
  await text('#choices [aria-current] small', '2020 Example Sport GT · B2');
  const car = await record();
  if (car.odometer_in_id !== checkpoint || car.paint_code !== '031' || car.paint_name !== 'Ocean blue' || car.build_year !== 2019 ||
      car.build_month !== 12 || car.option_codes !== '001\n021' || car.displacement_cc !== 1998 ||
      car.notes !== 'Keep this note' || car.display_color !== '#794de1') {
    throw new Error('Edited vehicle details did not round trip');
  }
}

async function openAppearance() {
  await click('#edit-vehicle');
  await visible('#section');
  await fill('#section', 'appearance');
  await evaluate(selector('#section') + '.dispatchEvent(new Event("change"))');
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
  await visible('#edit-vehicle');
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
  await coupe();
  await call('Emulation.setDeviceMetricsOverride', {width: 1360, height: 960, deviceScaleFactor: 1, mobile: false});
  await checkVehicleDetails();
  await phone();
  await checkVehicleColor();
  await checkThumbnail();
});
