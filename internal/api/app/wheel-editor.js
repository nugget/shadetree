import {distanceUnit, setDistanceUnit} from './distance.js';
import {count} from './format.js';
import {onSave} from './forms.js';
import {$, element, Notice, pageSignal, request, setStatus} from './shell.js';
import {axle, destinations, label, layoutOf, layouts, positionHint, rimSize, tireModel} from './wheel-layout.js';

function field(parent, name, title, options) {
  const input = element(options ? 'select' : 'input');
  input.name = name;
  if (options) {
    for (const [key, text] of Object.entries(options)) input.add(new Option(text, key));
  }
  const row = element('label', title);
  row.append(input);
  parent.append(row);
  return input;
}

function check(parent, name, title) {
  const box = field(parent, name, title);
  box.type = 'checkbox';
  box.parentElement.className = 'actions';
  box.parentElement.prepend(box);
  return box;
}

function show(input, visible) {
  input.disabled = input.parentElement.hidden = !visible;
}

function group(parent, className = 'fields') {
  const wrap = element('div', null, className);
  parent.append(wrap);
  return wrap;
}

function dimensions(parent, prefix) {
  const fields = element('fieldset', null, 'rim-dimensions');
  parent.append(fields);
  const title = element('legend');
  fields.append(title);
  const inputs = {};
  for (const [name, label] of [['diameter_in', 'Diameter (in)'], ['width_in', 'Width (in)'], ['offset_mm', 'Offset / ET (mm)']]) {
    const input = field(fields, prefix + name, label);
    input.type = 'number';
    input.min = name === 'offset_mm' ? '-9999.9999' : '0.0001';
    input.max = '9999.9999';
    input.step = '0.0001';
    inputs[name] = input;
  }
  return {
    update(label) {
      fields.hidden = !label;
      title.textContent = label;
      for (const input of Object.values(inputs)) input.disabled = !label;
    },
    values() {
      const values = {};
      for (const [key, input] of Object.entries(inputs)) {
        if (input.value) values[key] = input.valueAsNumber;
      }
      return values;
    }
  };
}

function newSet(parent, fitted, emptySet) {
  const fields = group(parent);
  const name = field(fields, 'set_name', 'Set name');
  name.required = true;
  name.pattern = '.*\\S.*';
  if (emptySet) name.value = emptySet.set_name;
  name.placeholder = 'Street, winter, track…';
  const description = field(fields, 'set_description', 'Description (optional)');
  description.placeholder = 'Orange OEM';
  const acquired = field(fields, 'acquired_on', 'Acquired on (optional)');
  acquired.type = 'date';
  // Setup only fills gaps in the existing set. Use Edit to change or
  // clear a recorded value, which the create operation cannot do.
  if (emptySet?.description) show(description, false);
  if (emptySet?.acquired_on) show(acquired, false);
  const location = !fitted.length && field(fields, 'location', 'Location', {installed: 'On the vehicle', stored: 'In storage'});
  const layout = field(fields, 'layout', 'Wheel layout', {
    car: '4 · Car', dually: '6 · Dual rear wheels', bike: '2 · Motorcycle', custom: 'Custom positions'
  });
  const custom = field(fields, 'positions', 'Positions, separated by commas');
  custom.placeholder = 'left_front, right_front, left_rear, right_rear';
  custom.required = true;
  if (fitted.length) {
    const current = fitted.map(w => w.position);
    layout.value = layoutOf(current) || 'custom';
    custom.value = current.join(', ');
  }
  const storageHint = element('small', 'This set goes into storage. You can change the positions when you install it.');
  parent.append(storageHint);
  const separate = check(parent, 'staggered', 'Different front and rear wheel sizes');
  const size = dimensions(parent, '');
  const rear = dimensions(parent, 'rear_');
  const installed = () => location && location.value === 'installed';
  return {
    installed,
    update() {
      storageHint.hidden = installed();
      show(custom, layout.value === 'custom');
      size.update(separate.checked ? 'Front wheels (optional)' : 'Wheel size (optional)');
      rear.update(separate.checked ? 'Rear wheels (optional)' : '');
    },
    rows() {
      const positions = layouts[layout.value] || custom.value.split(',').map(s => s.trim().toLowerCase().replaceAll(' ', '_'));
      if (positions.some(p => !/^[a-z][a-z0-9_]*$/.test(p)) || new Set(positions).size !== positions.length) {
        throw new Notice('Enter distinct positions using letters, digits and underscores, starting with a letter.');
      }
      if (separate.checked && positions.some(p => !axle(p))) throw new Notice('Include front or rear in each position for different sizes.');
      return positions.map((position, i) => ({position, wheel_name: name.value.trim() + ' ' + (i + 1),
        ...(separate.checked && axle(position) === 'rear' ? rear : size).values()}));
    },
    apply(value) {
      value.set_name = name.value.trim();
      if (description.value.trim()) value.set_description = description.value.trim();
      if (acquired.value) value.acquired_on = acquired.value;
    }
  };
}

