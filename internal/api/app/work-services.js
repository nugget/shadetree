import {calendar, count, quantity} from './format.js';
import {onSave} from './forms.js';
import {due} from './indicators.js';
import {serviceBadge} from './service-editor.js';
import {$, canEdit, element, Notice, pageSignal, read, request, sectionLoader, setStatus} from './shell.js';

async function catalog() {
  return new Map((await read('services')).data.entries.map(service => [service.id, service]));
}

function summary(job, services) {
  const list = $('#work-services');
  list.replaceChildren();
  if (!job.services?.length) list.append(element('p', 'No services recorded.', 'muted'));
  for (const item of job.services || []) {
    const row = element('div', null, 'performed-service');
    const service = services.get(item.service_id);
    const detail = element('div');
    detail.append(element('strong', service?.name || item.service_id));
    if (service?.inactive) detail.append(element('small', 'Retired service'));
    if (item.occurrence) detail.append(element('small', 'Milestone ' + quantity(item.occurrence)));
    if (item.notes) detail.append(element('p', item.notes, 'entry'));
    row.append(serviceBadge(service || {}), detail);
    list.append(row);
  }
  $('#service-credit').hidden = !job.services?.length || Boolean(job.completed_on);
  const edit = $('#edit-work-services');
  return edit.hidden ? list : edit;
}

function reminderLabel(rule) {
  const origin = rule.source === 'owner' ? 'Owner' : 'Manufacturer';
  const interval = [count(rule.interval_months, 'month'), quantity(rule.interval_distance, rule.distance_unit)];
  const target = [rule.due_on && calendar(rule.due_on), quantity(rule.due_odometer, rule.distance_unit)];
  const kind = {
    rolling: 'Every ' + interval.filter(Boolean).join(' or '),
    fixed: 'Milestone ' + quantity(rule.occurrence),
    one_time: 'One-time'
  }[rule.schedule_kind];
  const status = {due: 'Due now', overdue: 'Overdue'}[rule.status];
  return [origin, kind, target.filter(Boolean).join(' or '), status].filter(Boolean).join(' · ');
}

function milestonePicker(row, check, name, existing, rules) {
  // A credited one-time rule disappears from reminders. Keep the saved
  // credit even if the rule is now disabled or has advanced to its next target.
  const available = rules.filter(rule => rule.occurrence && rule.service_schedule_id !== existing?.service_schedule_id);
  if (!existing?.occurrence && !available.length) return;
  const select = element('select');
  select.append(new Option('No milestone', ''));
  if (existing?.occurrence) {
    select.append(new Option('Recorded milestone ' + quantity(existing.occurrence), existing.service_schedule_id, true, true));
  }
  for (const rule of available) select.append(new Option(reminderLabel(rule), rule.service_schedule_id));
  const credit = element('label', 'Credit toward schedule');
  select.setAttribute('aria-label', 'Credit toward schedule for ' + name);
  credit.append(select);
  credit.hidden = !check.checked;
  row.append(credit);
  check.onchange = () => { credit.hidden = !check.checked; };
  return () => select.value === existing?.service_schedule_id ? existing :
    available.find(rule => rule.service_schedule_id === select.value);
}

function choice(service, existing, rules, complete) {
  const row = element('div');
  const label = element('label', null, 'choice');
  const check = element('input');
  check.type = 'checkbox';
  check.checked = Boolean(existing);
  const detail = element('span', service.name);
  if (service.inactive) detail.append(element('small', 'Retired service'));
  if (existing?.notes) detail.append(element('small', existing.notes, 'entry'));
  for (const rule of rules) detail.append(element('small', reminderLabel(rule)));
  label.append(check, serviceBadge(service), detail);
  row.append(label);
  const milestone = complete ? milestonePicker(row, check, service.name, existing, rules) : null;
  return {
    row, searchText: [service.name, service.description].join(' ').toLowerCase(),
    priority: existing ? 0 : rules.some(rule => due(rule.status)) ? 1 : rules.length ? 2 : 3,
    value() {
      if (!check.checked) return null;
      const rule = milestone?.();
      return {service_id: service.id, notes: existing?.notes,
        service_schedule_id: rule?.service_schedule_id, occurrence: rule?.occurrence};
    }
  };
}

