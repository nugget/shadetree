import {directory, measurementData, readingResult} from './activity.js';
import {calendar, meter, quantity} from './format.js';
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

function individual(wheels, unit, expanded = false) {
  const details = element('details', null, 'wheel-details');
  details.open = expanded;
  details.append(element('summary', 'Individual wheels and tires (' + quantity(wheels.length) + ')', 'disclosure'));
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
  return details;
}

function current({name, installed, fitted}, unit, edit) {
  const box = element('div', null, 'wheel-current');
  const summary = element('div', null, 'wheel-summary');
  const spec = element('div', null, 'wheel-spec');
  const sketch = diagram(fitted);
  if (sketch) spec.append(sketch);
  const description = element('div');
  description.append(element('small', 'On the vehicle'), element('h3', name));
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
  box.append(summary, individual(fitted, unit, !installed));
  return box;
}

function specifications(set, unit) {
  const table = element('table', null, 'wheel-sizes');
  table.append(element('caption', set.set_name, 'sr-only'));
  const head = table.createTHead().insertRow();
  for (const title of ['Axle', 'Wheel size', 'Tire', 'Tire size', 'Tire mileage']) {
    const th = element('th', title);
    th.scope = 'col';
    head.append(th);
  }
  const body = table.createTBody();
  for (const {end, members} of axleRows(set.wheels)) {
    const w = members[0];
    const row = body.insertRow();
    const label = end === 'front' ? 'Front' : end === 'rear' ? 'Rear' : 'Unspecified';
    const th = element('th', label + ' × ' + quantity(members.length));
    th.scope = 'row';
    row.append(th);
    const cells = [rimSize(w) || 'Unknown', w.tire_id ? tireModel(w) : 'No tires recorded',
      w.tire_id ? w.tire_size || 'Unknown' : '—', w.tire_id ? tireMileage(members, unit) : '—'];
    for (const [index, value] of cells.entries()) {
      const cell = row.insertCell();
      const title = element('span', head.cells[index + 1].textContent);
      title.setAttribute('aria-hidden', 'true');
      cell.append(title, element('span', value));
    }
  }
  return table;
}

function setRow(set, {installed, fitted}, id, unit, edit) {
  const {wheels, set_name: name} = set;
  const current = set === installed;
  const busy = wheels.some(w => w.position || w.elsewhere);
  const stored = wheels.length && !busy;
  const box = element('section', null, 'wheel-set' + (current ? ' installed-set' : stored ? ' stored-set' : ''));
  const heading = element('div', null, 'set-heading');
  const text = element('div');
  const title = element('h4', name);
  const state = current ? 'Installed' : stored ? 'In storage' : busy ?
    (wheels.some(w => w.elsewhere) ? 'In use elsewhere' : 'Partly fitted') : set.empty ? 'Layout unknown' : 'No active wheels';
  title.append(element('span', state));
  text.append(title);
  const summary = join(set.description, wheels.length ? wheelMileage(wheels, unit) : '');
  if (summary) text.append(element('small', summary));
  heading.append(text);
  box.append(heading);
  const details = !current && wheels.length && individual(wheels, unit, busy);
  if (edit && set.owned) {
    const actions = element('div', null, 'actions');
    if (set.empty) actions.append(edit('create', 'Set up ' + name, [], 'primary', set));
    if (stored) {
      const mounted = wheels.filter(w => w.tire_mounting_id);
      const bare = wheels.filter(w => !w.tire_mounting_id);
      if (bare.length) actions.append(edit('mount', 'Mount tires', bare));
      else if (!fitted.length || wheels.length === fitted.length) {
        const install = edit('install', 'Install', wheels, 'primary');
        install.setAttribute('aria-label', 'Install ' + name);
        actions.append(install);
      } else text.append(element('small', 'Wheel count differs from the current fitment.'));
      if (mounted.length) {
        const service = element('div', null, 'actions');
        actions.append(edit('replace', 'Replace tires', mounted));
        service.append(edit('dismount', 'Dismount tires', mounted));
        details.querySelector('summary').after(service);
      }
    }
    const link = element('a', 'Edit', 'edit-wheel-set');
    link.href = '/app/vehicle/' + id + '/wheel-sets/' + set.wheel_set_id + '/edit';
    link.setAttribute('aria-label', 'Edit ' + name);
    actions.append(link);
    heading.append(actions);
  }
  if (wheels.length) box.append(specifications(set, unit));
  if (details) box.append(details);
  return box;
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
      const intro = element('div', null, 'set-heading');
      const text = element('div');
      text.append(element('h3', first?.set_name || 'First wheel set'));
      if (first?.description) text.append(element('p', first.description));
      text.append(element('small', 'Name the set, choose a layout and record any mounted tires.'));
      intro.append(text, edit('create', 'Set up wheels', [], 'primary', first));
      section.append(intro);
      return section;
    }
    if (fitted.length) section.append(current(equipment, unit, edit));
    else section.append(element('p', 'No current wheel installations recorded.', 'muted'));
    if (configuration) return section;
    const heading = element('div', null, 'row');
    heading.append(element('h3', 'Wheel sets'));
    if (edit) heading.append(edit('create', 'Add wheel set', []));
    section.append(heading);
    const list = element('div', null, 'wheel-inventory');
    for (const set of inventory) list.append(setRow(set, equipment, id, unit, edit));
    if (!inventory.length) list.append(element('p', 'No wheel sets recorded.', 'muted'));
    section.append(list);
    return section;
  })();
}
