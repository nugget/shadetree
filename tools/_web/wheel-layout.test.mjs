import assert from 'node:assert/strict';
import test from 'node:test';
import {
  axle, axleRows, destinations, equipmentGroups, layoutNames, layoutOf, layouts, rimSize, tireMileage, tirePositions, wheelMileage
} from '../../internal/api/app/wheel-layout.js';

test('positions identify a layout even after a rotation', () => {
  for (const [name, positions] of Object.entries(layouts)) {
    const previous = positions.toReversed();
    const wheels = previous.map(last_position => ({last_position}));
    const fitted = positions.map(position => ({position}));
    assert.equal(layoutOf(previous), name);
    assert.deepEqual(destinations(wheels, fitted), {positions: previous, reuse: true});
    assert.deepEqual(destinations(wheels.map(() => ({})), fitted), {positions, reuse: false});
  }
  assert.equal(axle('right_rear_outer'), 'rear');
  assert.equal(axle('front'), 'front');
  assert.equal(axle('axle_2'), undefined);
  const custom = ['front', 'rear', 'sidecar'];
  assert.equal(layoutOf(custom), undefined);
  assert.deepEqual(destinations(custom.map(preferred_position => ({preferred_position})), []),
    {positions: custom, reuse: false});
  const wheels = ['front', 'rear', 'rear'].map(last_position => ({last_position}));
  assert.deepEqual(destinations(wheels, custom.map(position => ({position}))), {positions: custom, reuse: false});
});

test('tire checks follow installed positions across sets and omit stored spares', () => {
  const sets = [{wheel_set_id: 'road'}];
  assert.deepEqual(Object.keys(layoutNames).sort(), Object.keys(layouts).sort());
  for (const positions of Object.values(layouts)) {
    const wheels = positions.toReversed().map((position, i) => ({position, wheel_set_id: i ? 'road' : 'loan'}));
    wheels.push({wheel_set_id: 'road', preferred_position: 'spare'});
    assert.deepEqual(tirePositions({sets, wheels}), positions);
  }
  const custom = ['front', 'rear', 'sidecar'];
  assert.deepEqual(tirePositions({sets, wheels: custom.map(position => ({position}))}), custom);
});

test('unfitted tire checks use only unambiguous saved positions from owned sets in storage', () => {
  const sets = ['road', 'track', 'away'].map(wheel_set_id => ({wheel_set_id}));
  const positions = wheels => tirePositions({sets, wheels});
  const road = layouts.bike.map(preferred_position => ({wheel_set_id: 'road', preferred_position}));
  const track = layouts.bike.toReversed().map(last_position => ({wheel_set_id: 'track', last_position, preferred_position: 'spare'}));
  const car = id => layouts.car.map(preferred_position => ({wheel_set_id: id, preferred_position}));
  const away = car('away');
  away[0].elsewhere = true;
  assert.deepEqual(positions(road), layouts.bike);
  assert.deepEqual(positions([...road, ...track, ...away, ...car('loan')]), layouts.bike);
  assert.deepEqual(positions([...road, ...car('track')]), []);
  assert.deepEqual(positions([road[0], road[0]]), []);
  assert.deepEqual(positions([road[0], {wheel_set_id: 'road'}]), []);
  assert.deepEqual(positions([]), []);
});

test('a spare, a split set and a wheel elsewhere never become a complete stored set', () => {
  const road = {wheel_set_id: 'road', set_name: 'Road'};
  const front = {...road, position: 'front'};
  const rear = {...road, position: 'rear'};
  const rain = {wheel_set_id: 'rain', set_name: 'Rain'};
  const away = {wheel_set_id: 'other', elsewhere: true};
  const empty = {wheel_set_id: 'empty', set_name: 'New', empty: true};
  const sets = [rain, empty, road];
  const full = equipmentGroups({wheels: [front, rear, rain, away], sets});
  assert.equal(full.name, 'Road');
  assert.equal(full.installed, full.inventory[0]);
  assert.deepEqual(full.inventory.map(set => set.wheels), [[front, rear], [rain], [], [away]]);
  assert.equal(full.inventory[2].owned, true);
  assert.ok(!full.inventory[3].owned);
  const spare = {position: 'rear'};
  const mixed = equipmentGroups({wheels: [front, road, spare, rain], sets});
  assert.equal(mixed.name, 'Mixed fitment');
  assert.deepEqual(mixed.fitted, [front, spare]);
  assert.equal(mixed.installed, null);
  assert.deepEqual(mixed.inventory[2].wheels, [front, road]);
  const partial = equipmentGroups({wheels: [front, road], sets});
  assert.equal(partial.installed, null);
  assert.deepEqual(equipmentGroups({sets: [], wheels: []}).inventory, []);
});