function positionFields(parent, wheels, fitted, review) {
  const {positions, reuse} = destinations(wheels, fitted);
  // A count-based suggestion needs review. A matching saved layout is
  // usable even before the set has an installation history.
  const known = wheels.every((w, i) => positions[i] && positions[i] === positionHint(w));
  const box = element('details');
  box.open = review || !known;
  const title = box.open ? 'Check wheel positions' : reuse ? 'Use last positions' : 'Use saved positions';
  box.append(element('summary', title, 'disclosure'));
  parent.append(box);
  const fields = group(box);
  const choices = fitted.length ? Object.fromEntries(positions.map(p => [p, label(p)])) : null;
  const inputs = wheels.map((w, i) => {
    const input = field(fields, 'position_' + i, [w.wheel_name, rimSize(w), w.tire_size].filter(Boolean).join(' · '), choices);
    input.value = positions[i];
    input.required = true;
    input.oninvalid = () => { box.open = true; };
    return input;
  });
  return () => {
    const order = inputs.map(input => input.value.trim().toLowerCase().replaceAll(' ', '_'));
    if (new Set(order).size !== order.length) {
      box.open = true;
      throw new Notice('Choose a different position for each wheel.');
    }
    return wheels.map((w, i) => ({wheel_id: w.wheel_id, position: order[i]}));
  };
}

function setDescription(set) {
  const models = new Set(set.wheels.filter(w => w.tire_id).map(tireModel));
  return [set.description, ...models].filter(Boolean).join(' · ');
}

function installFields(parent, {candidates, fitted, installed, name}) {
  const sets = group(parent);
  const incoming = element('div');
  sets.append(incoming);
  let picker;
  if (candidates.length > 1) {
    const choices = Object.fromEntries(candidates.map(set => [set.wheel_set_id, set.set_name]));
    picker = field(incoming, 'wheel_set_id', 'Onto the vehicle', choices);
  } else {
    incoming.append(element('small', 'Onto the vehicle'), element('strong', candidates[0].set_name));
  }
  const description = element('small');
  incoming.append(description);
  if (fitted.length) {
    const outgoing = element('div');
    outgoing.append(element('small', 'Into storage'), element('strong', name));
    outgoing.append(element('small', installed ? setDescription(installed) :
      [...new Set(fitted.map(w => w.set_name || w.wheel_name))].join(' · ')));
    sets.append(outgoing);
    parent.append(element('p', installed ? 'Both sets keep their tires.' : 'Each tire stays on its wheel.'));
  }

  // Rebuild just the incoming wheels, keeping the shared date and meter.
  const layout = element('div');
  parent.append(layout);
  const mixed = new Set(fitted.map(w => w.wheel_set_id)).size > 1;
  const confirm = mixed && check(parent, 'mixed', 'Replace every position in this mixed fitment');
  if (confirm) confirm.required = true;
  let items;
  function choose() {
    const set = picker ? candidates.find(s => s.wheel_set_id === picker.value) : candidates[0];
    description.textContent = setDescription(set);
    layout.replaceChildren();
    items = positionFields(layout, set.wheels, fitted, fitted.length > 0 && !installed);
    if (confirm) confirm.checked = false;
  }
  if (picker) picker.onchange = choose;
  choose();
  return () => items();
}

