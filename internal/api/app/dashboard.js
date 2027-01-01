import {symbol} from './lamp-panel.js';
import {calendar, count, quantity} from './format.js';
import {coming, due, indicator, missingHistory, stateLabels, vehiclePath} from './indicators.js';
import {refreshWheelNames} from './activity.js';
import {fileThumbnails} from './media.js';
import {overviewDetails} from './overview.js';
import {wheelEditor} from './wheel-editor.js';
import {workQueue} from './start-work.js';
import {instrument} from './instrument.js';
import {serviceSetup} from './service-setup.js';
import {canEdit, $, element, pageSignal, plainClick} from './shell.js';

const join = (...parts) => parts.filter(Boolean).join(' · ');
function reminderLabel(rule) {
  if (rule.projected_history_gap) return 'Check history at projection';
  if (rule.within_first_interval) return 'Within first interval';
  if (coming(rule)) return 'Coming due';
  if (rule.status === 'overdue') {
    if (rule.unit === rule.distance_unit && rule.reading > rule.due_odometer) {
      const delta = quantity(rule.reading - rule.due_odometer, rule.unit);
      return delta + ' overdue';
    }
    if (rule.due_on < rule.as_of) {
      const days = (Date.parse(rule.as_of) - Date.parse(rule.due_on)) / 86400000;
      return count(days, 'day') + ' overdue';
    }
    return 'Overdue';
  }
  return stateLabels[rule.status];
}

function reminderRow(rule, expanded) {
  const row = element('details', null, 'service-row');
  row.open = expanded;
  const head = element('summary', null, 'disclosure service-brief');
  head.dataset.tone = due(rule.status) ? 'due' : coming(rule) ? 'future' : rule.status;
  const title = element('span');
  const credit = rule.completed_on ? 'Last done ' + calendar(rule.completed_on) : 'No credited work';
  title.append(element('strong', rule.service_name), element('small', credit));
  head.append(symbol(indicator(rule), rule.indicator_png), title, element('span', reminderLabel(rule), 'rule-state'));
  const body = element('div', null, 'service-evidence');
  const kind = {rolling: 'Rolling', fixed: 'Fixed', one_time: 'One-time'}[rule.schedule_kind];
  body.append(element('small', join(rule.source === 'owner' ? 'Owner' : 'Manufacturer', kind,
    rule.occurrence && 'Milestone ' + quantity(rule.occurrence))));
  function limits(label, day, reading) {
    const values = [day && calendar(day), quantity(reading, rule.distance_unit)].filter(Boolean);
    if (values.length) body.append(element('p', label + values.join(' or ')));
  }
  const interval = [count(rule.interval_months, 'month'), quantity(rule.interval_distance, rule.distance_unit)].filter(Boolean);
  if (interval.length) body.append(element('p', 'Every ' + interval.join(' or ')));
  limits('Due at ', rule.due_on, rule.due_odometer);
  limits('First interval ends at ', rule.first_interval_on, rule.first_interval_odometer);
  if (missingHistory(rule)) body.append(element('p', 'The records leave at least one limit unknown.'));
  if (rule.projected_history_gap) {
    body.append(element('p', 'The projection passes the first interval without a recorded service.'));
  } else if (rule.projected_status && !rule.within_first_interval) {
    const projected = {overdue: 'Overdue', due: 'Due'}[rule.projected_status] || stateLabels[rule.projected_status];
    body.append(element('p', 'At projection · ' + projected));
  }
  if (rule.work_record_id) {
    const link = element('a', 'Open credited work');
    link.href = '/app/work/' + rule.work_record_id;
    body.append(link);
  }
  row.append(head, body);
  return row;
}

function serviceRows(rules, expanded) {
  const list = $('#reminders');
  list.replaceChildren();
  list.hidden = !rules;
  if (!rules) return;
  if (!rules.length) {
    list.append(element('p', expanded ? 'No active reminder for this selection.' : 'No active service reminders.', 'muted'));
    return;
  }
  if (!expanded) {
    const n = rules.filter(r => due(r.status)).length;
    const unknown = rules.filter(missingHistory).length;
    list.append(element('small', join(count(n, 'service') + ' due', unknown && quantity(unknown) + ' unknown',
      calendar(rules[0].as_of))));
  }
  list.append(...rules.map(row => reminderRow(row, expanded)));
}

function showOpenWork(view, lamp) {
  const link = $('#open-work');
  if (!view.open_work_count) return;
  link.hidden = false;
  link.href = view.open_work_count === 1 ? '/app/work/' + view.open_work_id : lamp.href;
  const info = element('span');
  info.append(element('strong', view.open_work_summary), element('small', count(view.open_work_count, 'open work record')));
  link.append(symbol(lamp.icon), info);
}

function showSquawks(squawks) {
  const reports = $('#active-squawks');
  const queue = $('#squawks');
  if (squawks.length === 1) queue.querySelector('details').open = true;
  queue.scrollTop = 0;
  reports.focus({preventScroll: true});
  reports.scrollIntoView({block: 'nearest'});
}

