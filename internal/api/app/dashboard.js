import {calendar, count, quantity} from './format.js';
import {coming, due, indicator, lampRows, lamps, missingHistory, sameReminders, symbol} from './indicators.js';
import {instrument} from './instrument.js';
import {serviceSetup} from './service-setup.js';
import {canEdit, $, element, Notice, pageSignal, read, sectionLoader} from './shell.js';

const states = {
  due: 'Due now', future: 'Coming due', unknown: 'Incomplete history', upcoming: 'Upcoming',
  unset: 'No active reminder', hold: 'Driving restriction', open: 'Open', idle: 'None open'
};
const join = (...parts) => parts.filter(Boolean).join(' · ');

function registrationLabel(lamp) {
  if (!lamp.renewBy) return lamp.state === 'unknown' ? 'Renewal date unknown' : 'No renewal date';
  const date = calendar(lamp.renewBy);
  if (lamp.status === 'overdue') return 'Overdue · Due ' + date;
  if (lamp.status === 'due') return 'Due today · ' + date;
  if (coming(lamp)) return 'Coming due · ' + date;
  if (lamp.state === 'future') return 'Upcoming reminder · Renew by ' + date;
  return join(lamp.state === 'soon' && 'Due soon', 'Renew by ' + date);
}

function lampLink(lamp) {
  const link = element('a', null, 'lamp');
  link.href = '#lamp=' + lamp.key;
  link.dataset.key = lamp.key;
  link.dataset.state = lamp.state;
  if (lamp.rules) link.setAttribute('aria-controls', 'reminders');
  link.title = lamp.key === 'registration' ? join('Vehicle registration', registrationLabel(lamp)) :
    join(lamp.label, states[lamp.state]);
  if (lamp.state === 'unknown' && lamp.rules && !lamp.rules.some(missingHistory)) {
    link.title = join(lamp.label, 'Check history at projection');
  }
  if (lamp.key === 'squawk') {
    if (lamp.state !== 'idle') link.setAttribute('aria-controls', 'active-squawks');
    link.title = join(link.title, lamp.state === 'idle' ? 'View history' : 'Show active squawks');
  }
  link.setAttribute('aria-label', link.title);
  link.append(symbol(lamp.key, lamp.png), element('span', lamp.label, 'lamp-name'));
  if (lamp.state === 'unknown' || lamp.state === 'future') {
    link.append(element('span', lamp.state === 'future' ? '+' : '?', 'lamp-mark'));
  }
  return link;
}

function balanceLamps(panel) {
  if (!panel.childElementCount) return;
  const lampWidth = matchMedia('(max-width: 36rem)').matches ? 37 : panel.classList.contains('compact') ? 72 : 104;
  const capacity = Math.max(4, Math.floor(panel.clientWidth / lampWidth));
  const rows = lampRows(panel.childElementCount, capacity);
  const starts = panel.querySelectorAll('[data-row-start]');
  if (starts.length === rows.length) return;
  // Two tracks per lamp let the shorter rows start half a lamp in.
  panel.style.setProperty('--lamp-tracks', rows[0] * 2);
  for (const lamp of starts) delete lamp.dataset.rowStart;
  let first = 0;
  for (const size of rows) {
    panel.children[first].dataset.rowStart = size === rows[0] ? 'full' : 'inset';
    first += size;
  }
}

function lampFormat(panel) {
  const button = $('#lamp-format');
  const key = 'shadetree.lamps.compact';
  function apply(compact) {
    panel.classList.toggle('compact', compact);
    balanceLamps(panel);
    button.textContent = compact ? 'Show labels' : 'Icons only';
  }
  window.addEventListener('resize', () => balanceLamps(panel), {signal: pageSignal});
  try {
    apply(localStorage.getItem(key) === 'true');
  } catch {
    // Leave the labels visible if this browser blocks storage.
  }
  button.onclick = () => {
    const compact = !panel.classList.contains('compact');
    apply(compact);
    try {
      localStorage.setItem(key, String(compact));
    } catch {
      // The choice still applies for this page.
    }
  };
}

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
  return states[rule.status];
}

