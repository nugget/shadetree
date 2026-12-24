import {calendar, count, meter, quantity} from './format.js';
import {$, element, read, sectionLoader} from './shell.js';
import {activityRow, disclosure, total} from './activity.js';

function stat(target, label, value, detail, href) {
  const box = $(target);
  box.replaceChildren(element('small', label), element('strong', value), element('small', detail));
  if (href) box.href = href;
}

export function squawk(item, vehicle, outcome) {
  const held = ['restricted', 'grounded'].includes(item.impact) && !(item.released && item.released_by);
  const summary = element('summary', null, 'report-row disclosure');
  const info = element('span');
  if (held) {
    const state = item.impact === 'grounded' ? 'Grounded' : 'Restricted';
    info.append(element('strong', state + (item.closed ? ' · Closed, hold remains' : ''), 'error'));
    info.append(element('span', item.restriction));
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

export function overview(id) {
  const timeline = '/app/vehicle/' + id + '/timeline';
  const status = $('#overview-status');
  $('#squawk-history').href = timeline + '#kind=squawk';
  const load = sectionLoader(status, 'vehicle status and active squawks', () => read('vehicles/' + id + '/overview'), ({data}) => {
    stat('#meter', 'Odometer', meter(data) || 'Unknown', data.observed_on ? calendar(data.observed_on) : 'No clear latest reading');
    stat('#last-work', 'Last completed work', data.last_work_on ? calendar(data.last_work_on) : 'None recorded',
      data.last_work_summary || 'Work records', timeline + '#kind=work');
    const coverage = {current: 'Current', expired: 'Expired', upcoming: 'Upcoming', unknown: 'Incomplete', no_record: 'None recorded'};
    const renewal = data.renew_by ? 'Renew by ' + calendar(data.renew_by) : 'Registration history';
    stat('#coverage', 'Registration', coverage[data.coverage_status] || 'Not tracked', renewal, timeline + '#kind=registration');
    $('#active-count').textContent = '(' + quantity(data.squawks.length) + ')';
    const queue = $('#squawks');
    if (!data.squawks.length) queue.append(element('p', 'No open reports or active holds.', 'muted'));
    else queue.replaceChildren(...data.squawks.map(item => squawk(item, id)));
    return $('#overview');
  });
  load();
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

export function activityLoader(id) {
  const timeline = '/app/vehicle/' + id + '/timeline';
  $('#timeline').href = timeline;
  const status = $('#activity-status');
  return sectionLoader(status, 'recent activity', () => read('vehicles/' + id + '/activity'), ({data}) => {
    const n = total(data.counts);
    const span = historyYears(data.counts, timeline);
    stat('#record-count', 'Activity', count(n, 'record'), span || 'View timeline', timeline);
    const recent = $('#recent-activity');
    recent.replaceChildren(...data.activity.slice(0, 5).map(item => activityRow(item, id)));
    if (!n) recent.append(element('p', 'No activity recorded yet.', 'muted'));
    return $('#timeline');
  });
}
