import {distanceUnit, setDistanceUnit} from './distance.js';
import {calendar, count, quantity} from './format.js';
import {onSave} from './forms.js';
import {due, missingHistory} from './indicators.js';
import {field} from './records.js';
import {serviceBadge, serviceDraft, vehicleSchedules} from './service-editor.js';
import {canEdit, $, element, Notice, pageAction, pageSignal, read, sectionLoader, setStatus} from './shell.js';
import {startVehiclePage} from './vehicles.js';

const add = $('#add-rule');
const search = $('#search');
const source = $('#source-filter');
const filter = $('#filter');
const list = $('#rules');
const kinds = {rolling: 'Rolling', fixed: 'Fixed', one_time: 'One-time'};
const hints = {
  rolling: 'Each completed service starts the next interval from its date and odometer.',
  fixed: 'Milestones stay on the original schedule, even when work is done early. Credit each milestone on the visit.',
  one_time: 'Enter the first limits only. Crediting the milestone ends the reminder.'
};
const join = (...parts) => parts.filter(Boolean).join(' · ');
const targets = (day, distance, unit) => [day && calendar(day), quantity(distance, unit)].filter(Boolean).join(' or ');

function interval(rule, first) {
  const months = first ? rule.first_months : rule.interval_months;
  const distance = first ? rule.first_distance : rule.interval_distance;
  return [count(months, 'month'), quantity(distance, rule.distance_unit)].filter(Boolean).join(' or ');
}

function reminderText(rule, service, reminder) {
  if (service.inactive) return 'Retired service';
  if (!rule.enabled) return 'Disabled';
  if (!reminder) return 'No active reminder';
  if (reminder.within_first_interval) return 'Within first interval';
  return {due: 'Due now', overdue: 'Overdue', unknown: 'Check history', upcoming: 'Upcoming'}[reminder.status];
}

function scheduleRow({rule, service, reminder}, edit) {
  const row = element('details');
  const summary = element('summary', null, 'disclosure rule-summary');
  const label = element('span');
  const origin = rule.source === 'owner' ? 'Owner' : 'Manufacturer';
  label.append(element('strong', service.name), element('small', join(origin, kinds[rule.schedule_kind])));
  const first = interval(rule, true);
  const recurring = interval(rule, false);
  const limits = element('span', recurring ? 'Every ' + recurring : 'Once at ' + first);
  if (first && recurring) limits.append(element('small', 'First at ' + first));
  const status = element('span');
  const warning = reminder && (due(reminder.status) || missingHistory(reminder));
  status.append(element('strong', reminderText(rule, service, reminder), warning ? 'attention' : ''));
  const details = element('div', null, 'stack rule-info');
  const fields = element('dl', null, 'record-fields');
  field(fields, 'Calendar start', rule.anchor_on && calendar(rule.anchor_on));
  field(fields, 'Notes', rule.notes);
  field(fields, 'Description', service.description);
  if (reminder) {
    const unit = reminder.distance_unit;
    const next = targets(reminder.due_on, reminder.due_odometer, unit);
    const baseline = targets(reminder.first_interval_on, reminder.first_interval_odometer, unit);
    if (next || baseline) status.append(element('small', next || 'First interval ends at ' + baseline));
    field(fields, 'Next milestone', quantity(reminder.occurrence));
    field(fields, 'Last completed', reminder.completed_on && calendar(reminder.completed_on));
    field(fields, 'Last reading', join(quantity(reminder.reading, reminder.unit),
      reminder.observed_on && calendar(reminder.observed_on)));
    if (missingHistory(reminder)) field(fields, 'History', 'The records leave at least one limit unknown.');
  }
  if (fields.childElementCount) details.append(fields);
  const actions = element('div', null, 'actions');
  if (edit && !service.inactive) {
    const button = element('button', 'Edit interval');
    button.setAttribute('aria-haspopup', 'dialog');
    button.onclick = () => edit(rule.id, [service]);
    actions.append(button);
  }
  if (reminder?.work_record_id) {
    const link = element('a', 'Open credited work');
    link.href = '/app/work/' + reminder.work_record_id;
    actions.append(link);
  }
  if (actions.childElementCount) details.append(actions);
  if (!details.childElementCount) details.append(element('p', 'No notes or recorded credit for this interval.', 'muted'));
  summary.append(serviceBadge(service), label, limits, status);
  row.append(summary, details);
  return row;
}

