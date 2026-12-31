// Lamp selection groups services for display only. Credits and thresholds
// always come from the schedule, even when two services share a symbol.
export const labels = {
  oil: 'Oil', brakes: 'Brakes', tires: 'Wheels', battery: 'Battery', coolant: 'Coolant', air_filter: 'Air filter'
};

export function symbol(key, png) {
  if (png) {
    const mask = document.createElement('span');
    mask.className = 'custom-symbol';
    mask.style.maskImage = 'url("data:image/png;base64,' + png + '")';
    mask.setAttribute('aria-hidden', 'true');
    return mask;
  }
  const icons = document.querySelector('#dashboard-icons').content;
  return icons.querySelector('[data-symbol="' + key + '"]').cloneNode(true);
}

export const indicator = rule => rule.indicator_png ? rule.service_id : rule.indicator || 'service';
export const due = state => state === 'due' || state === 'overdue';
export const coming = rule => !due(rule.status) && due(rule.projected_status);
export const missingHistory = rule => rule.status === 'unknown' && !rule.within_first_interval;
export const hasHold = item => ['restricted', 'grounded'].includes(item.impact) && !(item.released && item.released_by);

// Use the fewest rows that fit, giving the first rows any extra lamps.
export function lampRows(count, capacity) {
  const rows = Math.ceil(count / capacity);
  const size = Math.floor(count / rows);
  const extra = count % rows;
  return Array.from({length: rows}, (_, index) => size + (index < extra ? 1 : 0));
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

// Use the confirmed renewal deadline even when a sticker leaves today's
// coverage uncertain. ISO calendar days compare independently of browser time.
export function registrationLamp(view, projectedOn) {
  const lamp = {key: 'registration', label: 'Registration', renewBy: view.renew_by};
  if (!view.renew_by) {
    lamp.state = view.coverage_status === 'unknown' ? 'unknown' : 'unset';
    return lamp;
  }
  const deadline = Date.parse(view.renew_by);
  const warning = view.remind_on ? Date.parse(view.remind_on) :
    deadline - (view.registration_warning_days ?? 30) * 86400000;
  function status(day) {
    if (day >= view.renew_by) return day === view.renew_by ? 'due' : 'overdue';
    return Date.parse(day) >= warning ? 'soon' : 'upcoming';
  }
  lamp.status = status(view.as_of);
  lamp.projected_status = status(projectedOn ?? view.as_of);
  lamp.state = due(lamp.status) ? 'due' : lamp.status === 'soon' ? 'soon' :
    lamp.projected_status !== lamp.status ? 'future' : 'upcoming';
  return lamp;
}

// A custom lamp keeps its service ID for credits. Only its link uses the
// name. Reserve the wrench even on vehicles where it isn't currently shown.
function nameLampLinks(panel) {
  const reserved = new Set(['service']);
  const custom = new Map();
  for (const lamp of panel) {
    if (!lamp.png) {
      lamp.slug = lamp.key === 'tires' ? 'wheels' : lamp.key;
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
}

export function lamps(rules, overview, projectedOn) {
  const groups = new Map(Object.entries(labels).map(([key, label]) => [key, {key, label, rules: []}]));
  for (const rule of rules) {
    const key = indicator(rule);
    if (!groups.has(key)) {
      groups.set(key, {key, label: rule.indicator_png ? rule.service_name : 'Service', png: rule.indicator_png, rules: []});
    }
    groups.get(key).rules.push(rule);
  }
  const result = [...groups.values()];
  for (const lamp of result) {
    const rows = lamp.rules;
    lamp.state = rows.some(r => due(r.status)) ? 'due' : rows.some(coming) ? 'future' :
      rows.some(r => missingHistory(r) || r.projected_history_gap) ? 'unknown' : rows.length ? 'upcoming' : 'unset';
  }
  result.push(registrationLamp(overview, projectedOn));
  result.push({key: 'work', label: 'Work', state: overview.open_work_count ? 'open' : 'idle'});
  const state = overview.squawks.some(hasHold) ? 'hold' : overview.squawks.length ? 'open' : 'idle';
  result.push({key: 'squawk', label: 'Squawks', state});
  nameLampLinks(result);
  return result;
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
