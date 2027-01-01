import {calendar, quantity} from './format.js';
import {defReports} from './measurement-values.js';

export const vehiclePath = (id, slug) => '/app/vehicle/' + id + '/' + encodeURIComponent(slug);
const squawk = {key: 'squawk', label: 'Squawks'};
export const wheelsLamp = {
  key: 'tires', label: 'Wheels', slug: 'wheels', heading: 'Wheels and Tires',
  equipment: 'inventory', history: {kind: 'wheels', label: 'Wheel changes'}
};

// Lamp selection groups services for display only. Credits and thresholds
// always come from the schedule, even when two services share a symbol.
const serviceLamps = [
  {key: 'oil', label: 'Oil'},
  {key: 'brakes', label: 'Brakes'},
  wheelsLamp,
  {key: 'battery', label: 'Battery'},
  {key: 'coolant', label: 'Coolant'},
  {key: 'air_filter', label: 'Air filter'}
];
export const labels = Object.fromEntries(serviceLamps.map(item => [item.key, item.label]));

export const indicator = rule => rule.indicator_png ? rule.service_id : rule.indicator || 'service';
export const due = state => state === 'due' || state === 'overdue';
export const coming = rule => !due(rule.status) && due(rule.projected_status);
export const missingHistory = rule => rule.status === 'unknown' && !rule.within_first_interval;
export const hasHold = item => ['restricted', 'grounded'].includes(item.impact) && !(item.released && item.released_by);

// Fill the fewest rows with equal columns. A short final row leaves its
// last cells empty so each lamp lines up with the one above it.
export function lampColumns(count, capacity) {
  const rows = Math.ceil(count / capacity);
  return Math.ceil(count / rows);
}

// Keep Work and Squawks at the top right in both visual and tab order.
export function foldedPrimary(lamps) {
  const first = lamp => ['details', 'timeline', 'work', 'squawk'].includes(lamp.key);
  return [...lamps.filter(first), ...lamps.filter(lamp => !first(lamp))];
}

// Both responses are ordered by vehicle, service and schedule. Every
// recorded field is scalar, including optional credits and lamp masks.
export function sameReminders(current, projected) {
  return current.length === projected.length && current.every((rule, index) => {
    const candidate = projected[index];
    const keys = Object.keys(candidate).filter(key => key !== 'projected_status' && key !== 'projected_history_gap');
    return keys.length === Object.keys(rule).length && keys.every(key => candidate[key] === rule[key]);
  });
}

