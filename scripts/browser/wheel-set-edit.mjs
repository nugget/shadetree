import {checkPage, click, evaluate, input, interceptOnce, navigate, origin, press, selector, text, until, visible} from './driver.mjs';

const toggle = id => '.wheel-set[data-set-id="' + id + '"] .set-toggle';
const field = name => '#wheel-set-editor [name=' + name + ']';
const record = id => evaluate(`import('/app/shell.js').then(async ({read}) => (await read('wheel-sets/${id}')).data)`);

async function open(id) {
  await click(toggle(id));
  await click('.wheel-members .edit-wheel-set[href$="/wheel-sets/' + id + '/edit"]');
  await visible(field('name'));
}

async function blocked(message) {
  await text('#ownership-hint', message);
  if (!await evaluate(`${selector('#retire-set')}.disabled && ${selector('#delete-set')}.hidden`)) {
    throw new Error('Unexpected set removal actions');
  }
}

export async function checkWheelSetEdit() {
  const {vehicle, road} = await evaluate(`import('/app/shell.js').then(async ({creator, read}) => {
    const vehicle = await creator('vehicles')({
      display_name: 'Set editor coupe',
      initial_wheel_set: {name: 'Road wheels', positions: ['left_front', 'right_front', 'left_rear', 'right_rear']}
    });
    const {data} = await read('vehicles/' + vehicle + '/wheel-equipment');
    return {vehicle, road: data.sets[0].wheel_set_id};
  })`);
  const inventory = origin + '/app/vehicle/' + vehicle + '#lamp=wheels';
  await navigate(inventory);
  await open(road);
  await blocked('Add another set');
  await input(field('name'), 'Factory wheels');
  await input(field('description'), 'Orange OEM');
  await input(field('acquired_on'), '2020-01-02');
  await input(field('notes'), 'Keep this note');
  await checkPage('edit wheel set');
  await evaluate(interceptOnce('/wheel-sets/' + road, {method: 'PUT'}));
  await click('#save-set');
  await text('#set-status', 'Could not confirm');
  await text('#save-set', 'Retry save');
  await click('#save-set');
  await visible(toggle(road));
  if (await evaluate('location.href') !== inventory) throw new Error('Wheel editor lost its vehicle or lamp');
  const saved = await record(road);
  if (saved.vehicle_id !== vehicle || saved.name !== 'Factory wheels' || saved.description !== 'Orange OEM' ||
      saved.acquired_on !== '2020-01-02' || saved.notes !== 'Keep this note') throw new Error('Lost wheel set metadata');

  await open(road);
  await input(field('name'), 'Stale edit');
  const {track, unused, mount} = await evaluate(`import('/app/shell.js').then(async ({creator, read, request}) => {
    const vehicle_id = '${vehicle}';
    const path = 'wheel-sets/${road}';
    const {data, version} = await read(path);
    await request(path, {method:'PUT', version, value:{...data, notes:'Concurrent edit'}});
    const unused = await creator('wheel-sets')({vehicle_id, name:'Duplicate'});
    const track = await creator('wheel-sets')({vehicle_id, name:'Track'});
    const wheel_id = await creator('wheels')({wheel_set_id:track, name:'Test rim'});
    const tire_id = await creator('tires')({name:'Test tire'});
    const mount = await creator('tire-mountings')({wheel_id, tire_id, mounted_on:'2025-02-01'});
    await creator('wheel-changes')({vehicle_id, wheel_set_id:track, performed_on:'2025-02-02',
      positions:[{position:'left_front', wheel_id, tire_mounting_id:mount}]});
    return {track, unused, mount};
  })`);
  await click('#save-set');
  await text('#set-status', 'changed');
  await click('#cancel-set');
  await visible(toggle(road));
  const latest = await record(road);
  if (latest.name !== saved.name || latest.notes !== 'Concurrent edit') throw new Error('Overwrote a concurrent wheel set edit');

  await text('.wheel-tires', 'left front');
  if (await evaluate('!!document.querySelector(".wheel-current .axles")')) throw new Error('Guessed a layout from one fitted wheel');
  await open(track);
  await blocked('Remove all wheels');
  await evaluate(`import('/app/shell.js').then(({creator}) => creator('wheel-changes')({
    vehicle_id:'${vehicle}', performed_on:'2025-02-03', positions:[{position:'left_front', remove:true}]
  }))`);
  await click('#cancel-set');
  await open(track);
  if (!await evaluate(selector('#delete-set') + '.hidden')) throw new Error('Offered to delete a set with wheels');
  await click('#retire-set');
  await text('#retirement', 'dismount them first');
  await checkPage('retire wheel set');
  await press('Escape', 27);
  await until('!' + selector('#retirement') + '.open', 'cancel retirement');
  if ((await record(track)).disposed_on) throw new Error('Retired a set without confirmation');
  await click('#retire-set');
  await input('#retirement [name=disposed_on]', '2025-02-04');
  await input('#retirement [name=disposition]', 'Sold');
  await click('#confirm-retirement');
  await visible(toggle(road));
  const sold = await record(track);
  if (sold.disposed_on !== '2025-02-04' || sold.disposition !== 'Sold' || await evaluate('!!' + selector(toggle(track)))) {
    throw new Error('Wheel set retirement');
  }
  if (await evaluate(`import('/app/shell.js').then(async ({read}) =>
    !!(await read('tire-mountings/${mount}')).data.dismounted_on)`)) throw new Error('Retirement dismounted a tire');

  await open(unused);
  await click('#delete-set');
  await visible(toggle(road));
  if (await evaluate('!!' + selector(toggle(unused)))) throw new Error('Unused set still in inventory');
}
