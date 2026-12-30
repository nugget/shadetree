import {directory, measurementData, readingResult} from './activity.js';
import {calendar, count, meter, quantity} from './format.js';
import {attachment, fileThumbnails} from './media.js';
import {pagedList} from './records.js';
import {element, read, sectionLoader} from './shell.js';
import {axle, axleRows, equipmentGroups, label, layoutOf, rimSize, tireMileage, tireModel, wheelMileage} from './wheel-layout.js';

const join = (...parts) => parts.filter(Boolean).join(' · ');
const tire = w => join(tireModel(w), w.tire_size) || 'No tire recorded';

function groups(items, describe) {
  const counts = new Map();
  for (const item of items) {
    const name = describe(item);
    if (!counts.has(name)) counts.set(name, []);
    counts.get(name).push(axle(item.position));
  }
  return Array.from(counts, ([name, ends]) => {
    const end = ends[0] && ends.every(value => value === ends[0]) && counts.size > 1 ? ends[0] : '';
    return join((items.length > 1 ? quantity(ends.length) + ' × ' : '') + name, end);
  });
}

function diagram(fitted) {
  const layout = layoutOf(fitted.map(w => w.position));
  return layout && document.querySelector('#wheel-diagrams').content.querySelector('.' + layout).cloneNode(true);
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

function current({name, installed, fitted}, unit, edit, configuration) {
  const box = element('section', null, configuration ? 'wheel-current' : 'panel wheel-current');
  if (!configuration) box.append(element('h3', 'On the vehicle'));
  const summary = element('div', null, 'wheel-summary');
  const spec = element('div', null, 'wheel-spec');
  const sketch = diagram(fitted);
  if (sketch) spec.append(sketch);
  const description = element('div');
  description.append(element('small', 'Wheel set'), element('strong', name));
  if (installed?.description) description.append(element('p', installed.description));
  const first = fitted[0];
  if (first.fitted_change_id && fitted.every(w => w.fitted_change_id === first.fitted_change_id)) {
    description.append(element('small', installation(first)));
  } else {
    const days = [...new Set(fitted.map(w => w.fitted_since).filter(Boolean))].sort();
    const dates = days.length > 1 ? calendar(days[0]) + ' – ' + calendar(days.at(-1)) : calendar(days[0]);
    description.append(element('small', join('Installed at different times', dates)));
  }
  spec.append(description);

  const info = element('div', null, 'wheel-tires');
  info.append(element('small', 'Tire mileage'), element('strong', tireMileage(fitted, unit)));
  for (const item of groups(fitted, tire)) info.append(element('div', item));
  if (edit) {
    const actions = element('div', null, 'actions');
    actions.append(edit('replace', 'Replace tires', fitted), edit('remove', 'Remove wheels', fitted));
    info.append(actions);
  }
  summary.append(spec, info);
  const details = element('details', null, 'wheel-details');
  details.open = !installed;
  details.append(element('summary', 'Individual wheels and tires (' + quantity(fitted.length) + ')', 'disclosure'));
  individual(details, fitted, unit);
  box.append(summary, details);
  return box;
}

// Keep matching values common to the whole set. Label differences by
// axle so a wrapped line never makes a rear size look like a front size.
function breakdown(cell, rows, describe) {
  const values = rows.map(describe);
  if (values.every(value => value === values[0])) {
    cell.append(element('div', values[0]));
    return;
  }
  for (const [i, row] of rows.entries()) {
    const line = element('div');
    line.append(element('span', row.label + ' ', 'axle-label'), values[i]);
    cell.append(line);
  }
}

function specifications(row, wheels, unit) {
  const rims = element('td', null, 'set-wheels');
  const tires = element('td', null, 'set-tires');
  const mileage = element('td', null, 'set-mileage');
  row.append(rims, tires, mileage);
  if (!wheels.length) {
    for (const cell of [rims, tires, mileage]) cell.textContent = '—';
    return;
  }

  const rows = axleRows(wheels).map(({end, members}) => {
    const w = members[0];
    return {
      label: end === 'front' ? 'Front' : end === 'rear' ? 'Rear' : 'Unspecified',
      count: members.length, rim: rimSize(w) || 'Size unknown',
      model: w.tire_id ? tireModel(w) : 'No tires recorded',
      size: w.tire_id ? w.tire_size || 'Size unknown' : '',
      distance: w.tire_id ? tireMileage(members, unit) : '—'
    };
  });
  rims.append(element('strong', count(wheels.length, 'wheel')));
  for (const item of rows) {
    const line = element('div');
    line.append(element('span', item.label + ' × ' + quantity(item.count) + ' ', 'axle-label'), item.rim);
    rims.append(line);
  }
  const mounted = wheels.some(w => w.tire_id);
  if (rows.every(item => item.model === rows[0].model)) {
    tires.append(element('strong', rows[0].model));
    if (mounted) breakdown(tires, rows, item => item.size);
  } else {
    breakdown(tires, rows, item => join(item.model, item.size));
  }
  mileage.append(element('strong', wheelMileage(wheels, unit)));
  if (mounted) breakdown(mileage, rows, item => item.distance);
}

function setDetails(row, set, unit, dismount) {
  const toggle = element('button', set.set_name, 'set-toggle disclosure');
  toggle.setAttribute('aria-label', set.set_name + ', individual wheels and tires');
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
      heading.append(element('strong', 'Individual wheels and tires'));
      if (dismount) heading.append(dismount);
      details.append(heading);
      individual(details, set.wheels, unit);
      cell.append(details);
      row.after(extra);
    }
    toggle.setAttribute('aria-expanded', String(!!extra));
  };
  return toggle;
}