function tireFields(parent, operation, wheels) {
  const create = operation === 'create';
  const replace = operation === 'replace';
  const options = {same: 'Same all around', split: 'Different front and rear'};
  const mode = field(parent, 'tires', 'Tires', create ? {none: 'No tires recorded', ...options} : options);
  const ends = wheels.map(w => axle(positionHint(w)));
  const groupByEnd = replace && ends.every(Boolean) && new Set(ends).size === 2;
  const scope = groupByEnd && field(parent, 'scope', 'Replace', {all: 'All tires', front: 'Front only', rear: 'Rear only'});
  const fields = group(parent);
  const name = field(fields, 'tire_name', 'Tire name or model');
  name.required = true;
  const size = field(fields, 'tire_size', 'Tire size (optional)');
  const rear = field(fields, 'rear_tire_size', 'Rear tire size (optional)');
  // Suggest a size only when all tires covered by the field agree.
  if (replace) {
    const sizes = end => new Set(wheels.filter((_, i) => !end || ends[i] === end).map(w => w.tire_size));
    const common = values => values.size === 1 ? [...values][0] || '' : '';
    if (groupByEnd && sizes().size > 1) {
      mode.value = 'split';
      size.value = common(sizes('front'));
      rear.value = common(sizes('rear'));
    } else size.value = common(sizes());
  }
  // Stored rims may have never been on this vehicle. Let the owner
  // confirm each axle when mounting staggered tires for the first time.
  const confirmEnds = operation === 'mount' || replace && !wheels[0].position && !ends.every(Boolean);
  const mapping = confirmEnds ? wheels.map((w, i) => {
    const end = field(fields, 'end_' + i, [w.wheel_name, rimSize(w)].filter(Boolean).join(' · '),
      {'': 'Choose axle…', front: 'Front', rear: 'Rear'});
    end.required = true;
    end.value = axle(w.last_position || w.preferred_position) || '';
    return end;
  }) : [];
  const mounted = !replace && field(fields, 'mounted_on', 'Mounted on (optional)');
  if (mounted) mounted.type = 'date';
  const split = () => mode.value === 'split';
  return {
    update() {
      const end = scope ? scope.value : 'all';
      show(mode, end === 'all');
      const tires = mode.value !== 'none';
      show(name, tires);
      show(size, tires && (!split() || end !== 'rear'));
      show(rear, split() && end !== 'front');
      size.parentElement.firstChild.textContent = split() ? 'Front tire size (optional)' : 'Tire size (optional)';
      for (const input of mapping) show(input, split());
      if (mounted) show(mounted, tires);
    },
    apply(value) {
      if (mode.value === 'none') return;
      if (mounted?.value) value.mounted_on = mounted.value;
      if (scope && scope.value !== 'all') value.items = value.items.filter(item => axle(item.position) === scope.value);
      value.items.forEach((item, i) => {
        const end = mapping[i]?.value || axle(item.position);
        if (split() && !end) throw new Notice('Include front or rear in each position for different sizes.');
        item.tire_name = name.value.trim();
        item.tire_size = (split() && end === 'rear' ? rear : size).value.trim() || undefined;
      });
    }
  };
}

