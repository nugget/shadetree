import {checkPage, click, evaluate, navigate, origin, press, text, until, visible} from './driver.mjs';

// Populate the first set in storage. The installed set should come first
// even though it was created second and sorts last by name.
async function staggeredSets() {
  return evaluate(`import('/app/shell.js').then(async ({creator, read, request}) => {
    const vehicle = await creator('vehicles')({display_name:'Inventory coupe', odometer_unit:'mi'});
    const path = 'vehicles/' + vehicle + '/wheel-equipment';
    const {data, version} = await read(path);
    const factory = data.sets[0].wheel_set_id;
    function items(model, diameter, front, rear) {
      return ['left_front', 'right_front', 'left_rear', 'right_rear'].map(position => {
        const [width_in, offset_mm, tire_size] = position.endsWith('front') ? front : rear;
        return {position, wheel_name:position, diameter_in:diameter, width_in, offset_mm, tire_name:model, tire_size};
      });
    }
    await request(path, {method:'POST', key:crypto.randomUUID(), version, value:{
      action:'create', wheel_set_id:factory, set_name:'Factory', set_description:'Silver alloys',
      mounted_on:'2025-04-01', items:items('Touring GT', 19, [8.5, 40, '245/35R19'], [11, 50, '305/30R19'])
    }});
    await request(path, {method:'POST', key:crypto.randomUUID(), version:(await read(path)).version, value:{
      action:'create', set_name:'Track', set_description:'Black forged',
      mounted_on:'2025-04-02', performed_on:'2025-04-03', reading:12000, unit:'mi',
      items:items('Circuit R', 18, [9, 31, '255/35R18'], [11.5, -5, '315/30R18'])
    }});
    await creator('odometer-readings')({vehicle_id:vehicle, observed_on:'2025-04-04', reading:12150, unit:'mi'});
    const {sets} = (await read(path)).data;
    return {vehicle, factory, track:sets.find(s => s.set_name === 'Track').wheel_set_id};
  })`);
}

function staggered(cell, front, rear) {
  return cell.includes(front) && cell.indexOf(rear) > cell.indexOf(front);
}

export async function checkWheelTable() {
  const previous = await evaluate('location.href');
  const {vehicle, factory, track} = await staggeredSets();
  const path = '/app/vehicle/' + vehicle;
  await navigate(origin + path + '#lamp=wheels');
  await text('#vehicle', 'Inventory coupe');
  await visible('table.wheel-inventory .stored-set');
  const sections = await evaluate(`[...document.querySelectorAll('.wheel-page section.panel')].map(section => {
    const {top, bottom} = section.getBoundingClientRect();
    return {top, bottom, title:section.querySelector('h3')?.textContent};
  })`);
  if (sections.map(s => s.title).join() !== 'On the vehicle,Wheel sets,Wheel changes,Related services' ||
      sections.some((s, i) => i && s.top <= sections[i - 1].bottom)) throw new Error('Wheel sections ran together');
  const rows = await evaluate(`(() => {
    const tables = document.querySelectorAll('table.wheel-inventory');
    const table = tables[0];
    if (tables.length !== 1 || table.querySelector('table') || table.querySelectorAll('thead').length !== 1 ||
        table.tBodies[0].rows.length !== 2 || table.tHead.rows.length !== 1 ||
        [...table.tHead.rows[0].cells].map(c => c.textContent.trim()).join() !==
        'Set,Wheels,Tires,Mileage,Actions') return [];
    const columns = ['th[scope=row]', 'td.set-wheels', 'td.set-tires', 'td.set-mileage', 'td.set-actions'];
    return [...table.querySelectorAll('tr.wheel-set')].map(row => {
      if (row.cells.length !== columns.length || columns.some((css, i) => !row.cells[i].matches(css))) return null;
      const [set, wheels, tires, mileage, actions] = row.cells;
      return {installed:row.matches('.installed-set'), stored:row.matches('.stored-set'),
        set:set.innerText, wheels:wheels.innerText, tires:tires.innerText, mileage:mileage.innerText,
        edit:actions.querySelector('.edit-wheel-set')?.pathname,
        install:!!actions.querySelector('[data-operation=install]')};
    });
  })()`);
  const [first, second] = rows;
  if (rows.length !== 2 || !first?.installed || !second?.stored) throw new Error('Expected one wheel table with the installed set first');
  if (!first.set.includes('Track') || !first.set.includes('Black forged') || !first.set.includes('Installed') ||
      !staggered(first.wheels, '18 × 9 in · ET +31', '18 × 11.5 in · ET -5') ||
      !first.tires.includes('Circuit R') || !staggered(first.tires, '255/35R18', '315/30R18') ||
      first.tires.includes('Touring GT') || !first.mileage.includes('150 mi')) throw new Error('Misaligned installed wheel set details');
  if (!second.set.includes('Factory') || !second.set.includes('Silver alloys') || !second.set.includes('In storage') ||
      !staggered(second.wheels, '19 × 8.5 in · ET +40', '19 × 11 in · ET +50') ||
      !second.tires.includes('Touring GT') || !staggered(second.tires, '245/35R19', '305/30R19') ||
      second.tires.includes('Circuit R') || second.mileage.includes('150 mi')) throw new Error('Misaligned stored wheel set details');
  if (first.install || !second.install || first.edit !== path + '/wheel-sets/' + track + '/edit' ||
      second.edit !== path + '/wheel-sets/' + factory + '/edit') throw new Error('Wheel set actions target the wrong set');
  await checkPage('staggered wheel set inventory');
  await evaluate('document.querySelector(".stored-set .set-toggle").focus()');
  await press('Enter', 13);
  await visible('.stored-set .set-toggle[aria-expanded=true]');
  await text('.stored-set + .wheel-members', 'Touring GT');
  await press('Enter', 13);
  await visible('.stored-set .set-toggle[aria-expanded=false]');
  await click('.stored-set .set-actions [data-operation=install]');
  await text('#wheel-editor[open]', 'Track → Factory');
  await click('#cancel-wheel');
  await navigate(previous);
  await until('location.href === ' + JSON.stringify(previous), 'original wheel inventory');
  await visible('.installed-set');
}
