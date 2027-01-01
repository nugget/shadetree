import {calendar, count, meter, money, quantity} from './format.js';
import {$, element, read, sectionLoader} from './shell.js';
import {activityRow, disclosure, total} from './activity.js';
import {hasHold, recentGroups} from './indicators.js';
import {symbol} from './lamp-panel.js';

function stat(target, label, value, detail, href) {
  const box = $(target);
  box.replaceChildren(element('small', label), element('strong', value), element('small', detail));
  if (href) box.href = href;
}

export function squawk(item, vehicle, outcome) {
  const held = hasHold(item);
  const summary = element('summary', null, 'report-row disclosure');
  const info = element('span');
  if (held) {
    const state = item.impact === 'grounded' ? 'Grounded' : 'Restricted';
    info.append(element('strong', state + (item.closed ? ' · Closed, hold remains' : ''), 'error report-hold'));
    info.append(element('span', item.restriction, 'report-hold'));
  }
  info.append(element('strong', item.summary));
  const due = item.due_on && 'Due ' + calendar(item.due_on);
  const scheduled = item.scheduled_for && 'Scheduled ' + calendar(item.scheduled_for);
  info.append(element('small', [item.status.replaceAll('_', ' '), due, scheduled].filter(Boolean).join(' · ')));
  if (outcome) info.append(element('small', 'Visit outcome'), element('span', outcome, 'entry'));
  summary.append(info);
  return disclosure({kind: 'squawk', id: item.id, day: item.observed_on, at: item.observed_at,
    recorded_at: item.added, reading_id: item.odometer_reading_id}, vehicle, summary);
}

export function showMeter(data) {
  const current = $('#meter');
  const odo = element('abbr', 'ODO', 'odo');
  odo.title = 'Odometer';
  current.replaceChildren(odo, element('strong', meter(data) || 'Unknown'),
    element('small', data.observed_on ? 'Recorded ' + calendar(data.observed_on) : 'No clear odometer reading'));
  $('#ownership').hidden = true;
  if (data.distance_owned != null || data.acquired_on) {
    const ownership = $('#ownership');
    ownership.hidden = false;
    const since = element('small', 'Since acquisition');
    if (data.acquired_on) since.append(element('span', ' · ' + data.acquired_on.slice(0, 4), 'acquired-year'));
    ownership.replaceChildren(element('strong', quantity(data.distance_owned, data.unit) || 'Unknown'), since);
  }
}

export function overview(id, show) {
  const timeline = '/app/vehicle/' + id + '/timeline';
  const status = $('#overview-status');
  const load = sectionLoader(status, 'vehicle status and active squawks', () => read('vehicles/' + id + '/overview'), ({data}) => {
    $('#meter').href = timeline;
    showMeter(data);
    const holds = data.squawks.filter(hasHold);
    if (holds.length) {
      const hold = $('#hold');
      hold.hidden = false;
      for (const item of holds) {
        const line = element('span');
        const state = item.impact === 'grounded' ? 'Grounded' : 'Restricted';
        line.append(element('strong', state + (item.closed ? ' · Closed, hold remains' : '')), ' · ' + item.restriction);
        hold.append(line);
      }
    }
    show(data);
    return $('#overview');
  });
  load();
}

export function overviewDetails(id, data) {
  const timeline = '/app/vehicle/' + id + '/timeline';
  $('#squawk-history').href = timeline + '#kind=squawk';
  recordedCosts(data.recorded_costs, timeline);
  $('.service-panel').hidden = false;
  stat('#last-work', 'Last completed work', data.last_work_on ? calendar(data.last_work_on) : 'None recorded',
    data.last_work_summary || 'Work records', timeline + '#kind=work');
  const coverage = {current: 'Current', expired: 'Expired', upcoming: 'Upcoming', unknown: 'Incomplete', no_record: 'None recorded'};
  const renewal = data.renew_by ? 'Renew by ' + calendar(data.renew_by) : 'Registration history';
  stat('#coverage', 'Registration', coverage[data.coverage_status] || 'Not tracked', renewal, timeline + '#kind=registration');
  $('#active-count').textContent = '(' + quantity(data.squawks.length) + ')';
  const queue = $('#squawks');
  if (!data.squawks.length) queue.append(element('p', 'No open reports or active holds.', 'muted'));
  else queue.replaceChildren(...data.squawks.map(item => squawk(item, id)));
}