function setActions(row, set, id, stored, fitted, edit) {
  const {wheels, set_name: name} = set;
  const cell = element('td', null, 'set-actions');
  row.append(cell);
  if (!set.owned) return;
  const actions = element('div', null, 'actions');
  let dismount;
  if (set.empty) actions.append(edit('create', 'Set up ' + name, [], 'primary', set));
  if (stored) {
    const mounted = wheels.filter(w => w.tire_mounting_id);
    const bare = wheels.filter(w => !w.tire_mounting_id);
    if (bare.length) actions.append(edit('mount', 'Mount tires', bare));
    else if (!fitted.length || wheels.length === fitted.length) {
      actions.append(edit('install', 'Install', wheels, 'primary'));
    } else cell.append(element('small', 'Wheel count differs from the current fitment.'));
    if (mounted.length) {
      actions.append(edit('replace', 'Replace tires', mounted));
      dismount = edit('dismount', 'Dismount tires', mounted);
    }
    for (const button of actions.children) button.setAttribute('aria-label', button.textContent + ' · ' + name);
  }
  const link = element('a', 'Edit', 'edit-wheel-set');
  link.href = '/app/vehicle/' + id + '/wheel-sets/' + set.wheel_set_id + '/edit';
  link.setAttribute('aria-label', 'Edit ' + name);
  actions.append(link);
  cell.append(actions);
  return dismount;
}

function setRow(set, {installed, fitted}, id, unit, edit) {
  const {wheels, set_name: name} = set;
  const current = set === installed;
  const busy = wheels.some(w => w.position || w.elsewhere);
  const stored = wheels.length && !busy;
  const row = element('tr', null, 'wheel-set' + (current ? ' installed-set' : stored ? ' stored-set' : ''));
  const title = element('th');
  title.scope = 'row';
  const state = current ? 'Installed' : stored ? 'In storage' : busy ?
    (wheels.some(w => w.elsewhere) ? 'In use elsewhere' : 'Partly fitted') : set.empty ? 'Layout unknown' : 'No active wheels';
  row.append(title);
  specifications(row, wheels, unit);

  const dismount = edit && setActions(row, set, id, stored, fitted, edit);
  title.append(!current && wheels.length ? setDetails(row, set, unit, dismount) : element('strong', name));
  if (set.description) title.append(element('div', set.description));
  title.append(element('small', state, 'set-state'));
  return row;
}

function inventoryTable(equipment, id, unit, edit) {
  const table = element('table', null, 'wheel-inventory');
  table.append(element('caption', 'Wheel sets', 'sr-only'));
  const head = table.createTHead().insertRow();
  const columns = ['Set', 'Wheels', 'Tires', 'Mileage'];
  if (edit) columns.push('Actions');
  for (const column of columns) {
    const th = element('th', column);
    th.scope = 'col';
    head.append(th);
  }
  const body = table.createTBody();
  for (const set of equipment.inventory) {
    const row = setRow(set, equipment, id, unit, edit);
    for (let i = 1; i <= 3; i++) {
      const label = element('span', columns[i], 'mobile-label');
      label.setAttribute('aria-hidden', 'true');
      row.cells[i].prepend(label);
    }
    body.append(row);
  }
  return table;
}

// Configuration shares the current installation. Only Wheels manages sets.
export function fitment(container, id, unit, configuration, editor) {
  const path = 'vehicles/' + id + '/wheel-equipment';
  const section = element('div', null, 'stack fitment');
  section.tabIndex = -1;
  const status = element('p');
  status.setAttribute('role', 'status');
  container.append(status, section);
  sectionLoader(status, 'wheels and tires', () => read(path), ({data, version}) => {
    const equipment = equipmentGroups(data);
    const {name, fitted, inventory} = equipment;
    function action(operation, title, wheels, style, emptySet) {
      const button = element('button', title, style);
      button.dataset.operation = emptySet ? 'setup' : operation;
      button.onclick = () => editor({operation, title, wheels, fitted, name, path, version, unit, emptySet});
      return button;
    }
    const edit = !configuration && editor && action;
    fileThumbnails.clear(section);
    section.replaceChildren();
    if (configuration) {
      const heading = element('div', null, 'row');
      const link = element('a', 'Wheels and Tires');
      link.href = '#lamp=wheels';
      heading.append(element('h3', 'Currently fitted'), link);
      section.append(heading);
    }
    // The vehicle's first set can exist before we know any of its rims.
    // Complete that record in place, even if it has already been renamed.
    if (edit && !data.wheels.length && (!inventory.length || inventory.length === 1 && inventory[0].empty)) {
      const first = inventory[0];
      const intro = element('section', null, 'panel set-heading');
      const text = element('div');
      text.append(element('h3', first?.set_name || 'First wheel set'));
      if (first?.description) text.append(element('p', first.description));
      text.append(element('small', 'Name the set, choose a layout and record any mounted tires.'));
      intro.append(text, edit('create', 'Set up wheels', [], 'primary', first));
      section.append(intro);
      return section;
    }
    if (fitted.length) section.append(current(equipment, unit, edit, configuration));
    else if (configuration) section.append(element('p', 'No current wheel installations recorded.', 'muted'));
    else {
      const empty = element('section', null, 'panel stack');
      empty.append(element('h3', 'On the vehicle'), element('p', 'No current wheel installations recorded.', 'muted'));
      section.append(empty);
    }
    if (configuration) return section;
    const sets = element('section', null, 'panel stack wheel-sets');
    const heading = element('div', null, 'row');
    heading.append(element('h3', 'Wheel sets'));
    if (edit) heading.append(edit('create', 'Add wheel set', []));
    sets.append(heading, inventory.length ? inventoryTable(equipment, id, unit, edit) :
      element('p', 'No wheel sets recorded.', 'muted'));
    section.append(sets);
    return section;
  })();
}