export function dashboard(vehicle, panel, role, preferences, {loadFiles, loadEntries, measure}) {
  const {view} = panel;
  overviewDetails(vehicle.id, view);
  const showWork = workQueue(vehicle, view, role);
  const setup = $('#manage-services');
  const all = $('#all-services');
  const services = {key: 'all', label: 'All services', href: vehiclePath(vehicle.id, 'services')};
  all.href = services.href;
  $('#cost-summary').href = vehiclePath(vehicle.id, 'costs');
  const subject = $('#subject');
  const home = $('#vehicle');
  const title = document.title;
  let selection, updateInstrument;
  showOpenWork(view, panel.instruments.work);

  const editor = canEdit(role) && wheelEditor(vehicle, view, preferences, () => {
    refreshWheelNames();
    panel.meterChanged();
  });

  function destination(path) {
    const {primary, lamps} = panel.instruments;
    return [...primary, ...lamps, services].find(item => item.href === path);
  }

  function showSelection(refresh = false) {
    const previous = selection?.key;
    const report = selection?.report;
    const {reminders} = panel.instruments;
    const {projecting} = panel;
    all.hidden = !reminders;
    selection = destination(location.pathname);
    const selected = selection?.key;
    // Custom lamps are known only once the schedule has loaded.
    if (reminders && !selection && location.pathname !== home.pathname) history.replaceState(null, '', home.href);
    panel.select(selected);
    $('#attach').hidden = selected !== 'files' || !canEdit(role);
    $('#logbook-actions').hidden = selected !== 'logbook' || !canEdit(role);
    $('#logbook-history').hidden = selected !== 'logbook';
    $('#cost-history').hidden = selected !== 'costs';
    $('#edit-vehicle').hidden = selected !== 'details' || !canEdit(role);
    const label = selection?.heading || selection?.label;
    $('.service-selection').hidden = !selected;
    $('#service-title').textContent = label || '';
    document.title = selected ? label + ' · ' + title : title;
    const rules = reminders && (selected === 'all' ? reminders : selection?.rules);
    setup.hidden = !rules || !canEdit(role) || projecting || !view.coverage_status;
    setup.textContent = selection?.equipment ? 'Service setup' : 'Set up';
    serviceRows(selection?.equipment && !rules?.length ? null : rules, selected !== 'all');
    $('.vehicle-activity').classList.toggle('detail-view', !!selected);
    $('.history-column').hidden = $('.overview-records').hidden = $('.lamp-tools').hidden = !!selected;
    $('#open-work').hidden = !view.open_work_count || !!selected;
    showWork(selection, projecting);
    $('#active-squawks').hidden = !!selected && selected !== 'squawk';
    $('#coverage').hidden = !!selected && selected !== 'registration';
    $('#last-work').hidden = !!selected && selected !== 'work';
    $('.record-links').hidden = $('#coverage').hidden && $('#last-work').hidden;
    $('#file-history').hidden = selected !== 'files';
    if (selected === 'files' && previous !== selected) loadFiles();
    if (selected === 'logbook' && previous !== selected) loadEntries();
    if (refresh || previous !== selected || report !== selection?.report) {
      const refocus = document.activeElement === $('#record-def');
      fileThumbnails.clear(subject);
      subject.replaceChildren();
      subject.hidden = !selected || ['all', 'files', 'costs', 'logbook'].includes(selected);
      updateInstrument = subject.hidden ? undefined : instrument(subject, vehicle, view, selection, !projecting && editor, measure);
      if (refocus) $('#record-def')?.focus({preventScroll: true});
    }
    updateInstrument?.(selection, projecting);
  }

  function follow(event) {
    const link = event.target.closest('a');
    if (!link || !plainClick(event)) return;
    const target = destination(link.pathname);
    if (link !== home && (!target || target.page)) return;
    event.preventDefault();
    if (link.href !== location.href) history.pushState(null, '', link.href);
    showSelection();
    if (link === home) {
      $('#overview').focus({preventScroll: true});
      window.scrollTo(0, 0);
    } else if (selection.key === 'squawk') {
      showSquawks(view.squawks);
    } else {
      $('#service-title').focus({preventScroll: true});
      $('.service-selection').scrollIntoView({block: 'nearest'});
    }
  }
  for (const target of [$('#overview'), $('#cost-summary'), $('#open-work'), all, subject]) target.onclick = follow;
  window.addEventListener('popstate', () => showSelection(), {signal: pageSignal});

  if (canEdit(role)) serviceSetup(vehicle, view, preferences, () => selection, panel.reload);

  return {
    changed: showSelection,
    target: () => selection ? $('#service-title') : all,
    projectionChanged: () => showSelection(selection?.equipment === 'inventory'),
    meterUpdating() {
      if (selection?.equipment) {
        fileThumbnails.clear(subject);
        subject.replaceChildren();
      }
    },
    meterUpdated: () => showSelection(!!selection?.equipment)
  };
}