function recordedCosts(costs, timeline) {
  const list = $('#costs');
  if (!costs?.length) {
    list.append(element('p', 'No recorded costs yet.', 'muted'));
    return;
  }
  const totals = [];
  for (const row of costs) {
    if (!row.currency) {
      list.append(element('small', count(row.records, 'record') + ' excluded for missing price or currency.'));
      continue;
    }
    const group = element('div');
    totals.push(money(row.recorded_total, row.currency));
    const total = element('div', null, 'row');
    total.append(element('strong', money(row.recorded_total, row.currency)), element('small', count(row.records, 'record')));
    group.append(total);
    for (const [key, label] of [['work', 'Completed work'], ['fuel', 'Fuel'], ['registration', 'Registration'], ['expense', 'Other expenses']]) {
      const value = row[key + '_total'];
      if (value == null) continue;
      const link = element('a', null, 'row');
      link.href = timeline + '#kind=' + key;
      link.append(element('span', label), element('span', money(value, row.currency)));
      group.append(link);
    }
    list.append(group);
  }
  $('#cost-summary strong').textContent = totals.join(' · ') || 'Unpriced records';
  $('#cost-summary').hidden = false;
}

function historyYears(counts, timeline) {
  const years = new Map();
  for (const {year, count} of counts) years.set(year, (years.get(year) || 0) + count);
  const peak = Math.max(...years.values());
  const nav = $('#years');
  nav.replaceChildren();
  const ordered = [...years.keys()].filter(y => y !== 'undated').sort().reverse();
  const span = ordered.length > 1 ? ordered.at(-1) + '–' + ordered[0] : ordered[0];
  if (years.has('undated')) ordered.push('undated');
  for (const year of ordered) {
    const size = years.get(year);
    const label = year === 'undated' ? 'Undated' : year;
    const link = element('a', label + ' ');
    link.href = timeline + '#year=' + year;
    const bar = element('span');
    bar.style.width = 100 * size / peak + '%';
    const number = element('strong', quantity(size));
    link.setAttribute('aria-label', label + ', ' + count(size, 'record'));
    link.append(bar, number);
    nav.append(link);
  }
  $('#added').href = timeline + '#sort=added';
  $('.by-year').hidden = !years.size;
  return span;
}

export function activityLoader(id, actions) {
  const timeline = '/app/vehicle/' + id + '/timeline';
  $('#recent-timeline').href = timeline;
  const status = $('#activity-status');
  const recent = $('#recent-activity');
  const path = 'vehicles/' + id + '/activity';
  let chosen = false;
  const load = sectionLoader(status, 'recent activity', async kind => {
    const {data} = await read(path + (kind ? '?kind=' + kind : ''));
    if (kind && !chosen && !data.activity.length && total(data.counts)) {
      return {data: (await read(path)).data, kind: ''};
    }
    return {data, kind};
  }, ({data, kind}) => {
    $('input[name=recent][value="' + kind + '"]').checked = true;
    const n = total(data.counts);
    const span = historyYears(data.counts, timeline);
    stat('#record-count', 'Activity', count(n, 'record'), span || 'View timeline', timeline);
    recent.replaceChildren(...recentGroups(data.activity).map(items => recentRow(items, id, actions)));
    if (!data.activity.length) {
      recent.append(element('p', n && kind ? 'No work recorded yet.' : 'No activity recorded yet.', 'muted'));
    }
    return $('#recent-timeline');
  });
  const refresh = () => load($('input[name=recent]:checked').value);
  for (const radio of document.querySelectorAll('input[name=recent]')) {
    radio.onchange = () => {
      chosen = true;
      recent.replaceChildren();
      refresh();
    };
  }
  return refresh;
}

function recentRow(items, id, actions) {
  const first = items[0];
  const key = {measurement: 'odometer', wheels: 'tires', expense: 'logbook'}[first.kind] || first.kind;
  const row = element('div', null, 'recent-row');
  row.append(symbol(key));
  if (items.length === 1) {
    row.append(activityRow(first, id, actions));
    return row;
  }
  const group = element('details');
  const summary = element('summary', null, 'disclosure fill-group');
  summary.append(element('strong', count(items.length, 'fillup')),
    element('small', calendar(items.at(-1).day) + ' – ' + calendar(first.day)));
  group.append(summary, ...items.map(item => activityRow(item, id, actions)));
  row.append(group);
  return row;
}
