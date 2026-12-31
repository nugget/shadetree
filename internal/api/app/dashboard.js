import {calendar, count, quantity} from './format.js';
import {coming, due, indicator, lampRows, lamps, missingHistory, sameReminders, symbol} from './indicators.js';
import {refreshWheelNames} from './activity.js';
import {fileThumbnails} from './media.js';
import {showMeter} from './overview.js';
import {measurementEditor} from './measurement.js';
import {wheelEditor} from './wheel-editor.js';
import {workQueue} from './start-work.js';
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
  link.href = '#lamp=' + encodeURIComponent(lamp.slug);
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

function showOpenWork(view) {
  const link = $('#open-work');
  if (!view.open_work_count) return;
  link.hidden = false;
  link.href = view.open_work_count === 1 ? '/app/work/' + view.open_work_id : '#lamp=work';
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

export function dashboard(vehicle, view, role, loadFiles, recentActivity) {
  const jobs = workQueue(vehicle, view, role);
  const panel = $('#lamps');
  const toggle = $('#look-ahead');
  const projection = $('#projection');
  const months = $('#months');
  const distance = $('#distance');
  const setup = $('#manage-services');
  const all = $('#all-services');
  const outlook = $('#outlook');
  const path = 'service-reminders?vehicle_id=' + vehicle.id;
  let selected, current, rows, pending;
  // The banner and active holds are usable during a reminder outage.
  // Wait for the schedules before deciding a custom lamp has disappeared.
  let groups = lamps([], view);
  showOpenWork(view);
  lampFormat(panel);

  const title = document.title;
  const subject = $('#subject');
  const configuration = $('#configuration-link');
  const files = $('#files-link');
  const home = $('#vehicle');

  function refreshEquipment() {
    if (selected === 'tires' || selected === 'configuration') showSelection(true);
  }

  // A checkpoint may change the display unit. Use the new meter for
  // mileage and the next change, even if the reminders load slowly.
  const reloadMeter = sectionLoader($('#meter-refresh'), 'updated odometer',
    () => read('vehicles/' + vehicle.id + '/overview'), ({data}) => {
      for (const key of ['reading', 'unit', 'observed_on', 'as_of']) view[key] = data[key];
      showMeter(data);
      refreshEquipment();
      load(null, true);
      return $('#meter');
    }, refreshEquipment);
  function meterChanged() {
    recentActivity();
    if (!projection.hidden) switchProjection(false);
    toggle.disabled = true;
    if (selected === 'tires' || selected === 'configuration') {
      fileThumbnails.clear(subject);
      subject.replaceChildren();
    }
    reloadMeter();
  }
  const editor = canEdit(role) && wheelEditor(view, () => {
    refreshWheelNames();
    meterChanged();
  });

  function showSelection(refresh = false) {
    const previous = selected;
    const slug = new URLSearchParams(location.hash.slice(1)).get('lamp');
    const group = groups.find(item => item.slug === slug);
    selected = group?.key ?? ({'#configuration': 'configuration', '#services': 'all', '#originals': 'files'}[location.hash]);
    if (rows && slug && !group) history.replaceState(null, '', home.href);
    for (const link of [...panel.children, configuration]) {
      if ((link.dataset.key || 'configuration') === selected) link.setAttribute('aria-current', 'page');
      else link.removeAttribute('aria-current');
    }
    const label = selected === 'tires' ? 'Wheels and Tires' :
      group?.label || {all: 'All services', configuration: 'Configuration', files: 'Original files'}[selected];
    $('.service-selection').hidden = !selected;
    $('#service-title').textContent = label || '';
    document.title = selected ? label + ' · ' + title : title;
    const rules = rows && (selected === 'all' ? rows : group?.rules);
    setup.hidden = !rules || !canEdit(role) || !projection.hidden || !view.coverage_status;
    setup.textContent = selected === 'tires' ? 'Service setup' : 'Set up';
    serviceRows(selected === 'tires' && !rules?.length ? null : rules, !!group);
    $('.vehicle-activity').classList.toggle('detail-view', !!selected);
    $('.history-column').hidden = $('.overview-records').hidden = $('.lamp-tools').hidden = !!selected;
    $('#open-work').hidden = !view.open_work_count || !!selected;
    $('#work-queue').hidden = selected !== 'work';
    $('#start-work').hidden = !canEdit(role) || !projection.hidden;
    if (selected === 'work' && previous !== selected) jobs();
    $('#active-squawks').hidden = !!selected && selected !== 'squawk';
    $('#coverage').hidden = !!selected && selected !== 'registration';
    $('#last-work').hidden = !!selected && selected !== 'work';
    $('.record-links').hidden = $('#coverage').hidden && $('#last-work').hidden;
    $('#file-history').hidden = selected !== 'files';
    if (selected === 'files' && previous !== selected) loadFiles();
    if (refresh || previous !== selected) {
      fileThumbnails.clear(subject);
      subject.replaceChildren();
      subject.hidden = !selected || selected === 'all' || selected === 'files';
      if (!subject.hidden) instrument(subject, vehicle, view, selected, projection.hidden && editor);
    }
  }

  function navigate(url, fromName = false) {
    const previous = selected;
    if (url !== location.href) history.pushState(null, '', url);
    showSelection();
    if (fromName) {
      $('#overview').focus({preventScroll: true});
      // Restore the page's own top spacing, including any guest notice.
      window.scrollTo(0, 0);
    } else if (selected === 'squawk') {
      showSquawks(view.squawks);
    } else if (selected) {
      $('#service-title').focus({preventScroll: true});
      $('.service-selection').scrollIntoView({block: 'nearest'});
    } else {
      const source = [...panel.children].find(link => link.dataset.key === previous) ||
        {configuration, files, all}[previous];
      const target = !source || source.hidden ? home : source;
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
  for (const target of [panel, home, $('.vehicle-home'), configuration, files, all, $('#hold')]) target.onclick = follow;
  if (view.open_work_count > 1) $('#open-work').onclick = follow;
  window.addEventListener('popstate', () => showSelection(), {signal: pageSignal});

  function render(refresh) {
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.key;
    const links = groups.map(lampLink);
    panel.replaceChildren(...links);
    panel.hidden = all.hidden = toggle.hidden = $('#lamp-format').hidden = false;
    balanceLamps(panel);
    if (focus) links.find(link => link.dataset.key === focus)?.focus({preventScroll: true});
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
  }, (data, ahead, meterOnly) => {
    // Equipment already reloaded after the save. Keep the new controls
    // and their focus intact when the reminder response catches up.
    const refreshed = !ahead && !!current && !meterOnly;
    if (!ahead) {
      current = data;
      toggle.disabled = false;
    }
    show(data, refreshed);
    if (!projection.hidden) {
      outlook.textContent = projectionSummary(view, data, ahead.travel, groups.find(item => item.key === 'registration'));
    }
    return selected ? $('#service-title') : projection.hidden ? all : outlook;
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
      render(selected === 'tires');
      adjust();
      projection.scrollIntoView({block: 'nearest'});
    } else {
      if (selected === 'tires') showSelection(true);
      load({travel: 0, months: 0});
      (selected ? $('#service-title') : toggle).focus({preventScroll: true});
    }
  }

  distance.oninput = months.oninput = adjust;
  toggle.onclick = () => switchProjection(projection.hidden);
  $('#end-projection').onclick = () => switchProjection(false);
  const overview = $('#back-to-overview');
  overview.href = home.href;
  overview.onclick = follow;
  if (canEdit(role)) {
    measurementEditor(vehicle, {view, saved({reading}) {
      if (reading) meterChanged();
      else recentActivity();
    }});
    serviceSetup(vehicle, view, () => groups.find(item => item.key === selected), () => {
      toggle.disabled = true;
      load();
    });
  }
  showSelection();
  load();
}
