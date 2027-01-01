import {directory, measurementData, readingResult} from './activity.js';
import {calendar, meter, quantity} from './format.js';
import {vehiclePath, wheelsLamp} from './indicators.js';
import {attachment, fileThumbnails} from './media.js';
import {pagedList} from './records.js';
import {$, element, read, sectionLoader} from './shell.js';
import {axle, axleRows, equipmentGroups, label, layoutOf, rimSize, tireMileage, tireModel, wheelMileage} from './wheel-layout.js';

const join = (...parts) => parts.filter(Boolean).join(' · ');
const tire = w => join(tireModel(w), w.tire_size) || 'No tire recorded';

function tireSummary(fitted, unit) {
  const summary = element('div', null, 'tire-summary');
  const layout = layoutOf(fitted.map(w => w.position));
  if (layout) summary.append($('#wheel-diagrams').content.querySelector('.' + layout).cloneNode(true));
  const tires = element('div', null, 'wheel-tires');
  function line(parent, title, members) {
    const entry = element('div', null, 'tire-entry');
    const heading = element('div', null, 'row');
    heading.append(element('strong', title));
    if (members[0].tire_id) heading.append(element('strong', tireMileage(members, unit)));
    entry.append(heading, element('small', tire(members[0])));
    parent.append(entry);
  }
  if (layout) {
    for (const end of ['front', 'rear']) {
      const group = element('div', null, end);
      const members = fitted.filter(w => axle(w.position) === end);
      if (members.every(w => tire(w) === tire(members[0]))) {
        const title = end === 'front' ? 'Front' : 'Rear';
        line(group, title + (members.length === 1 ? ' tire' : ' tires'), members);
      } else {
        for (const w of members) line(group, label(w.position), [w]);
      }
      tires.append(group);
    }
  } else {
    for (const w of fitted) line(tires, label(w.position), [w]);
  }
  summary.append(tires);
  return summary;
}

function installation(w) {
  return join('Installed ' + calendar(w.fitted_since), meter({reading: w.fitted_reading, unit: w.fitted_unit}));
}

async function observations(id, sets) {
  if (!sets.length) return [];
  const metrics = await directory('metrics');
  return sets.map(set => {
    const row = element('div');
    row.append(element('small', calendar(set.observed_on)));
    for (const reading of set.readings) {
      if (reading.tire_id !== id) continue;
      row.append(element('p', join(metrics.get(reading.metric_id) || 'Reading', readingResult(reading))));
    }
    return row;
  });
}

function evidenceList(box, title, options) {
  const list = element('div', null, 'list');
  const status = element('p');
  status.setAttribute('role', 'status');
  const more = element('button', 'Older ' + title);
  more.hidden = true;
  box.append(list, status, more);
  pagedList({list, status, more, label: 'tire ' + title, ...options})();
}

function evidence(id) {
  const box = element('details', null, 'stack');
  box.append(element('summary', 'Tire measurements and files', 'disclosure'));
  box.ontoggle = () => {
    if (!box.open) return;
    box.ontoggle = null;
    evidenceList(box, 'measurements', {empty: 'No measurements recorded.',
      fetchPage: async offset => ({data: await measurementData('tires/' + id + '/measurement-sets?offset=' + offset)}),
      rows: data => observations(id, data.measurement_sets)});
    evidenceList(box, 'files', {empty: 'No files attached.',
      fetchPage: offset => read('tires/' + id + '/media-attachments?offset=' + offset),
      rows: data => data.attachments.map(attachment), ...fileThumbnails});
  };
  return box;
}

function individual(details, wheels, unit) {
  for (const w of wheels) {
    const row = element('div', null, 'wheel-detail');
    const rim = element('div');
    const position = label(w.position) || (w.elsewhere ? 'On another vehicle' :
      w.last_position ? 'Previously ' + label(w.last_position) : 'In storage');
    rim.append(element('strong', position), element('small', join(w.wheel_name, rimSize(w), w.serial_number)),
      element('small', wheelMileage([w], unit)));
    if (w.fitted_since) rim.append(element('small', installation(w)));
    const rubber = element('div');
    rubber.append(element('strong', tire(w)));
    if (w.tin) rubber.append(element('small', 'TIN ' + w.tin));
    if (w.mounted_on) rubber.append(element('small', 'Mounted ' + calendar(w.mounted_on)));
    if (w.tire_id && w.installed_change_id !== w.fitted_change_id) {
      rubber.append(element('small', join('Current position since ' + calendar(w.installed_on), meter(w))));
    }
    if (w.tire_id) rubber.append(evidence(w.tire_id));
    row.append(rim, rubber, element('span', w.tire_id ? tireMileage([w], unit) : ''));
    details.append(row);
  }
}

function fittedSince(fitted) {
  const first = fitted[0];
  if (first.fitted_change_id && fitted.every(w => w.fitted_change_id === first.fitted_change_id)) {
    return installation(first);
  }
  const days = [...new Set(fitted.map(w => w.fitted_since).filter(Boolean))].sort();
  const dates = days.length > 1 ? calendar(days[0]) + ' – ' + calendar(days.at(-1)) : calendar(days[0]);
  return join('Installed at different times', dates);
}

