import {checkPage, click, coupe, evaluate, fill, interceptOnce, navigate, origin, phone, press, run, selector, text, touch, until, visible} from './driver.mjs';

const editor = '#wheel-editor';
const input = name => editor + ' [name=' + name + ']';
const operation = name => '.fitment [data-operation=' + name + ']';
const save = editor + ' .primary';

async function change(name, value) {
  await fill(input(name), value);
  await evaluate(selector(input(name)) + '.dispatchEvent(new Event("change", {bubbles:true}))');
}

async function checkpoint(day, reading) {
  await change('performed_on', '2026-01-0' + day);
  await change('reading', reading);
}

async function confirm(selector, value) {
  await click(save);
  await until('!document.querySelector("#wheel-editor").open', 'wheel save');
  await text(selector, value);
}

await run(async () => {
  await coupe();
  await click('[data-key=tires]');
  await text('.fitment', 'No current wheel');
  await evaluate(selector(operation('create')) + '.focus()');
  await press('Enter', 13);
  await visible(editor + '[open]');
  await change('set_name', 'Factory alloys');
  await change('layout', 'dually');
  await change('tires', 'same');
  await change('tire_name', 'Highway A/T');
  await change('tire_size', 'LT245/75R17');
  await checkpoint(1, 12100);
  await checkPage('add dually set');
  await evaluate(interceptOnce('/wheel-equipment', {method: 'POST'}));
  await click(save);
  await text(editor + ' [role=status]', 'Could not confirm');
  await click('#cancel-wheel');
  await click(operation('create'));
  await text(save, 'Retry save');
  await confirm('.wheel-current', '6 × Highway A/T');
  await text('#meter', '12,100 mi');
  await visible('.axles.dually');
  await click('.wheel-current summary');
  await text('.wheel-details', 'right rear outer');
  await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle_id = location.pathname.split('/').pop();
    const {data} = await read('vehicles/' + vehicle_id + '/wheel-equipment');
    const metric_id = await creator('metrics')({name:'Tread depth', result_kind:'numeric'});
    await creator('measurement-sets')({vehicle_id, observed_on:'2026-01-01', readings:[
      {metric_id, tire_id:data.wheels[0].tire_id, value:5.25, unit:'mm'},
      {metric_id, tire_id:data.wheels[1].tire_id, value:7.25, unit:'mm'}
    ]});
  })`);
  await click('.wheel-detail summary');
  await text('.wheel-detail', 'No files attached');
  await text('.wheel-detail', 'Tread depth · 5.25 mm');
  if (await evaluate(selector('.wheel-detail') + '.textContent.includes("7.25 mm")')) throw new Error('Mixed tire measurements');
  await checkPage('fitted dually');
  await click(operation('create'));
  await change('set_name', 'Snow wheels');
  if (await evaluate(selector(input('layout')) + '.value') !== 'dually') throw new Error('Lost the current wheel layout');
  await confirm('.stored-set', 'No tires recorded');
  await click(operation('mount'));
  await change('tire_name', 'Winter tire');
  await confirm('.stored-set', 'Winter tire');
  await click(operation('install'));
  await checkpoint(2, 12500);
  await checkPage('swap sets');
  await confirm('.wheel-current', 'Snow wheels');
  await text('.stored-set', '400 mi per tire');
  await phone();
  await checkPage('phone wheel storage');
  const swap = operation('install');
  await visible(swap);
  await evaluate(selector(swap) + '.scrollIntoView({block:"center"})');
  await touch('touchStart', swap);
  await touch('touchEnd');
  await visible(editor + '[open]');
  await text(editor, 'Use last positions');
  await checkpoint(3, 12900);
  await confirm('.wheel-current', 'Factory alloys');
  await click(operation('replace'));
  await change('scope', 'front');
  await change('tire_name', 'New front');
  await checkpoint(4, 13000);
  await checkPage('phone replace front tires');
  await confirm('.wheel-current', '2 × New front');
  await text('.wheel-current', '4 × Highway');
  await text('.wheel-current', 'partial');
  await click(operation('dismount'));
  await change('performed_on', '2026-01-04');
  await confirm('.stored-set', 'No tires recorded');
  await click(operation('remove'));
  await checkpoint(5, 13500);
  await confirm('.fitment', 'No current wheel');
  await checkPage('phone stored sets');
  await click('#configuration-link');
  await text('.fitment', 'No current wheel');
  if (await evaluate('!!document.querySelector(".fitment button[data-operation]")')) throw new Error('Configuration showed wheel actions');

  // New vehicles can start from a stored set without any installed positions.
  for (const [layout, display, front, rear] of [
    ['bike', 'Example bike', '120/70R17', '190/55R17'],
    ['car', 'Staggered coupe', '245/35R19', '305/30R19']
  ]) {
    const id = await evaluate(`import('/app/shell.js').then(({creator}) => creator('vehicles')({
      display_name: ${JSON.stringify(display)}, odometer_unit:'mi'
    }))`);
    await navigate(origin + '/app/vehicle/' + id + '#lamp=tires');
    await text('#vehicle', display);
    await text('.fitment', 'Set up Road wheels');
    await click(operation('setup'));
    if (await evaluate(selector(input('set_name')) + '.value') !== 'Road wheels') throw new Error('Lost initial set name');
    await change('set_name', 'Road');
    await change('layout', layout);
    await change('location', 'stored');
    await change('tires', 'split');
    await change('tire_name', 'Touring');
    await change('tire_size', front);
    await change('rear_tire_size', rear);
    await confirm('.stored-set', 'Touring');
    if (await evaluate('!!document.querySelector(".fitment [data-operation=setup]")')) throw new Error('Left an extra empty set');
    await click(operation('install'));
    await checkpoint(1, 0);
    await change('unit', 'km');
    await confirm('.wheel-current', front + ' · front');
    await text('.wheel-current', rear + ' · rear');
    await text('#meter', '0 km');
    await visible('.axles.' + layout);
    await checkPage('phone ' + layout);
    await click(operation('replace'));
    if (await evaluate(selector(input('unit')) + '.value') !== 'km') throw new Error('Stale odometer unit');
    await change('tire_name', 'Replacement');
    await change('tire_size', front);
    await change('rear_tire_size', rear);
    await change('scope', 'front');
    await visible(input('tire_size'));
    if (await evaluate(selector(input('rear_tire_size')) + '.getClientRects().length')) throw new Error('Rear size shown for front only');
    await change('scope', 'rear');
    await visible(input('rear_tire_size'));
    if (await evaluate(selector(input('tire_size')) + '.getClientRects().length')) throw new Error('Front size shown for rear only');
    await checkpoint(2, 100);
    await confirm('.wheel-current', 'Replacement · ' + rear + ' · rear');
    await text('.wheel-current', 'Touring · ' + front + ' · front');
  }
});