function reminderRow(rule, expanded) {
  const row = element('details', null, 'service-row');
  row.open = expanded;
  const head = element('summary', null, 'disclosure service-brief');
  head.dataset.tone = due(rule.status) ? 'due' : coming(rule) ? 'future' : rule.status;
  const title = element('span');
  const credit = rule.completed_on ? 'Last done ' + calendar(rule.completed_on) : 'No credited visit';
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
    const projected = {overdue: 'Overdue', due: 'Due'}[rule.projected_status] || states[rule.projected_status];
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

function serviceRows(group, rules, selected, projecting) {
  const list = $('#reminders');
  list.replaceChildren();
  list.hidden = !rules || !!selected && selected !== 'all' && !group?.rules;
  if (list.hidden) return;
  if (selected) {
    const matches = group?.rules || rules;
    list.append(...matches.map(row => reminderRow(row, !!group)));
    if (!matches.length) list.append(element('p', 'No active reminder for this selection.', 'muted'));
    return;
  }
  const now = rules.filter(row => due(row.status));
  const next = rules.filter(coming);
  const unknown = rules.filter(row => missingHistory(row) && !coming(row));
  const gaps = rules.filter(row => row.projected_history_gap);
  if (!now.length) {
    const setup = $('#manage-services').hidden ? '' : ' Choose Set up to add an interval.';
    const message = !rules.length ? 'No active service reminders.' + setup :
      unknown.length ? 'No confirmed service deadline reached.' : 'No scheduled service due today.';
    list.append(element('p', message, 'muted'));
  }
  list.append(...now.map(row => reminderRow(row, false)));
  if (projecting && next.length) {
    list.append(element('h3', 'Coming due'), ...next.map(row => reminderRow(row, false)));
  }
  if (unknown.length) {
    list.append(element('h3', 'Incomplete history'), ...unknown.map(row => reminderRow(row, false)));
  }
  if (gaps.length) {
    list.append(element('h3', 'Past first interval at projection'), ...gaps.map(row => reminderRow(row, false)));
  }
}

function showOpenWork(view, timeline) {
  const link = $('#open-work');
  if (!view.open_work_count) return;
  link.hidden = false;
  link.href = view.open_work_count === 1 ? '/app/work/' + view.open_work_id : timeline + '#kind=work';
  const info = element('span');
  info.append(element('strong', view.open_work_summary), element('small', count(view.open_work_count, 'open visit')));
  link.append(symbol('work'), info);
}

function showSquawks(squawks) {
  const reports = $('#active-squawks');
  const queue = $('#squawks');
  if (squawks.length === 1) queue.querySelector('details').open = true;
  queue.scrollTop = 0;
  reports.focus({preventScroll: true});
  reports.scrollIntoView({block: 'nearest'});
}

function projectionSummary(view, data, travel, plate) {
  const date = data.projected_on ?? data.as_of;
  const meter = view.reading != null && quantity(view.reading + travel, view.unit);
  const names = data.reminders.filter(coming).map(r => r.service_name);
  const gaps = data.reminders.filter(r => r.projected_history_gap).map(r => r.service_name);
  const renewal = plate.renewBy && calendar(plate.renewBy);
  let reminder;
  if (coming(plate)) names.push('Registration (' + renewal + ')');
  else if (plate.state === 'future') reminder = 'Registration reminder · Renew by ' + renewal;
  else if (!data.reminders.length && renewal) {
    reminder = plate.status === 'overdue' ? 'Registration overdue · ' + renewal : 'Registration due ' + renewal;
  }
  let deadlines;
  if (names.length) deadlines = 'Newly due · ' + names.join(', ');
  else if (data.reminders.length && !reminder && !gaps.length) deadlines = 'No additional deadlines reached';
  return join('Projection', calendar(date), meter, deadlines, reminder, gaps.length && 'Check history · ' + gaps.join(', '),
    !data.reminders.length && 'No active service reminders');
}

export function dashboard(vehicle, view, role, loadFiles) {
  const timeline = '/app/vehicle/' + vehicle.id + '/timeline';
  const panel = $('#lamps');
  const toggle = $('#look-ahead');
  const projection = $('#projection');
  const months = $('#months');
  const distance = $('#distance');
  const setup = $('#manage-services');
  const summary = $('#lamp-summary');
  const outlook = $('#outlook');
  const path = 'service-reminders?vehicle_id=' + vehicle.id;
  let selected, current, rows, pending;
  // The banner and active holds are usable during a reminder outage.
  // Wait for the schedules before deciding a custom lamp has disappeared.
  let groups = lamps([], view);
  showOpenWork(view, timeline);
  lampFormat(panel);

  const title = document.title;
  const subject = $('#subject');
  const configuration = $('#configuration-link');
  const files = $('#files-link');
  const home = $('#vehicle');

  function showSelection(refresh = false) {
    const previous = selected;
    const key = new URLSearchParams(location.hash.slice(1)).get('lamp');
    const group = groups.find(item => item.key === key);
    selected = group?.key ?? ({'#configuration': 'configuration', '#services': 'all', '#originals': 'files'}[location.hash]);
    if (rows && key && !group) history.replaceState(null, '', home.href);
    for (const link of [...panel.children, configuration]) {
      if ((link.dataset.key || 'configuration') === selected) link.setAttribute('aria-current', 'page');
      else link.removeAttribute('aria-current');
    }
    const label = group?.label || ({all: 'All services', configuration: 'Configuration', files: 'Original files'}[selected] ?? 'Needs attention');
    $('#service-title').textContent = label;
    $('#show-services').textContent = selected ? 'Overview' : 'All services';
    $('#show-services').disabled = !rows && !selected;
    document.title = selected ? label + ' · ' + title : title;
    setup.hidden = !rows || !canEdit(role) || !projection.hidden || !view.coverage_status ||
      !!selected && selected !== 'all' && !group?.rules;
    serviceRows(group, rows, selected, !projection.hidden);
    $('.vehicle-activity').classList.toggle('detail-view', !!selected);
    $('.history-column').hidden = $('.overview-records').hidden = $('.lamp-tools').hidden = !!selected;
    $('#open-work').hidden = !view.open_work_count || !!selected && selected !== 'work';
    $('#active-squawks').hidden = !!selected && selected !== 'squawk';
    $('#coverage').hidden = !!selected && selected !== 'registration';
    $('#last-work').hidden = !!selected && selected !== 'work';
    $('.record-links').hidden = $('#coverage').hidden && $('#last-work').hidden;
    $('#file-history').hidden = selected !== 'files';
    if (selected === 'files' && previous !== selected) loadFiles();
    if (refresh || previous !== selected) {
      subject.replaceChildren();
      subject.hidden = !selected || selected === 'all' || selected === 'files';
      if (!subject.hidden) instrument(subject, vehicle, view, selected);
    }
  }

  function navigate(url, fromName = false) {
    const previous = selected;
    if (url !== location.href) history.pushState(null, '', url);
    showSelection();
    if (fromName) {
      $('#overview').focus({preventScroll: true});
      $('#overview').scrollIntoView({block: 'start'});
    } else if (selected === 'squawk') {
      showSquawks(view.squawks);
    } else if (selected) {
      $('#service-title').focus({preventScroll: true});
      $('.service-selection').scrollIntoView({block: 'nearest'});
    } else {
      const target = [...panel.children].find(link => link.dataset.key === previous) ||
        ({configuration, files}[previous] || $('#show-services'));
      target.focus({preventScroll: true});
      target.scrollIntoView({block: 'nearest'});
    }
  }

  function follow(event) {
    const link = event.target.closest('a');
    if (!link || event.button || event.ctrlKey || event.shiftKey || event.metaKey || event.altKey) return;
    event.preventDefault();
    navigate(link.href, link.classList.contains('home-link'));
  }
  for (const target of [panel, home, $('.vehicle-home'), configuration, files, $('#hold')]) target.onclick = follow;
  window.addEventListener('popstate', () => showSelection(), {signal: pageSignal});

  function render(refresh) {
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.key;
    const links = groups.map(lampLink);
    panel.replaceChildren(...links);
    panel.hidden = toggle.hidden = $('#lamp-format').hidden = false;
    balanceLamps(panel);
    if (focus) links.find(link => link.dataset.key === focus)?.focus({preventScroll: true});
    const n = rows.filter(r => due(r.status)).length;
    const unknown = rows.filter(missingHistory).length;
    const plate = groups.find(item => item.key === 'registration');
    let renewal;
    if (plate.status === 'overdue') renewal = 'Registration overdue';
    else if (plate.status === 'due' || plate.status === 'soon') renewal = 'Registration due ' + calendar(plate.renewBy);
    summary.textContent = join(rows.length ? count(n, 'service') + ' due' : 'No active service reminders',
      unknown && quantity(unknown) + ' unknown', renewal, view.open_work_count && count(view.open_work_count, 'open visit'),
      view.squawks.length && count(view.squawks.length, 'squawk'), calendar(view.as_of));
    showSelection(refresh);
  }

  function show(data, refresh = false) {
    rows = data.reminders;
    groups = lamps(rows, view, data.projected_on);
    render(refresh);
  }

  const load = sectionLoader($('#service-status'), 'service reminders', async ahead => {
    // Supersede the old load as soon as a slider moves, including during
    // the pause before sending the next query.
    const attempt = pending = {};
    let url = path;
    if (ahead) {
      if (!ahead.travel && !ahead.months) return current;
      await new Promise(resolve => setTimeout(resolve, 120));
      if (attempt !== pending || pageSignal.aborted) return;
      if (ahead.travel) url += '&distance=' + ahead.travel + '&unit=' + view.unit;
      if (ahead.months) url += '&months=' + ahead.months;
    }
    const {data} = await read(url);
    if (data.as_of !== view.as_of || data.reminders.some(r => r.reading !== view.reading ||
      r.unit !== view.unit || r.observed_on !== view.observed_on)) {
      throw new Notice('The odometer or workshop day changed. Reload to compare reminders.');
    }
    if (ahead && !sameReminders(current.reminders, data.reminders)) {
      throw new Notice('Service reminders changed. Reload to compare the latest records.');
    }
    return data;
  }, (data, ahead) => {
    const refreshed = !ahead && !!current;
    if (!ahead) {
      current = data;
      toggle.disabled = false;
    }
    show(data, refreshed);
    if (!projection.hidden) {
      outlook.textContent = projectionSummary(view, data, ahead.travel, groups.find(item => item.key === 'registration'));
    }
    return $('#service-title');
  }, () => {
    if (!projection.hidden) {
      show(current);
      outlook.textContent = 'Projection unavailable. Showing recorded status.';
    }
  });

  function adjust() {
    const travel = distance.valueAsNumber;
    const time = months.valueAsNumber;
    $('#travel').textContent = distance.disabled ? 'No reading' : '+' + quantity(travel, view.unit);
    $('#elapsed').textContent = '+' + count(time, 'month');
    distance.setAttribute('aria-valuetext', $('#travel').textContent);
    months.setAttribute('aria-valuetext', $('#elapsed').textContent);
    outlook.textContent = 'Checking projection…';
    load({travel, months: time});
  }

  function switchProjection(on) {
    projection.hidden = !on;
    toggle.setAttribute('aria-expanded', String(on));
    toggle.textContent = on ? 'End projection' : 'Look ahead';
    distance.value = months.value = '0';
    distance.disabled = view.reading == null;
    if (on) {
      render();
      adjust();
      projection.scrollIntoView({block: 'nearest'});
    } else {
      load({travel: 0, months: 0});
      (selected ? $('#service-title') : toggle).focus({preventScroll: true});
    }
  }

  distance.oninput = months.oninput = adjust;
  toggle.onclick = () => switchProjection(projection.hidden);
  $('#end-projection').onclick = () => switchProjection(false);
  $('#show-services').onclick = () => navigate(home.href + (selected ? '' : '#services'));
  if (canEdit(role)) {
    serviceSetup(vehicle, view, () => groups.find(item => item.key === selected), () => {
      toggle.disabled = true;
      load();
    });
  }
  showSelection();
  load();
}