test('a vehicle can swap to a complete, mounted set in storage or install it on an empty vehicle', () => {
  const sets = ['Road', 'Track', 'Winter', 'Bare', 'Split', 'Empty', 'Car'].map(wheel_set_id => ({wheel_set_id}));
  const pair = id => layouts.bike.map((position, i) => ({
    wheel_set_id: id, tire_mounting_id: id + i, preferred_position: position
  }));
  const stored = [...pair('Track'), ...pair('Winter'), ...pair('Bare'), ...pair('Split'), ...pair('Loan'),
    ...layouts.car.map((preferred_position, i) => ({wheel_set_id: 'Car', preferred_position, tire_mounting_id: 'car' + i}))];
  delete stored.find(w => w.wheel_set_id === 'Bare').tire_mounting_id;
  stored.find(w => w.wheel_set_id === 'Split').elsewhere = true;
  const choices = wheels => equipmentGroups({sets, wheels}).candidates.map(s => s.wheel_set_id);
  const fitted = pair('Road').map(w => ({...w, position: w.preferred_position}));
  assert.deepEqual(choices([...fitted, ...stored]), ['Track', 'Winter']);
  assert.deepEqual(choices(stored), ['Track', 'Winter', 'Car']);
  assert.deepEqual(choices(fitted), []);
});

test('inventory groups axle, wheel dimensions and tire markings independently of wear', () => {
  const wheel = {diameter_in: 18, width_in: 9.5, offset_mm: 0};
  assert.equal(rimSize(wheel), '18 × 9.5 in · ET 0');
  assert.equal(rimSize({width_in: 8, offset_mm: -10}), '8 in wide · ET -10');
  assert.equal(rimSize({diameter_in: 16, wheel_size: '16J'}), '16 in diameter · 16J');
  assert.equal(rimSize({offset_mm: 35}), 'ET +35');
  const wheels = layouts.dually.toReversed().map((preferred_position, i) =>
    ({...wheel, preferred_position, tire_id: i + 1, tire_name: 'Truck', known_miles: i}));
  const rows = () => axleRows(wheels).map(({end, members}) => [end, members.length]);
  assert.deepEqual(rows(), [['front', 2], ['rear', 4]]);
  wheels[0].tire_size = '245/75R18';
  wheels[1].offset_mm = 5;
  assert.deepEqual(rows(), [['front', 2], ['rear', 1], ['rear', 1], ['rear', 2]]);
  wheels[0].last_position = 'left_front';
  wheels[0].position = 'sidecar';
  assert.deepEqual(rows().at(-1), [undefined, 1]);
});

test('mileage preserves zero, partial totals and the range across tires', () => {
  const old = {known_miles: 1200, known_km: 1931.2128};
  const fresh = {known_miles: 0};
  assert.equal(tireMileage([old, old], 'mi'), '1,200 mi per tire');
  assert.equal(tireMileage([old, fresh], 'mi'), '0–1,200 mi per tire');
  assert.equal(tireMileage([fresh], 'mi'), '0 mi on tire');
  assert.equal(tireMileage([{}, old], 'mi'), '1,200 mi recorded per tire · partial · 1 tire unknown');
  assert.equal(tireMileage([{...old, incomplete: true}], 'km'), '1,931.2128 km recorded on tire · partial');
  assert.equal(tireMileage([{}], 'mi'), 'Mileage unknown');
});

test('rim mileage follows physical wheels through changes without multiplying by count', () => {
  const rim = {wheel_known_miles: 400, known_miles: 12, incomplete: true};
  assert.equal(wheelMileage(Array(6).fill(rim), 'mi'), '400 mi per wheel');
  assert.equal(wheelMileage([rim, {wheel_known_miles: 0}], 'mi'), '0–400 mi per wheel');
  assert.equal(wheelMileage([rim, {}], 'mi'), '400 mi recorded per wheel · partial · 1 wheel unknown');
  assert.equal(wheelMileage([{...rim, wheel_incomplete: true}], 'mi'), '400 mi recorded on wheel · partial');
  assert.equal(wheelMileage([{known_miles: 55}], 'mi'), 'Wheel mileage unknown');
});