export const stateLabels = {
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

// Status describes the records at each point in time. State is what the
// driver sees. An existing warning stays lit when looking ahead.
function lamp(definition, status, projected_status = status) {
  const state = due(status) ? 'due' : status === 'soon' ? 'soon' :
    due(projected_status) || projected_status === 'soon' ? 'future' : projected_status;
  const mark = state === 'future' ? '+' : state === 'unknown' ? '?' : '';
  const explanation = state === 'unknown' && status !== 'unknown' ? 'Check history at projection' : stateLabels[state];
  return {icon: definition.key, ...definition, status, projected_status, state, mark,
    title: join(definition.label, explanation)};
}

// A linked visit can include closed reports. An unreleased hold outranks
// every other report, including those on later pages.
export function squawkState(reports, previous = 'idle') {
  if (previous === 'hold' || reports.some(hasHold)) return 'hold';
  return previous === 'open' || reports.some(item => !item.closed) ? 'open' : 'idle';
}

export function workLamps(squawkStatus) {
  return [
    lamp({key: 'job', icon: 'work', label: 'Work record', controls: 'job', slug: 'record'}),
    lamp({key: 'journal', label: 'Activity', controls: 'activity', slug: ''}),
    lamp({key: 'photos', label: 'Photos & files', controls: 'photos', slug: 'photos'}),
    lamp({key: 'odometer', label: 'Measurements', controls: 'odometer', slug: 'measurements'}),
    lamp({...squawk, controls: 'squawk', slug: 'squawks'}, squawkStatus === 'idle' ? undefined : squawkStatus)
  ];
}

// Use the confirmed renewal deadline even when a sticker leaves today's
// coverage uncertain. ISO calendar days compare independently of browser time.
export function registrationLamp(view, projectedOn) {
  const deadline = Date.parse(view.renew_by);
  const warning = view.remind_on ? Date.parse(view.remind_on) :
    deadline - (view.registration_warning_days ?? 30) * 86400000;
  function status(day) {
    if (!view.renew_by) return view.coverage_status === 'unknown' ? 'unknown' : 'unset';
    if (day >= view.renew_by) return day === view.renew_by ? 'due' : 'overdue';
    return Date.parse(day) >= warning ? 'soon' : 'upcoming';
  }
  const plate = lamp({key: 'registration', label: 'Registration', renewBy: view.renew_by,
    history: {kind: 'registration', label: 'Registration terms'}}, status(view.as_of), status(projectedOn ?? view.as_of));
  plate.title = join('Vehicle registration', registrationLabel(plate));
  return plate;
}

export function defDescription(report) {
  const type = defReports.find(item => item.def_report === report.kind);
  return join(type.label, quantity(report.value, report.reported_unit));
}

// Both inputs fit in 14 digits at four decimal places. Compare in integer
// tenths of a micrometre (10^-10 km) so a converted endpoint cannot move
// across a slider step when rounded for display.
const scale = {mi: 1609344n, km: 1000000n};
const distance = (value, unit) => BigInt(Math.round(value * 10000)) * scale[unit];
function displayDistance(value, unit) {
  const amount = Number(value) / Number(scale[unit]) / 10000;
  return amount > 0 && amount < 0.0001 ? '<' + quantity(0.0001, unit) : quantity(amount, unit);
}

// The entry preview and the lamp use the same limit in the odometer's unit.
export function defLimit(report) {
  const start = distance(report.reading, report.unit);
  const limit = start + distance(report.value, report.reported_unit);
  return {start, limit, endpoint: displayDistance(limit, report.unit)};
}

function defEstimate(view, travel) {
  const report = view.def_report;
  if (!['empty', 'restriction'].includes(report.kind)) return {reason: 'The vehicle did not report a distance.'};
  if (report.reading == null) return {reason: 'This report has no matching odometer reading.'};
  const {start, limit, endpoint} = defLimit(report);
  if (view.reading == null || view.observed_on < report.observed_on) return {endpoint, reason: 'No clear current odometer reading.'};
  const current = distance(view.reading, view.unit);
  if (current < start) return {endpoint, reason: 'The current odometer is below the reading at the warning.'};
  const left = limit - current;
  const remaining = displayDistance(left > 0n ? left : 0n, view.unit);
  if (left <= 0n) return {endpoint, remaining, comparison: 'Estimated limit reached'};
  const trip = distance(travel, view.unit);
  if (trip >= left) {
    return {endpoint, remaining, comparison: 'Trip reaches the estimated limit', crossing: true};
  }
  const after = displayDistance(left - trip, view.unit);
  return {endpoint, remaining, comparison: travel ? after + ' left after trip' : remaining + ' remaining'};
}

function defLamp(view, travel) {
  const report = view.def_report;
  const active = !['refill', 'cleared'].includes(report.kind);
  const result = lamp({key: 'def', label: 'DEF', heading: 'Diesel exhaust fluid', report}, active ? 'open' : 'idle');
  result.title = join('DEF', active && 'Vehicle warning', defDescription(report));
  if (active) {
    result.estimate = defEstimate(view, travel);
    result.outlook = join('DEF', result.estimate.comparison || 'Distance estimate unavailable');
    result.title = join(result.title, result.estimate.comparison);
  }
  return result;
}

// A custom lamp keeps its service ID for credits. Only its link uses the
// name. Reserve optional destinations even when they aren't currently shown.
function nameLampLinks(id, panel) {
  const reserved = new Set(['service', 'def', 'services', 'edit', 'schedule']);
  const custom = new Map();
  for (const lamp of panel) {
    if (!lamp.png) {
      lamp.slug ??= lamp.key;
      reserved.add(lamp.slug);
      continue;
    }
    const words = lamp.label.toLowerCase().normalize().match(/[\p{L}\p{N}][\p{L}\p{M}\p{N}]*/gu);
    const slug = words?.join('_') || 'custom';
    if (!custom.has(slug)) custom.set(slug, []);
    custom.get(slug).push(lamp);
  }
  // Number every ambiguous name in service ID order, independent of which
  // schedule came first. A hyphen cannot occur in a name-derived slug.
  for (const [slug, matches] of custom) {
    const numbered = matches.length > 1 || reserved.has(slug);
    matches.sort((a, b) => a.key < b.key ? -1 : a.key > b.key ? 1 : 0);
    matches.forEach((lamp, i) => { lamp.slug = numbered ? slug + '-' + (i + 1) : slug; });
  }
  for (const lamp of panel) lamp.href = vehiclePath(id, lamp.slug);
}

function serviceStatus(rules, projected = false) {
  if (!rules.length) return 'unset';
  if (rules.some(rule => due(rule.status) || (projected && coming(rule)))) return 'due';
  if (rules.some(rule => missingHistory(rule) || (projected && rule.projected_history_gap))) return 'unknown';
  return 'upcoming';
}

function serviceLamp(group) {
  // Owner and manufacturer schedules can both point to one service.
  // Only today's due rules suggest work, regardless of the projection.
  const rules = group.rules.filter(rule => due(rule.status));
  const suggestedWork = rules.length ? {
    services: new Map(rules.map(rule => [rule.service_id, rule.service_name])),
    milestones: rules.some(rule => rule.schedule_kind === 'fixed' || rule.schedule_kind === 'one_time')
  } : null;
  return lamp({...group, controls: 'reminders', suggestedWork},
    serviceStatus(group.rules), serviceStatus(group.rules, true));
}

// The reference destinations share the vehicle panel with the two live
// queues. Dedicated pages keep their own filters and pagination.
function primaryLamps(work, squawks) {
  return [
    {key: 'details', id: 'details-link', label: 'Details', heading: 'Vehicle details', equipment: 'current'},
    {key: 'fuel', id: 'fuel-link', label: 'Fuel', page: true},
    {key: 'costs', id: 'costs-link', label: 'Costs', heading: 'Recorded costs'},
    {key: 'timeline', id: 'timeline', label: 'Timeline', icon: 'journal', page: true},
    {key: 'files', id: 'files-link', label: 'Files', heading: 'Original files'},
    {key: 'logbook', id: 'logbook-link', label: 'Logbook'}
  ].map(item => ({icon: item.key, title: item.heading || item.label, ...item})).concat(work, squawks);
}

// Before the reminder request completes, the other instruments and known
// destinations still work. An empty response confirms there are no rules.
export function vehicleInstruments(vehicleID, overview, {reminders, projected_on} = {}, travel = 0) {
  const groups = new Map(serviceLamps.map(item => [item.key, {...item, rules: []}]));
  for (const rule of reminders || []) {
    const key = indicator(rule);
    if (!groups.has(key)) {
      groups.set(key, {key, label: rule.indicator_png ? rule.service_name : 'Service', png: rule.indicator_png, rules: []});
    }
    groups.get(key).rules.push(rule);
  }
  const plate = registrationLamp(overview, projected_on);
  const work = lamp({key: 'work', label: 'Work', history: {kind: 'work', label: 'Recent work'}},
    overview.in_progress_work_count ? 'open' : 'idle');
  work.title = join('Work', work.state === 'open' ? 'In progress' : 'None in progress');
  const squawks = lamp({...squawk, slug: 'squawks', history: {kind: 'squawk', label: 'Report history'}},
    squawkState(overview.squawks));
  squawks.title = join(squawks.title, squawks.state === 'idle' ? 'View history' : 'Show active squawks');
  if (squawks.state !== 'idle') squawks.controls = 'active-squawks';
  const lamps = [...groups.values()].map(serviceLamp);
  const def = overview.def_report && defLamp(overview, travel);
  if (def) lamps.push(def);
  lamps.push(plate);
  const primary = primaryLamps(work, squawks);
  nameLampLinks(vehicleID, [...primary, ...lamps]);
  return {lamps, primary, work, squawks, reminders, outlook: reminders && projectionSummary(reminders, plate, def)};
}

// A shared symbol may be lit already when a second service comes due.
// Preserve the individual schedules and their ordering in the summary.
function projectionSummary(reminders, plate, def) {
  const names = reminders.filter(coming).map(r => r.service_name);
  const gaps = reminders.filter(r => r.projected_history_gap).map(r => r.service_name);
  const renewal = plate.renewBy && calendar(plate.renewBy);
  let reminder;
  if (coming(plate)) names.push('Registration (' + renewal + ')');
  else if (plate.state === 'future') reminder = 'Registration reminder · Renew by ' + renewal;
  else if (!reminders.length && renewal) {
    reminder = plate.status === 'overdue' ? 'Registration overdue · ' + renewal : 'Registration due ' + renewal;
  }
  let deadlines;
  if (names.length) deadlines = 'Newly due · ' + names.join(', ');
  else if (reminders.length && !reminder && !gaps.length && !def?.estimate?.crossing) deadlines = 'No additional deadlines reached';
  return join(def?.outlook, deadlines, reminder, gaps.length && 'Check history · ' + gaps.join(', '),
    !reminders.length && 'No active service reminders');
}

// Group only consecutive fillups on the loaded page. The timeline retains
// every record, including any continuation beyond this page.
export function recentGroups(items, limit = 6) {
  const groups = [];
  for (const item of items) {
    const last = groups.at(-1);
    if (item.kind === 'fuel' && last?.[0].kind === 'fuel') last.push(item);
    else if (groups.length < limit) groups.push([item]);
    else break;
  }
  return groups;
}

// Compare consecutive completions of the same service, even when several
// services share a lamp. A tie at either end leaves the order ambiguous.
// A page boundary can split a day, so wait for that day's remaining rows.
export function serviceIntervals(credits, more) {
  const earlier = new Map();
  const days = new Map();
  const result = new Map();
  for (const row of credits) {
    const key = row.service_id + row.completed_on;
    days.set(key, (days.get(key) || 0) + 1);
  }
  for (let i = credits.length - 1; i >= 0; i--) {
    const row = credits[i];
    const prior = earlier.get(row.service_id);
    const unique = days.get(row.service_id + row.completed_on) === 1;
    earlier.set(row.service_id, unique ? row : null);
    if (!unique || !prior || (more && prior.completed_on === credits.at(-1).completed_on)) continue;
    const daysApart = (Date.parse(row.completed_on) - Date.parse(prior.completed_on)) / 86400000;
    const comparable = row.reading != null && prior.reading != null && row.unit === prior.unit &&
      row.reading >= prior.reading && row.observed_on > prior.observed_on &&
      row.reading_origin !== 'synthetic' && prior.reading_origin !== 'synthetic';
    result.set(row, {days: daysApart, distance: comparable ? row.reading - prior.reading : null});
  }
  return result;
}
