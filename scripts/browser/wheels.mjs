import {checkPage, click, coupe, evaluate, fill, interceptOnce, navigate, origin, phone, press, run, selector, text, touch, until, visible} from './driver.mjs';
import {checkWheelTable} from './wheel-table.mjs';
import {checkWheelSetEdit} from './wheel-set-edit.mjs';

const editor = '#wheel-editor';
const input = name => editor + ' [name=' + name + ']';
const operation = name => '.fitment [data-operation=' + name + ']';
const save = editor + ' .primary';
const frontTires = '.wheel-tires .front';
const rearTires = '.wheel-tires .rear';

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

async function firstSetup() {
  await text(operation('setup'), 'Set up wheels');
  if (await evaluate('document.querySelectorAll(".fitment button, .fitment a").length !== 1')) {
    throw new Error('Competing wheel actions before first setup');
  }
}

async function tireChecks(layout, treadID) {
  const bike = layout === 'bike';
  const positions = bike ? ['front', 'rear'] :
    ['left_front', 'right_front', 'left_rear_inner', 'right_rear_inner', 'left_rear_outer', 'right_rear_outer'];
  const checks = bike ? ['durometer', 'pressure', 'tread'] : ['durometer', 'tread', 'pressure'];
  const kind = '#measurement-editor #measurement-kind';
  const inputs = '#measurement-editor #wheel-values input';
  const field = position => inputs + '[data-position=' + position + ']';
  await click('#add-measurement');
  await visible(kind);
  for (const check of checks) {
    await fill(kind, check);
    await evaluate(selector(kind) + '.dispatchEvent(new Event("change", {bubbles:true}))');
    await visible(field(positions[0]));
    const fields = await evaluate(`[...document.querySelectorAll('${inputs}')].map(i => [i.dataset.position, i.required])`);
    if (await evaluate(selector('#measurement-editor #measurement-layout') + '.value') !== layout ||
        fields.map(([p]) => p).join() !== positions.join() ||
        fields.some(([, required]) => required !== (check === 'pressure'))) {
      throw new Error('Wrong ' + layout + ' fields for ' + check);
    }
  }

  // Save one spot on the bike and a distinct pressure for each tire on the truck.
  const values = bike ? [['rear', 5.5]] : positions.map((p, i) => [p, 50 + i]);
  for (const [position, value] of values) await fill(field(position), value);
  await checkPage('phone ' + layout + ' tire readings');
  await click('#measurement-editor #save-measurement');
  await text('#measurement-saved', 'saved.');
  const sets = await evaluate(`import('/app/shell.js').then(async ({read}) => {
    const vehicle = location.pathname.split('/').pop();
    return (await read('vehicles/' + vehicle + '/measurement-sets')).data.measurement_sets;
  })`);
  const saved = sets.find(set => set.readings.length === values.length);
  for (const [position, value] of values) {
    const reading = saved?.readings.find(r => r.position === position);
    if (reading?.value !== value || reading.unit !== (bike ? 'mm' : 'psi') || (bike && reading.metric_id !== treadID)) {
      throw new Error('Wrong saved ' + layout + ' reading for ' + position);
    }
  }
}