function ruleEditor(vehicle, suggestedUnit, refresh) {
  const dialog = $('#edit-rule');
  const form = dialog.querySelector('form');
  const status = form.querySelector('[role=status]');
  const fields = form.elements;
  const kind = fields.schedule_kind;
  const limits = ['interval_distance', 'interval_months', 'first_months', 'first_distance'];
  let record, path, opening;
  const draft = serviceDraft(dialog, () => {
    record = null;
    dialog.close();
    refresh();
  });
  kind.onchange = () => {
    const once = kind.value === 'one_time';
    fields.interval_distance.disabled = fields.interval_months.disabled = once;
    $('#repeat').hidden = $('#first-hint').hidden = once;
    $('#kind-hint').textContent = hints[kind.value];
  };
  $('#cancel').onclick = () => dialog.close();
  onSave(form, status, async () => {
    const value = {vehicle_id: vehicle.id, service_id: fields.service_id.value,
      source: fields.source.value, schedule_kind: kind.value, enabled: fields.enabled.checked};
    for (const key of limits) {
      if (kind.value === 'one_time' && key.startsWith('interval_')) continue;
      if (fields[key].value) value[key] = fields[key].valueAsNumber;
    }
    if (kind.value === 'one_time' ? !value.first_months && !value.first_distance :
      !value.interval_months && !value.interval_distance) {
      throw new Notice(kind.value === 'one_time' ? 'Enter at least one first limit.' : 'Enter at least one repeating interval.');
    }
    if (value.interval_distance || value.first_distance) {
      if (!fields.distance_unit.value) throw new Notice('Choose mi or km for the distances.');
      value.distance_unit = fields.distance_unit.value;
    }
    if (fields.anchor_on.value) value.anchor_on = fields.anchor_on.value;
    if (fields.notes.value) value.notes = fields.notes.value;
    if (record) await draft.edit(path, record, value);
    else await draft.create('service-schedules', value);
    if (pageSignal.aborted) return;
    dialog.close();
    setStatus($('#saved'), 'Interval saved for ' + vehicle.display_name + '.');
    refresh();
    search.focus({preventScroll: true});
  }, dialog);

  return pageAction(async (id, services) => {
    if (opening || dialog.open) return;
    if (draft.pending(record)) {
      dialog.showModal();
      return;
    }
    opening = true;
    try {
      path = id && 'service-schedules/' + id;
      record = id ? await read(path) : null;
      const unit = record?.data.distance_unit || await suggestedUnit();
      if (pageSignal.aborted) return;
      const data = record?.data;
      $('#rule-title').textContent = (id ? 'Edit interval' : 'Add interval') + ' · ' + vehicle.display_name;
      // A list refresh can finish while the next editor is already open.
      fields.service_id.replaceChildren(new Option('Choose a service…', ''), ...services.map(s => new Option(s.name, s.id)));
      fields.service_id.disabled = !!id;
      fields.service_id.value = data?.service_id ?? '';
      fields.source.value = data?.source ?? 'owner';
      kind.value = data?.schedule_kind ?? 'rolling';
      kind.onchange();
      for (const key of [...limits, 'anchor_on', 'notes']) fields[key].value = data?.[key] ?? '';
      setDistanceUnit(fields.distance_unit, unit);
      fields.enabled.checked = data?.enabled ?? true;
      setStatus(status);
      dialog.showModal();
    } finally {
      opening = false;
    }
  }, id => 'schedule:' + id);
}

function match({rule, service, reminder}) {
  if (source.value && rule.source !== source.value) return false;
  const needle = search.value.trim().toLowerCase();
  if (![service.name, rule.notes].some(value => value?.toLowerCase().includes(needle))) return false;
  switch (filter.value) {
    case 'due': return reminder && due(reminder.status);
    case 'unknown': return reminder && missingHistory(reminder);
    case 'enabled': return rule.enabled;
    case 'disabled': return !rule.enabled;
    default: return true;
  }
}

startVehiclePage(async (vehicle, user, preferences) => {
  const edit = canEdit(user.role) && ruleEditor(vehicle, suggestedUnit, () => load());
  let rows, latest;
  async function suggestedUnit() {
    // Every reminder carries the same current odometer. Only a vehicle
    // without active reminders can need a separate lookup.
    if (!latest && !distanceUnit(vehicle, preferences)) {
      latest = (await read('vehicles/' + vehicle.id + '/overview')).data;
    }
    return distanceUnit(vehicle, preferences, latest);
  }
  function render() {
    const matches = rows.filter(match);
    $('#results').textContent = count(matches.length, 'interval');
    list.replaceChildren(...matches.map(item => scheduleRow(item, edit)));
    if (!matches.length) list.append(element('p', rows.length ? 'No matching intervals.' : 'No intervals for this vehicle yet.', 'muted'));
    return search;
  }
  search.oninput = filter.onchange = source.onchange = render;
  const load = sectionLoader($('#list-status'), 'the service schedule', () => Promise.all([
    read('services'), vehicleSchedules(vehicle.id), read('service-reminders?vehicle_id=' + vehicle.id)
  ]), ([catalog, rules, {data}]) => {
    latest = data.reminders[0];
    const services = new Map(catalog.data.entries.map(s => [s.id, s]));
    const reminders = new Map(data.reminders.map(r => [r.service_schedule_id, r]));
    rows = rules.map(rule => ({rule, service: services.get(rule.service_id), reminder: reminders.get(rule.id)}));
    if (rows.some(item => !item.service)) throw new Notice('Services changed. Retry to see the current list.');
    rows.sort((a, b) => b.rule.enabled - a.rule.enabled || a.service.name.localeCompare(b.service.name));
    $('#schedule-caption').textContent = join(vehicle.display_name, 'As of ' + calendar(data.as_of));
    if (edit) {
      const active = catalog.data.entries.filter(s => !s.inactive);
      add.onclick = () => edit(null, active);
      add.hidden = !active.length;
      if (add.hidden) $('#schedule-caption').textContent = 'Add a workshop service in the catalog before setting an interval.';
    }
    $('.service-list').hidden = false;
    return render();
  }, () => { $('.service-list').hidden = add.hidden = true; });
  await load();
});
