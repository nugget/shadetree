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
export function equipmentGroups(wheels) {
  const sets = new Map();
  const fitted = [];
  for (const wheel of wheels) {
    if (wheel.position) fitted.push(wheel);
    const id = wheel.wheel_set_id;
    if (!id) continue;
    if (!sets.has(id)) sets.set(id, []);
    sets.get(id).push(wheel);
  }
  const group = sets.get(fitted[0]?.wheel_set_id);
  const complete = group?.length === fitted.length && group.every(w => w.position);
  const name = complete ? group[0].set_name : fitted.some(w => w.wheel_set_id) ? 'Mixed fitment' : 'Individual wheels';
  const stored = [], split = [];
  for (const members of sets.values()) {
    if (members.every(w => w.position)) continue;
    if (members.some(w => w.position || w.elsewhere)) split.push(members);
    else stored.push(members);
  }
  return {name, fitted, stored, split};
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

export function tireMileage(wheels, unit) {
  const key = unit === 'km' ? 'known_km' : 'known_miles';
  const values = wheels.map(w => w[key]).filter(n => n != null);
  if (!values.length) return 'Mileage unknown';
  const min = Math.min(...values), max = Math.max(...values);
  const partial = wheels.some(w => w.incomplete || w[key] == null);
  const range = (min === max ? '' : quantity(min) + '–') + quantity(max, unit);
  if (partial) return range + ' recorded · partial' +
    (values.length === wheels.length ? '' : ' · ' + count(wheels.length - values.length, 'tire') + ' unknown');
  return range + (wheels.length === 1 ? ' on tire' : ' per tire');
}