function current({name, installed, fitted, candidates}, vehicle, unit, edit, vehicleDetails) {
  const box = element('section', null, 'wheel-current');
  const summary = element('div', null, 'wheel-summary');
  const spec = element('div', null, 'wheel-spec');
  if (!vehicleDetails) spec.append(element('h3', 'On ' + vehicle.display_name));
  if (fitted.length) {
    spec.append(element('strong', name));
    if (installed?.description) spec.append(element('p', installed.description));
    spec.append(element('small', fittedSince(fitted)));
    summary.append(spec, tireSummary(fitted, unit));
  } else {
    spec.append(element('p', 'No current wheel installations recorded.', 'muted'));
    summary.append(spec);
  }
  if (edit && candidates.length) {
    const button = edit('install', fitted.length ? 'Swap wheels' : 'Install wheels', [], 'primary');
    if (fitted.length) button.prepend($('#wheel-swap').content.cloneNode(true));
    spec.append(button);
  }
  box.append(summary);

  // The details view omits inventory. A mixed fitment also has no single
  // set row where we can show all of the vehicle's fitted positions.
  if (fitted.length && (vehicleDetails || !installed)) {
    const details = element('details', null, 'wheel-details');
    details.open = !installed;
    details.append(element('summary', 'Individual wheels and tires (' + quantity(fitted.length) + ')', 'disclosure'));
    if (edit) {
      const actions = element('div', null, 'actions');
      actions.append(edit('replace', 'Replace tires', fitted), edit('remove', 'Remove without replacement', fitted));
      details.append(actions);
    }
    individual(details, fitted, unit);
    box.append(details);
  }
  return box;
}

function specifications(row, wheels, unit) {
  const rims = element('td', null, 'set-wheels');
  const tires = element('td', null, 'set-tires');
  row.append(rims, tires);
  if (!wheels.length) {
    rims.textContent = tires.textContent = '—';
    return;
  }
  rims.append(element('strong', wheelMileage(wheels, unit)));
  const rows = axleRows(wheels);
  const model = w => w.tire_id ? tireModel(w) : 'No tires recorded';
  const common = wheels.every(w => model(w) === model(wheels[0]));
  if (common) tires.append(element('strong', model(wheels[0])));
  for (const {end, members} of rows) {
    const w = members[0];
    const title = end === 'front' ? 'Front' : end === 'rear' ? 'Rear' : 'Unspecified';
    const rim = element('div');
    rim.append(element('span', title + ' × ' + quantity(members.length) + ' · ', 'axle-label'), rimSize(w) || 'Size unknown');
    rims.append(rim);
    if (common && !w.tire_id) continue;
    const line = element('div', null, 'tire-line');
    const spec = element('span');
    const size = w.tire_id ? w.tire_size || 'Size unknown' : '';
    spec.append(element('span', title + ' ', 'axle-label'), common ? size : join(model(w), size));
    line.append(spec);
    if (w.tire_id) line.append(element('span', tireMileage(members, unit)));
    tires.append(line);
  }
}

function setDetails(row, set, unit, controls) {
  const toggle = element('button', set.set_name, 'set-toggle disclosure');
  toggle.setAttribute('aria-label', set.set_name + ', set details');
  toggle.setAttribute('aria-expanded', 'false');
  let extra;
  toggle.onclick = () => {
    if (extra) {
      fileThumbnails.clear(extra);
      extra.remove();
      extra = null;
    } else {
      extra = element('tr', null, 'wheel-members');
      const cell = extra.insertCell();
      cell.colSpan = row.cells.length;
      const details = element('div', null, 'wheel-details');
      const heading = element('div', null, 'set-heading');
      heading.append(element('strong', set.wheels.length ? 'Individual wheels and tires' : 'Set details'));
      if (controls.childElementCount) heading.append(controls);
      details.append(heading);
      if (set.acquired_on) details.append(element('small', 'Acquired ' + calendar(set.acquired_on)));
      if (set.notes) details.append(element('p', set.notes, 'entry'));
      individual(details, set.wheels, unit);
      cell.append(details);
      row.after(extra);
    }
    toggle.setAttribute('aria-expanded', String(!!extra));
  };
  return toggle;
}

function setActions(row, set, current, fitted, id, edit, controls) {
  const {wheels, set_name: name} = set;
  const cell = element('td', null, 'set-actions');
  row.append(cell);
  const actions = element('div', null, 'actions');
  if (current) {
    actions.append(edit('replace', 'Replace tires', fitted));
    controls.append(edit('remove', 'Remove without replacement', fitted));
  } else if (set.owned && set.stored) {
    const mounted = wheels.filter(w => w.tire_mounting_id);
    const bare = wheels.filter(w => !w.tire_mounting_id);
    if (bare.length) actions.append(edit('mount', 'Mount tires', bare));
    if (mounted.length) {
      actions.append(edit('replace', 'Replace tires', mounted));
      controls.append(edit('dismount', 'Dismount tires', mounted));
    }
    if (fitted.length && wheels.length !== fitted.length) {
      cell.append(element('small', 'Wheel count differs from the current fitment.'));
    }
  } else if (set.owned && set.empty) {
    actions.append(edit('create', 'Set up ' + name, [], null, set));
  }
  for (const button of [...actions.children, ...controls.children]) {
    button.setAttribute('aria-label', button.textContent + ' · ' + name);
  }
  if (actions.childElementCount) cell.append(actions);
  if (set.owned) {
    const link = element('a', 'Edit set', 'edit-wheel-set');
    link.href = '/app/vehicle/' + id + '/wheel-sets/' + set.wheel_set_id + '/edit';
    link.setAttribute('aria-label', 'Edit set · ' + name);
    controls.prepend(link);
  }
}

