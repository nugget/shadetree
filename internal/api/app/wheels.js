import {directory, measurementData, readingResult} from './activity.js';
import {calendar, count, meter, quantity} from './format.js';
import {attachment, fileThumbnails} from './media.js';
import {pagedList} from './records.js';
import {element, read, sectionLoader} from './shell.js';
import {axle, equipmentGroups, label, layoutOf, tireMileage} from './wheel-layout.js';

const join = (...parts) => parts.filter(Boolean).join(' · ');
const tire = w => join(w.tire_name, w.make, w.model, w.tire_size) || 'Tire unknown';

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
  if (!layout) return null;
  const sketch = element('div', null, 'axles ' + layout);
  sketch.setAttribute('aria-hidden', 'true');
  for (const end of ['front', 'rear']) {
    const bar = element('div');
    const number = fitted.filter(w => w.position.includes(end)).length;
    for (let i = 0; i < number; i++) bar.append(element('span'));
    sketch.append(bar);
  }
  return sketch;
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
    rim.append(element('strong', position), element('small', join(w.wheel_name, w.wheel_size, w.serial_number)));
    const rubber = element('div');
    rubber.append(element('strong', tire(w)));
    if (w.tin) rubber.append(element('small', 'TIN ' + w.tin));
    if (w.mounted_on) rubber.append(element('small', 'Mounted ' + calendar(w.mounted_on)));
    if (w.installed_on) rubber.append(element('small', join('Installed ' + calendar(w.installed_on), meter(w))));
    if (w.tire_id) rubber.append(evidence(w.tire_id));
    row.append(rim, rubber, element('span', tireMileage([w], unit)));
    details.append(row);
  }
  return details;
}

function current(name, fitted, unit, edit) {
  const box = element('div', null, 'wheel-current stack');
  const summary = element('div', null, 'wheel-summary');
  const spec = element('div', null, 'wheel-spec');
  const sketch = diagram(fitted);
  if (sketch) spec.append(sketch);
  const description = element('div');
  description.append(element('small', 'On the vehicle'), element('h4', name));
  const sizes = fitted.some(w => w.wheel_size) ? groups(fitted, w => w.wheel_size || 'Unknown size').join(' · ') : '';
  description.append(element('small', join(count(fitted.length, 'wheel'), sizes)));
  for (const item of groups(fitted, tire)) description.append(element('div', item));
  spec.append(description);
  const info = element('div');
  info.append(element('strong', tireMileage(fitted, unit)));
  const first = fitted[0];
  if (fitted.every(w => w.installed_change_id === first.installed_change_id)) {
    info.append(element('small', join('Installed ' + calendar(first.installed_on), meter(first))));
  } else info.append(element('small', 'Installed at different times'));
  const mixed = !fitted.every(w => w.wheel_set_id === first.wheel_set_id);
  if (edit) {
    const actions = element('div', null, 'actions');
    actions.append(edit('replace', 'Replace tires', fitted), edit('remove', 'Remove wheels', fitted));
    info.append(actions);
  }
  summary.append(spec, info);
  box.append(summary, individual(fitted, unit, mixed || !first.wheel_set_id));
  return box;
}

function storedSet(wheels, fitted, unit, edit) {
  const box = element('div', null, 'stored-set');
  const row = element('div', null, 'row');
  const text = element('div');
  const mounted = wheels.filter(w => w.tire_mounting_id);
  const bare = wheels.filter(w => !w.tire_mounting_id);
  const split = wheels.some(w => w.position || w.elsewhere);
  text.append(element('strong', wheels[0].set_name));
  const summary = mounted.length ? groups(mounted, tire).join(' · ') + ' mounted' : 'No tires recorded';
  text.append(element('small', join(count(wheels.length, 'wheel'), summary)));
  if (bare.length && mounted.length) text.append(element('small', count(bare.length, 'wheel') + ' without a recorded tire'));
  if (mounted.length) text.append(element('small', tireMileage(mounted, unit)));
  row.append(text);
  if (edit && !split) {
    const actions = element('div', null, 'actions');
    if (!bare.length && (!fitted.length || wheels.length === fitted.length)) {
      actions.append(edit('install', fitted.length ? 'Swap to this set' : 'Install set', wheels, 'primary'));
    }
    if (!bare.length && fitted.length && wheels.length !== fitted.length) {
      text.append(element('small', 'Wheel count differs from the current fitment.'));
    }
    if (bare.length) actions.append(edit('mount', 'Mount tires', bare));
    if (mounted.length) actions.append(edit('dismount', 'Dismount tires', mounted));
    row.append(actions);
  }
  box.append(row, individual(wheels, unit, split));
  return box;
}

// The lamp and Configuration share the same read. Configuration only shows
// fitted wheels and delegates all changes to the Tires lamp.
export function fitment(container, id, unit, configuration, editor) {
  const path = 'vehicles/' + id + '/wheel-equipment';
  const section = element('div', null, 'stack fitment');
  section.tabIndex = -1;
  const status = element('p');
  status.setAttribute('role', 'status');
  container.append(status, section);
  sectionLoader(status, 'wheels and tires', () => read(path), ({data, version}) => {
    const {name, fitted, stored, split} = equipmentGroups(data.wheels);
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
      const tires = element('a', 'Tires');
      tires.href = '#lamp=tires';
      heading.append(element('h3', 'Currently fitted'), tires);
      section.append(heading);
    }
    if (fitted.length) section.append(current(name, fitted, unit, edit));
    else section.append(element('p', 'No current wheel installations recorded.', 'muted'));
    if (configuration) return section;
    for (const set of data.sets.filter(s => s.empty)) {
      const row = element('div', null, 'row');
      row.append(element('span', join(set.set_name, set.description, 'Layout unknown')));
      if (edit) row.append(edit('create', 'Set up ' + set.set_name, [], 'primary', set));
      section.append(row);
    }
    const heading = element('div', null, 'row');
    heading.append(element('h3', 'In storage'));
    if (edit) heading.append(edit('create', 'Add wheel set', []));
    section.append(heading);
    if (!stored.length) section.append(element('p', 'No stored wheel sets recorded.', 'muted'));
    for (const wheels of stored) section.append(storedSet(wheels, fitted, unit, edit));
    if (split.length) section.append(element('h3', 'Sets in use elsewhere or partly fitted'));
    for (const wheels of split) section.append(storedSet(wheels, fitted, unit, edit));
    return section;
  })();
}