function operationFields(parent, selection, today, unit) {
  const {operation, wheels, fitted, name, emptySet} = selection;
  const create = operation === 'create';
  const install = operation === 'install';
  const replace = operation === 'replace';
  const remove = operation === 'remove';
  const dismount = operation === 'dismount';
  const target = wheels[0]?.set_name;
  const storedReplacement = replace && !wheels[0].position;
  const description = {
    create: 'Shared specifications apply to every wheel. Individual records keep each tire’s history.',
    remove: 'Remove all fitted wheels. Their tires stay mounted and stop accumulating mileage.',
    replace: storedReplacement ? 'The wheels stay in storage. Tire mileage starts when you install them.' :
      'The wheels stay on the vehicle. Each new tire starts its own mileage history.',
    mount: 'Mount tires on the stored wheels. Mileage starts when they go on the vehicle.',
    dismount: 'Take the tires off the stored wheels. Their mileage and history remain available.'
  };
  if (!install) parent.append(element('p', description[operation]));
  if (!create && !install) {
    const subject = remove || (replace && !storedReplacement) ? name : target;
    const location = replace && (storedReplacement ? 'In storage' : 'On the vehicle');
    parent.append(element('strong', [subject, location, count(wheels.length, 'wheel')].filter(Boolean).join(' · ')));
  }
  const set = create && newSet(parent, fitted, emptySet);
  const installation = install && installFields(parent, selection);
  const tires = (create || replace || operation === 'mount') && tireFields(parent, operation, wheels);
  const retire = (replace || dismount) && check(parent, 'retire', 'Retire the removed tires');
  const checkpoint = group(parent, 'fields wheel-checkpoint');
  const day = field(checkpoint, 'performed_on', dismount ? 'Dismounted on' : create ? 'Installed on' : 'Change date');
  day.type = 'date';
  day.required = true;
  day.value = create ? '' : today;
  const meter = $('#wheel-odometer').content.firstElementChild.cloneNode(true);
  checkpoint.append(meter);
  const reading = meter.form.elements.reading;
  const units = meter.form.elements['wheel-unit'];
  setDistanceUnit(units, unit);
  function update() {
    const onVehicle = install || remove || replace && !storedReplacement || set && set.installed();
    if (set) set.update();
    if (tires) tires.update();
    show(day, onVehicle || dismount || storedReplacement);
    meter.hidden = meter.disabled = !onVehicle;
    checkpoint.hidden = day.disabled;
  }
  parent.onchange = update;
  update();
  return () => {
    const items = create ? set.rows() : install ? installation() :
      wheels.map(w => ({wheel_id: w.wheel_id, position: positionHint(w)}));
    const value = {action: operation, items};
    if (create) set.apply(value);
    if (emptySet) value.wheel_set_id = emptySet.wheel_set_id;
    if (tires) tires.apply(value);
    if (!install && !create) {
      for (const item of value.items) delete item.position;
    }
    if (retire?.checked) value.retire = true;
    if (!day.disabled) value.performed_on = day.value;
    if (!meter.disabled && reading.value) {
      if (!units.value) throw new Notice('Choose mi or km for the odometer.');
      value.reading = reading.valueAsNumber;
      value.unit = units.value;
    }
    return value;
  };
}

// Keep the dialog outside replaceable lamp content. A delayed refresh or
// navigation cannot change the version or receipt of an uncertain save.
export function wheelEditor(vehicle, view, preferences, refresh) {
  const dialog = $('#wheel-editor');
  const form = dialog.querySelector('form');
  const fields = form.querySelector('fieldset');
  const status = form.querySelector('[role=status]');
  const discard = $('#discard-wheel');
  const submit = form.querySelector('.primary');
  let draft, pending;
  $('#cancel-wheel').onclick = () => dialog.close();
  discard.onclick = () => {
    if (!confirm('Discard this retry? A change already saved will remain in the archive.')) return;
    pending = null;
    dialog.close();
    refresh();
  };
  onSave(form, status, async () => {
    pending ??= {method: 'POST', version: draft.version, key: crypto.randomUUID(), value: draft.value()};
    try {
      await request(draft.path, pending);
    } catch (error) {
      if (error instanceof Notice) {
        pending = null;
        fields.disabled = false;
        discard.hidden = true;
        submit.textContent = draft.submitLabel;
        throw error;
      }
      fields.disabled = true;
      discard.hidden = false;
      submit.textContent = 'Retry save';
      throw new Notice('Could not confirm the save. Retry to check the same change or discard this retry.');
    }
    if (pageSignal.aborted) return;
    pending = null;
    dialog.close();
    refresh();
  });
  return selection => {
    if (!pending) {
      fields.replaceChildren();
      fields.disabled = false;
      discard.hidden = true;
      setStatus(status);
      const submitLabel = selection.operation === 'install' ? (selection.fitted.length ? 'Record swap' : 'Install wheels') : 'Save';
      submit.textContent = submitLabel;
      $('#wheel-title').textContent = selection.title;
      const unit = distanceUnit(vehicle, preferences, view);
      draft = {...selection, submitLabel, value: operationFields(fields, selection, view.as_of, unit)};
    }
    dialog.showModal();
  };
}