await run(async () => {
  await coupe();
  const {previous, first} = await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle_id = location.pathname.split('/').pop();
    const equipment = await read('vehicles/' + vehicle_id + '/wheel-equipment');
    const {data} = await read('services');
    const service_id = data.entries.find(s => s.name === 'Tire Mounting').id;
    const previous = await creator('work-records')({vehicle_id, completed_on:'2025-11-10', summary:'Earlier mounting',
      provider_kind:'in_house', services:[{service_id}]});
    return {previous, first: equipment.data.sets[0].wheel_set_id};
  })`);
  await text('[data-key=tires]', 'Wheels');
  await click('[data-key=tires]');
  await text('#service-title', 'Wheels and Tires');
  if (!await evaluate('document.title.startsWith("Wheels and Tires · ")')) throw new Error('Wrong wheel page title');
  await firstSetup();
  await text('.related-services a[href="/app/work/' + previous + '"]', 'Tire Mounting');
  await checkPage('first wheel setup');
  await evaluate(selector(operation('setup')) + '.focus()');
  await press('Enter', 13);
  await visible(editor + '[open]');
  await change('set_name', 'Factory alloys');
  await change('set_description', 'Polished alloys');
  await change('acquired_on', '2025-12-15');
  await change('layout', 'dually');
  await change('diameter_in', 17);
  await change('width_in', 6.5);
  await change('offset_mm', 0);
  await change('tires', 'same');
  await change('tire_name', 'Highway A/T');
  await change('tire_size', 'LT245/75R17');
  await checkpoint(1, 12100);
  await checkPage('add dually set');
  await evaluate(interceptOnce('/wheel-equipment', {method: 'POST'}));
  await click(save);
  await text(editor + ' [role=status]', 'Could not confirm');
  await click('#cancel-wheel');
  await click(operation('setup'));
  await text(save, 'Retry save');
  await confirm(frontTires, 'Highway A/T');
  await text(rearTires, 'Highway A/T');
  await text(operation('create'), 'Add wheel set');
  if (await evaluate('document.querySelectorAll(".wheel-set").length !== 1')) throw new Error('Setup created a second set');
  await text('#meter', '12,100 mi');
  await visible('.axles.dually');
  await text('.wheel-spec', 'Polished alloys');
  await text('.wheel-spec', 'Installed Jan 1, 2026 · 12,100 mi');
  await text('.installed-set th', 'Factory alloys');
  await text('.installed-set .set-wheels', '17 × 6.5 in · ET 0');
  await text('.installed-set .set-wheels', 'Rear × 4');
  if (await evaluate('document.querySelectorAll(".axles .tread").length !== 6 || !!document.querySelector(".fitment [data-operation=install]")')) {
    throw new Error('Incorrect dually installation');
  }
  await click('.installed-set .set-toggle');
  await visible('.wheel-members .edit-wheel-set[href$="/wheel-sets/' + first + '/edit"]');
  await text('.wheel-details', 'right rear outer');
  const treadID = await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle_id = location.pathname.split('/').pop();
    const {data} = await read('vehicles/' + vehicle_id + '/wheel-equipment');
    const metric_id = await creator('metrics')({name:'Tread depth', result_kind:'numeric'});
    await creator('measurement-sets')({vehicle_id, observed_on:'2026-01-01', readings:[
      {metric_id, tire_id:data.wheels[0].tire_id, value:5.25, unit:'mm'},
      {metric_id, tire_id:data.wheels[1].tire_id, value:7.25, unit:'mm'}
    ]});
    return metric_id;
  })`);
  await click('.wheel-detail summary');
  await text('.wheel-detail', 'No files attached');
  await text('.wheel-detail', 'Tread depth · 5.25 mm');
  if (await evaluate(selector('.wheel-detail') + '.textContent.includes("7.25 mm")')) throw new Error('Mixed tire measurements');
  await checkPage('fitted dually');
  await click(operation('create'));
  await change('set_name', 'Snow wheels');
  if (await evaluate('!!' + selector(input('location')))) throw new Error('Offered a location picker for storage only');
  if (await evaluate(selector(input('layout')) + '.value') !== 'dually') throw new Error('Lost the current wheel layout');
  await confirm('.stored-set', 'No tires recorded');
  if (await evaluate('!!' + selector(operation('install')))) throw new Error('Offered to swap onto bare rims');
  await click(operation('mount'));
  await change('tire_name', 'Winter tire');
  await confirm('.stored-set', 'Winter tire');
  await text(operation('install'), 'Swap wheels');
  await click(operation('install'));
  await text(editor, 'Use saved positions');
  await text(editor, 'Highway A/T');
  await text(editor, 'Winter tire');
  await text(save, 'Record swap');
  await checkpoint(2, 12500);
  await checkPage('swap sets');
  await confirm('.wheel-current', 'Snow wheels');
  await text('.wheel-changes .activity-label', 'Snow wheels');
  await text('.stored-set .set-tires', '400 mi per tire');
  await text('.stored-set .set-wheels', '400 mi per wheel');
  await checkWheelTable(change);
  await phone();
  await checkPage('phone wheel storage');
  await tireChecks('dually', treadID);
  const swap = operation('install');
  await visible(swap);
  await evaluate(selector(swap) + '.scrollIntoView({block:"center"})');
  await touch('touchStart', swap);
  await touch('touchEnd');
  await visible(editor + '[open]');
  await text(editor, 'Use last positions');
  await checkpoint(3, 12900);
  await confirm('.wheel-current', 'Factory alloys');
  await click('.installed-set [data-operation=replace]');
  await change('scope', 'front');
  await change('tire_name', 'New front');
  await checkpoint(4, 13000);
  await checkPage('phone replace front tires');
  await confirm(frontTires, 'New front');
  await text(frontTires, 'Mileage unknown');
  await text(rearTires, 'Highway A/T');
  await text(rearTires, '500 mi per tire');
  await text('.wheel-spec', 'Installed Jan 3, 2026 · 12,900 mi');
  await text('.installed-set .set-wheels', '500 mi recorded per wheel · partial');
  const installed = await evaluate(selector('.wheel-current') + '.innerText');
  await click('.stored-set [data-operation=replace]');
  if (await evaluate(selector(input('reading')) + '.getClientRects().length')) throw new Error('Stored tires requested odometer');
  await change('performed_on', '2026-01-04');
  await change('tire_name', 'New snow tires');
  await confirm('.stored-set', 'New snow tires');
  await text('.stored-set .set-wheels', '400 mi per wheel');
  if (await evaluate(selector('.wheel-current') + '.innerText') !== installed) throw new Error('Stored replacement changed the fitted set');
  await click('.stored-set .set-toggle');
  await text('.wheel-members', 'New snow tires');
  await checkPage('phone stored wheel details');
  await click('.stored-set .set-toggle');
  if (await evaluate('!!document.querySelector(".wheel-members")')) throw new Error('Stored wheel details stayed open');
  await click('.stored-set .set-toggle');
  await click(operation('dismount'));
  await change('performed_on', '2026-01-04');
  await confirm('.stored-set', 'No tires recorded');
  await click('.installed-set .set-toggle');
  await click(operation('remove'));
  await checkpoint(5, 13500);
  await confirm('.fitment', 'No current wheel');
  await checkPage('phone stored sets');
  await click('#configuration-link');
  await text('.fitment', 'No current wheel');
  await text('.fitment a[href="#lamp=wheels"]', 'Wheels and Tires');
  if (await evaluate('!!document.querySelector(".fitment button[data-operation]")')) throw new Error('Configuration showed wheel actions');

  // New vehicles can start from a stored set without any installed positions.
  for (const [layout, display, front, rear] of [
    ['bike', 'Example bike', '120/70R17', '190/55R17'],
    ['car', 'Staggered coupe', '245/35R19', '305/30R19']
  ]) {
    const vehicle = {display_name: display, odometer_unit: 'mi'};
    if (layout === 'car') vehicle.initial_wheel_set = {name: 'Factory wheels', description: 'Orange OEM'};
    const id = await evaluate(`import('/app/shell.js').then(({creator}) => creator('vehicles')(${JSON.stringify(vehicle)}))`);
    await navigate(origin + '/app/vehicle/' + id + '#lamp=wheels');
    await text('#vehicle', display);
    await firstSetup();
    if (vehicle.initial_wheel_set) await text('.fitment', vehicle.initial_wheel_set.description);
    await click(operation('setup'));
    const initial = vehicle.initial_wheel_set?.name || 'Road wheels';
    if (await evaluate(selector(input('set_name')) + '.value') !== initial) throw new Error('Lost initial set name');
    await change('set_name', 'Road');
    await change('layout', layout);
    await change('location', 'stored');
    await click(input('staggered'));
    await change('diameter_in', 19);
    await change('width_in', 8.5);
    await change('offset_mm', 35);
    await change('rear_diameter_in', 19);
    await change('rear_width_in', 11);
    await change('rear_offset_mm', -10);
    await change('tires', 'split');
    await change('tire_name', 'Touring');
    await change('tire_size', front);
    await change('rear_tire_size', rear);
    await confirm('.stored-set', 'Touring');
    if (vehicle.initial_wheel_set) await text('.stored-set', vehicle.initial_wheel_set.description);
    await visible('.stored-set .set-toggle');
    await visible(operation('create'));
    if (await evaluate('!!document.querySelector(".fitment [data-operation=setup]")')) throw new Error('Left an extra empty set');
    await text(operation('install'), 'Install wheels');
    await click(operation('install'));
    await text(save, 'Install wheels');
    await checkpoint(1, 0);
    await click(input('wheel-unit') + '[value=km]');
    await confirm(frontTires, front);
    await text(rearTires, rear);
    await text('#meter', '0 km');
    await visible('.axles.' + layout);
    const number = await evaluate('document.querySelectorAll(".axles .tread").length');
    if (number !== (layout === 'bike' ? 2 : 4)) throw new Error('Incorrect wheel diagram');
    await text('.installed-set .set-wheels', '19 × 8.5 in · ET +35');
    await text('.installed-set .set-wheels', '19 × 11 in · ET -10');
    await checkPage('phone ' + layout);
    if (layout === 'bike') await tireChecks(layout, treadID);
    await click(operation('replace'));
    // The dashboard shows the recorded kilometers. A new reading still
    // defaults to this vehicle's configured miles.
    await visible(input('wheel-unit') + '[value=mi]:checked');
    await click(input('wheel-unit') + '[value=km]');
    await change('tire_name', 'Replacement');
    if (await evaluate(selector(input('tire_size')) + '.value') !== front ||
        await evaluate(selector(input('rear_tire_size')) + '.value') !== rear) throw new Error('Lost staggered tire sizes');
    await change('scope', 'front');
    await visible(input('tire_size'));
    if (await evaluate(selector(input('rear_tire_size')) + '.getClientRects().length')) throw new Error('Rear size shown for front only');
    await change('scope', 'rear');
    await visible(input('rear_tire_size'));
    if (await evaluate(selector(input('tire_size')) + '.getClientRects().length')) throw new Error('Front size shown for rear only');
    await checkpoint(2, 100);
    await confirm(rearTires, 'Replacement · ' + rear);
    await text(frontTires, 'Touring · ' + front);
    await text(frontTires, layout === 'bike' ? '100 km on tire' : '100 km per tire');
    await text(rearTires, 'Mileage unknown');
  }
  await checkWheelSetEdit();
});