function setRow(set, {installed, fitted}, id, unit, edit) {
  const current = set === installed;
  const row = element('tr', null, 'wheel-set' + (current ? ' installed-set' : set.stored ? ' stored-set' : ''));
  row.dataset.setId = set.wheel_set_id;
  const title = element('th');
  title.scope = 'row';
  const state = current ? 'Installed' : set.stored ? 'In storage' : set.wheels.length ?
    (set.wheels.some(w => w.elsewhere) ? 'In use elsewhere' : 'Partly fitted') : set.empty ? 'Layout unknown' : 'No active wheels';
  row.append(title);
  specifications(row, set.wheels, unit);
  const controls = element('div', null, 'actions');
  if (edit) setActions(row, set, current, fitted, id, edit, controls);
  title.append(set.wheels.length || controls.childElementCount ? setDetails(row, set, unit, controls) :
    element('strong', set.set_name));
  if (set.description) title.append(element('small', set.description));
  title.append(element('small', state, 'set-state'));
  return row;
}

function inventoryTable(equipment, id, unit, edit) {
  const table = element('table', null, 'wheel-inventory');
  table.append(element('caption', 'Wheel sets', 'sr-only'));
  const head = table.createTHead().insertRow();
  const columns = ['Set', 'Wheels', 'Mounted tires'];
  if (edit) columns.push('Actions');
  for (const column of columns) {
    const th = element('th');
    th.scope = 'col';
    if (column === 'Actions') th.append(element('span', column, 'sr-only'));
    else th.textContent = column;
    head.append(th);
  }
  const body = table.createTBody();
  for (const set of equipment.inventory) body.append(setRow(set, equipment, id, unit, edit));
  return table;
}

// Both views show the current installation. Only Wheels manages sets.
export function fitment(container, vehicle, unit, vehicleDetails, editor) {
  const id = vehicle.id;
  const path = 'vehicles/' + id + '/wheel-equipment';
  const section = element('div', null, 'stack fitment');
  section.tabIndex = -1;
  const status = element('p');
  status.setAttribute('role', 'status');
  container.append(status, section);
  sectionLoader(status, 'wheels and tires', () => read(path), ({data, version}) => {
    const equipment = equipmentGroups(data);
    const {name, fitted, installed, inventory, candidates} = equipment;
    function action(operation, title, wheels, style, emptySet) {
      const button = element('button', title, style);
      button.dataset.operation = emptySet ? 'setup' : operation;
      button.setAttribute('aria-haspopup', 'dialog');
      button.onclick = () => editor({operation, title, wheels, fitted, installed, name, candidates, path, version, emptySet});
      return button;
    }
    const edit = !vehicleDetails && editor && action;
    fileThumbnails.clear(section);
    section.replaceChildren();
    if (vehicleDetails) {
      const heading = element('div', null, 'row');
      const link = element('a', wheelsLamp.heading);
      link.href = vehiclePath(id, wheelsLamp.slug);
      heading.append(element('h3', 'Currently fitted'), link);
      section.append(heading);
    }
    // The vehicle's first set can exist before we know any of its rims.
    // Complete that record in place, even if it has already been renamed.
    if (edit && !data.wheels.length && (!inventory.length || inventory.length === 1 && inventory[0].empty)) {
      const first = inventory[0];
      const intro = element('section', null, 'set-heading');
      const text = element('div');
      text.append(element('h3', first?.set_name || 'First wheel set'));
      if (first?.description) text.append(element('p', first.description));
      text.append(element('small', 'Name the set, choose a layout and record any mounted tires.'));
      intro.append(text, edit('create', 'Set up wheels', [], 'primary', first));
      section.append(intro);
      return section;
    }
    section.append(current(equipment, vehicle, unit, edit, vehicleDetails));
    if (vehicleDetails) return section;
    const sets = element('section', null, 'stack wheel-sets');
    const heading = element('div', null, 'set-heading');
    heading.append(element('h3', 'Wheel sets'));
    if (edit) {
      const add = edit('create', 'Add wheel set', []);
      add.prepend($('#wheel-add').content.cloneNode(true));
      heading.append(add);
    }
    sets.append(heading, inventory.length ? inventoryTable(equipment, id, unit, edit) :
      element('p', 'No wheel sets recorded.', 'muted'));
    section.append(sets);
    return section;
  })();
}