function choices(job, services, reminders) {
  const current = new Map(job.services?.map(item => [item.service_id, item]));
  const options = [];
  for (const service of services.values()) {
    const existing = current.get(service.id);
    if (service.inactive && !existing) continue;
    options.push(choice(service, existing, reminders.filter(rule => rule.service_id === service.id), job.completed_on));
  }
  options.sort((a, b) => a.priority - b.priority);
  $('#service-options').replaceChildren(...options.map(option => option.row));
  const search = $('#service-search');
  search.value = '';
  search.oninput = () => {
    const query = search.value.trim().toLowerCase();
    for (const option of options) option.row.hidden = !option.searchText.includes(query);
    const empty = $('#service-empty');
    empty.hidden = options.some(option => !option.row.hidden);
    empty.textContent = options.length ? 'No matching services.' : 'Add a service to the workshop catalog first.';
  };
  search.oninput();
  return () => options.map(option => option.value()).filter(Boolean);
}

// The API orders services by ID and omits an empty list. Compare the
// whole visit before accepting a new version after a lost response.
export function workSnapshot({services = [], completed_on, ...visit}) {
  return JSON.stringify({...visit, completed_on, services: services.toSorted((a, b) => a.service_id.localeCompare(b.service_id))});
}

// A failed response can follow a committed PUT. Resolve that attempt
// before allowing another editor to replace the visit.
export function visitEdit(path, record, confirmation) {
  let pending;
  return async function save(changes) {
    if (!pending) {
      const value = {...record.data, ...changes()};
      try {
        await request(path, {method: 'PUT', version: record.version, value});
      } catch (error) {
        if (error instanceof Notice || pageSignal.aborted) throw error;
        // Check the saved version before offering another write.
      }
      pending = value;
      confirmation(true);
    }
    const current = await read(path);
    if (pageSignal.aborted) throw pageSignal.reason;
    const attempted = pending;
    pending = null;
    if (workSnapshot(current.data) !== workSnapshot(attempted)) {
      confirmation(false);
      if (current.version === record.version) throw new Notice('Changes were not saved. Try again.');
      throw new Notice('This work record changed. Reload and review it before saving.');
    }
    Object.assign(record, current);
    confirmation(false);
  };
}

export function workServices(path, record, role, lock) {
  const edit = $('#edit-work-services');
  edit.hidden = !canEdit(role);
  edit.textContent = record.data.services?.length ? 'Edit services' : 'Add services';
  const refresh = sectionLoader($('#work-services-status'), 'performed services',
    services => services || (record.data.services?.length ? catalog() : new Map()), services => summary(record.data, services));
  refresh();
  if (edit.hidden) return;

  const form = $('#work-service-form');
  const dialog = form.closest('dialog');
  const fields = form.querySelector('fieldset');
  const save = $('#save-services');
  const cancel = $('#cancel-services');
  const status = $('#service-save-status');
  let services, selected, pending;
  const load = sectionLoader($('#service-options-status'), 'service choices', () => Promise.all([
    catalog(), read('service-reminders?vehicle_id=' + record.data.vehicle_id)
  ]), ([entries, {data}]) => {
    services = entries;
    selected = choices(record.data, services, data.reminders);
    fields.hidden = false;
    const original = workSnapshot({services: record.data.services});
    fields.onchange = () => {
      const items = selected();
      save.disabled = original === workSnapshot({services: items});
      $('#remove-service-notes').hidden = !record.data.services?.some(old =>
        old.notes && !items.some(item => item.service_id === old.service_id));
    };
    $('#remove-service-notes').hidden = true;
    const search = $('#service-search');
    if (document.activeElement === $('#work-service-title') && matchMedia('(pointer: fine)').matches) search.focus();
    return search;
  });
  edit.onclick = () => {
    if (!pending) {
      $('#service-guidance').textContent = record.data.completed_on ?
        'Rolling intervals use the latest completed service. Choose a milestone only if the work covered it.' :
        'Services count when you complete the work. You can then credit fixed and one-time milestones.';
      fields.hidden = true;
      save.disabled = true;
      setStatus(status);
      load();
    }
    dialog.showModal();
  };
  cancel.onclick = () => dialog.close();

  const saveVisit = visitEdit(path, record, value => {
    lock(edit, value);
    pending = value;
    fields.disabled = Boolean(value);
    save.textContent = value ? 'Check save' : 'Save services';
    cancel.textContent = value ? 'Close' : 'Cancel';
    edit.textContent = value ? 'Check service save' : record.data.services?.length ? 'Edit services' : 'Add services';
  });

  onSave(form, status, async () => {
    if (save.disabled) return;
    await saveVisit(() => ({services: selected()}));
    dialog.close();
    refresh(services);
  });
  return refresh;
}
