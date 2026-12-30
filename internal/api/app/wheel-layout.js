import {count, quantity} from './format.js';

export const layouts = {
  bike: ['front', 'rear'],
  car: ['left_front', 'right_front', 'left_rear', 'right_rear'],
  dually: ['left_front', 'right_front', 'left_rear_inner', 'left_rear_outer', 'right_rear_inner', 'right_rear_outer']
};

export function layoutOf(positions) {
  return Object.keys(layouts).find(key => positions.length === layouts[key].length &&
    layouts[key].every(p => positions.includes(p)));
}

export const axle = position => position?.split('_').find(word => word === 'front' || word === 'rear');
export const label = position => position?.replaceAll('_', ' ');

// A recorded set on a change describes the incoming wheels only. Check
// every current installation and every member before naming a fitted set.
export function equipmentGroups({wheels, sets}) {
  const groups = new Map(sets.map(set => [set.wheel_set_id, {...set, owned: true, wheels: []}]));
  const fitted = wheels.filter(w => w.position);
  for (const wheel of wheels) {
    const id = wheel.wheel_set_id;
    if (!id) continue;
    // A set can be on loan from another vehicle. Show it here without
    // offering to edit its ownership or the other vehicle's equipment.
    if (!groups.has(id)) groups.set(id, {wheel_set_id: id, set_name: wheel.set_name, wheels: []});
    groups.get(id).wheels.push(wheel);
  }
  const group = groups.get(fitted[0]?.wheel_set_id);
  const installed = group && group.wheels.length === fitted.length && group.wheels.every(w => w.position) ? group : null;
  const name = installed?.set_name || (fitted.some(w => w.wheel_set_id) ? 'Mixed fitment' : 'Individual wheels');
  const inventory = [...groups.values()].filter(set => set !== installed);
  if (installed) inventory.unshift(installed);
  for (const set of inventory) {
    set.stored = set.wheels.length > 0 && set.wheels.every(w => !w.position && !w.elsewhere);
  }
  // A swap takes every mounted wheel in one stored set and covers every
  // fitted position. The editor checks the mapping for the selected set.
  const candidates = inventory.filter(set => set.owned && set.stored &&
    (!fitted.length || set.wheels.length === fitted.length) && set.wheels.every(w => w.tire_mounting_id));
  return {name, installed, fitted, inventory, candidates};
}

export const positionHint = w => w.position || w.last_position || w.preferred_position;

export function rimSize(w) {
  const diameter = w.diameter_in, width = w.width_in;
  const size = diameter != null && width != null ? quantity(diameter) + ' × ' + quantity(width, 'in') :
    diameter != null ? quantity(diameter, 'in') + ' diameter' : width != null ? quantity(width, 'in') + ' wide' : '';
  const offset = w.offset_mm == null ? '' : 'ET ' + (w.offset_mm > 0 ? '+' : '') + quantity(w.offset_mm);
  return [size, offset, w.wheel_size].filter(Boolean).join(' · ');
}

export const tireModel = w => [w.tire_name, w.make, w.model].filter(Boolean).join(' · ');

// Combine identical rows on one axle, keeping staggered sizes, unpaired
// rims and mixed tires distinct. Dual rears usually form a single row.
export function axleRows(wheels) {
  const groups = new Map();
  for (const w of wheels) {
    const end = axle(positionHint(w));
    const key = JSON.stringify([end, rimSize(w), !!w.tire_id, tireModel(w), w.tire_size]);
    if (!groups.has(key)) groups.set(key, {end, members: []});
    groups.get(key).members.push(w);
  }
  const order = ['front', 'rear', undefined];
  return [...groups.values()].sort((a, b) => order.indexOf(a.end) - order.indexOf(b.end));
}

// Suggest a previous mapping only when it still covers the whole layout.
// Count alone cannot establish the actual positions of a stored set.
export function destinations(wheels, fitted) {
  const last = wheels.map(w => w.last_position || w.preferred_position);
  const current = fitted.map(w => w.position);
  const reuse = last.every(Boolean) && new Set(last).size === wheels.length &&
    (!current.length || current.length === last.length && current.every(p => last.includes(p)));
  if (reuse) return {positions: last, reuse: wheels.every(w => w.last_position)};
  const preset = Object.values(layouts).find(p => p.length === wheels.length);
  const positions = current.length ? layouts[layoutOf(current)] || current : preset || wheels.map(() => '');
  return {positions, reuse};
}

// Distance belongs to each tire or rim. Four wheels driven 100 miles
// together still show 100 miles. Differing histories produce a range.
function mileage(wheels, unit, part) {
  const prefix = part === 'wheel' ? 'wheel_' : '';
  const key = prefix + (unit === 'km' ? 'known_km' : 'known_miles');
  const values = wheels.map(w => w[key]).filter(n => n != null);
  if (!values.length) return part === 'wheel' ? 'Wheel mileage unknown' : 'Mileage unknown';
  const min = Math.min(...values), max = Math.max(...values);
  const range = (min === max ? '' : quantity(min) + '–') + quantity(max, unit);
  const suffix = (wheels.length === 1 ? ' on ' : ' per ') + part;
  const missing = wheels.length - values.length;
  if (!missing && !wheels.some(w => w[prefix + 'incomplete'])) return range + suffix;
  return range + ' recorded' + suffix + ' · partial' + (missing ? ' · ' + count(missing, part) + ' unknown' : '');
}

export const tireMileage = (wheels, unit) => mileage(wheels, unit, 'tire');
export const wheelMileage = (wheels, unit) => mileage(wheels, unit, 'wheel');
