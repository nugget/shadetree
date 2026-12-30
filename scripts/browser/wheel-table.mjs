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

async function swapAmongSets(change, track) {
  // The pair has tires but cannot replace a complete four-wheel fitment.
  for (const [name, layout] of [['Spare pair', 'bike'], ['Winter', 'car']]) {
    await click('.fitment [data-operation=create]');
    await change('set_name', name);
    await change('layout', layout);
    await change('tires', 'same');
    await change('tire_name', name + ' tire');
    await click('#wheel-editor .primary');
    await text('.wheel-inventory', name + ' tire');
  }
  await click('.wheel-current [data-operation=install]');
  await visible('#wheel-editor [name=wheel_set_id]');
  const choices = await evaluate(`[...document.querySelectorAll('#wheel-editor [name=wheel_set_id] option')].map(option => ({
    id:option.value, selected:option.selected, name:document.querySelector('.wheel-set[data-set-id="' + option.value + '"] .set-toggle')?.textContent
  }))`);
  if (choices.map(choice => choice.name).sort().join() !== 'Factory,Winter') throw new Error('Incorrect swap choices');
  const target = choices.find(choice => !choice.selected);
  await change('performed_on', '2025-04-05');
  await change('reading', 12200);
  await change('wheel_set_id', target.id);
  await checkPage('choose among stored sets');
  await click('#wheel-editor .primary');
  await text('.installed-set[data-set-id="' + target.id + '"] th', target.name);
  await text('.wheel-spec', 'Installed Apr 5, 2025 · 12,200 mi');
  await text('.stored-set[data-set-id="' + track + '"] .set-tires', '200 mi per tire');
}

export async function checkWheelTable(change) {
  const previous = await evaluate('location.href');
  const {vehicle, factory, track} = await staggeredSets();
  const path = '/app/vehicle/' + vehicle;
  await navigate(origin + path + '#lamp=wheels');
  await text('#vehicle', 'Inventory coupe');
  await visible('table.wheel-inventory .stored-set');
  const sections = await evaluate(`[...document.querySelectorAll('.wheel-page :is(.wheel-current, .wheel-sets, .wheel-changes, .related-services)')].map(section => {
    const {top, bottom} = section.getBoundingClientRect();
    return {top, bottom, title:section.querySelector('h3')?.textContent};
  })`);
  if (sections.map(s => s.title).join() !== 'On Inventory coupe,Wheel sets,Wheel changes,Related services' ||
      sections.some((s, i) => i && s.top <= sections[i - 1].bottom)) throw new Error('Wheel sections ran together');
  const rows = await evaluate(`(() => {
    const tables = document.querySelectorAll('table.wheel-inventory');
    const table = tables[0];
    if (tables.length !== 1 || table.querySelector('table') || table.querySelectorAll('thead').length !== 1 ||
        table.tBodies[0].rows.length !== 2 || table.tHead.rows.length !== 1 ||
        [...table.tHead.rows[0].cells].map(c => c.textContent.trim()).join() !==
        'Set,Wheels,Mounted tires,Actions') return [];
    const columns = ['th[scope=row]', 'td.set-wheels', 'td.set-tires', 'td.set-actions'];
    return [...table.querySelectorAll('tr.wheel-set')].map(row => {
      if (row.cells.length !== columns.length || columns.some((css, i) => !row.cells[i].matches(css))) return null;
      const [set, wheels, tires, actions] = row.cells;
      return {installed:row.matches('.installed-set'), stored:row.matches('.stored-set'),
        set:set.innerText, wheels:wheels.innerText, tires:tires.innerText,
        replace:!!actions.querySelector('[data-operation=replace]')};
    });
  })()`);
  const [first, second] = rows;
  if (rows.length !== 2 || !first?.installed || !second?.stored) throw new Error('Expected one wheel table with the installed set first');
  if (!first.set.includes('Track') || !first.set.includes('Black forged') || !first.set.includes('Installed') ||
      !staggered(first.wheels, '18 × 9 in · ET +31', '18 × 11.5 in · ET -5') ||
      !first.tires.includes('Circuit R') || !staggered(first.tires, '255/35R18', '315/30R18') ||
      first.tires.includes('Touring GT') || !first.tires.includes('150 mi') ||
      !first.wheels.includes('150 mi')) throw new Error('Misaligned installed wheel set details');
  if (!second.set.includes('Factory') || !second.set.includes('Silver alloys') || !second.set.includes('In storage') ||
      !staggered(second.wheels, '19 × 8.5 in · ET +40', '19 × 11 in · ET +50') ||
      !second.tires.includes('Touring GT') || !staggered(second.tires, '245/35R19', '305/30R19') ||
      second.tires.includes('Circuit R') || second.tires.includes('150 mi') ||
      second.wheels.includes('150 mi')) throw new Error('Misaligned stored wheel set details');
  if (!first.replace || !second.replace || await evaluate(`document.querySelectorAll('.fitment [data-operation=install]').length !== 1 ||
    !!document.querySelector('.fitment [data-operation=remove], .wheel-current [data-operation=replace]')`)) {
    throw new Error('Swap belongs to the vehicle and tire replacement belongs to each set');
  }
  await checkPage('staggered wheel set inventory');
  for (const [row, id, model] of [['.installed-set', track, 'Circuit R'], ['.stored-set', factory, 'Touring GT']]) {
    await evaluate('document.querySelector("' + row + ' .set-toggle").focus()');
    await press('Enter', 13);
    await visible(row + ' .set-toggle[aria-expanded=true]');
    await text(row + ' + .wheel-members', model);
    await visible(row + ' + .wheel-members .edit-wheel-set[href="' + path + '/wheel-sets/' + id + '/edit"]');
    await press('Enter', 13);
    await visible(row + ' .set-toggle[aria-expanded=false]');
  }
  await click('.wheel-current [data-operation=install]');
  for (const label of ['Onto the vehicle', 'Factory', 'Silver alloys', 'Into storage', 'Track', 'Black forged']) {
    await text('#wheel-editor[open]', label);
  }
  if (await evaluate('!!document.querySelector("#wheel-editor select[name=wheel_set_id]")')) throw new Error('Unnecessary single-set picker');
  await click('#cancel-wheel');
  await swapAmongSets(change, track);
  await navigate(previous);
  await until('location.href === ' + JSON.stringify(previous), 'original wheel inventory');
  await visible('.installed-set');
}
