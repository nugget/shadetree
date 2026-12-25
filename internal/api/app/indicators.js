// Lamp selection groups services for display only. Credits and thresholds
// always come from the schedule, even when two services share a symbol.
export const labels = {
  oil: 'Oil', brakes: 'Brakes', tires: 'Tires', battery: 'Battery', coolant: 'Coolant', air_filter: 'Air filter'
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
export const hasHold = item => ['restricted', 'grounded'].includes(item.impact) && !(item.released && item.released_by);

// Both responses are ordered by vehicle, service and schedule. Every
// recorded field is scalar, including optional credits and lamp masks.
export function sameReminders(current, projected) {
  return current.length === projected.length && current.every((rule, index) => {
    const candidate = projected[index];
    const keys = Object.keys(candidate).filter(key => key !== 'projected_on' && key !== 'projected_status');
    return keys.length === Object.keys(rule).length && keys.every(key => candidate[key] === rule[key]);
  });
}

export function lamps(rules, overview) {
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
      rows.some(r => r.status === 'unknown') ? 'unknown' : rows.length ? 'upcoming' : 'unset';
  }
  result.push({key: 'work', label: 'Work', state: overview.open_work_count ? 'open' : 'idle'});
  const state = overview.squawks.some(hasHold) ? 'hold' : overview.squawks.length ? 'open' : 'idle';
  result.push({key: 'squawk', label: 'Squawks', state});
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
