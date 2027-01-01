export const metricName = name => name.trim().replace(/\s+/g, ' ').toLowerCase();

// Convert only the manufacturer's reference. A gauge reading always keeps
// its own number and unit, regardless of the units printed on the label.
const kPa = {psi: 6.894757293168, bar: 100, kPa: 1};
export function pressureIn(value, from, to) {
  return value * kPa[from] / kPa[to];
}

// Match only named workshop checks. In particular, a lab's copper result
// and a brake fluid test are different observations even with the same unit.
const checks = [
  {key: 'pads', name: 'Brake pad thickness', aliases: ['Brake pad depth', 'Pad thickness', 'Remaining pad thickness'], unit: 'mm', complete: true},
  {key: 'pressure', name: 'Tire pressure', tire: true, complete: true},
  {key: 'durometer', name: 'Tire durometer', aliases: ['Durometer', 'Tire hardness'], tire: true, unit: 'Shore A'},
  {key: 'tread', name: 'Tire tread depth', aliases: ['Tread depth'], tire: true},
  {key: 'moisture', name: 'Brake fluid moisture', aliases: ['Brake fluid water content', 'Brake fluid moisture content'], unit: '%', fluid: true},
  {key: 'copper', name: 'Brake fluid copper', aliases: ['Brake fluid copper content'], unit: 'ppm', fluid: true}
];

// Catalog names help the editor reuse a metric. Only the explicit def_report
// on a reading identifies a vehicle warning or a resolution in the archive.
export const defReports = [
  {def_report: 'empty', label: 'Distance to empty', name: 'DEF range to empty', result_kind: 'numeric'},
  {def_report: 'restriction', label: 'Distance to restriction', name: 'DEF range to restriction', result_kind: 'numeric'},
  {def_report: 'level', label: 'Low level', name: 'DEF level', result_kind: 'numeric', unit: '%'},
  {def_report: 'warning', label: 'Warning without a reading', name: 'DEF warning', result_kind: 'boolean'},
  {def_report: 'refill', label: 'Refill confirmed', name: 'DEF refill', result_kind: 'boolean'},
  {def_report: 'cleared', label: 'Warning cleared', name: 'DEF warning cleared', result_kind: 'boolean'}
];
const def = {key: 'def', name: 'Diesel exhaust fluid (DEF)', aliases: defReports.map(report => report.name)};

const names = check => [check.name, ...(check.aliases || [])].map(metricName);
export const workshopCheck = name => [...checks, def].find(check => names(check).includes(metricName(name)));

// Keep lab panels in the API. Do not hide unrelated shop checks such as
// engine oil pressure or temperature just because they have the same prefix.
const oilTests = new Set([
  'aluminum', 'antifreeze', 'barium', 'boron', 'calcium', 'chromium', 'copper', 'flash point',
  'fuel dilution', 'insolubles', 'iron', 'lead', 'magnesium', 'manganese', 'molybdenum', 'nickel',
  'phosphorus', 'potassium', 'silicon', 'silver', 'sodium', 'tin', 'titanium', 'total base number', 'water', 'zinc'
]);

export function oilAnalysis(name) {
  const label = metricName(name);
  if (!label.startsWith('engine oil ')) return false;
  const test = label.slice('engine oil '.length);
  return oilTests.has(test) || /^(viscosity|analysis)\b/.test(test);
}

function availableChecks(checks, metrics) {
  const choices = [];
  for (const check of checks) {
    // Prefer the canonical name when both it and an older label exist.
    // Never recreate a retired definition or change its result kind.
    const matches = names(check).flatMap(name => metrics.filter(item => metricName(item.name) === name));
    const result_kind = check.result_kind || 'numeric';
    const active = matches.find(item => !item.inactive && item.result_kind === result_kind);
    if (active || !matches.length) choices.push({...check, result_kind, id: active?.id});
  }
  return choices;
}

export function measurementChoices(metrics) {
  const choices = availableChecks(checks, metrics);
  const reports = availableChecks(defReports, metrics);
  if (reports.length) choices.push({...def, reports});
  for (const metric of metrics) {
    if (metric.inactive || oilAnalysis(metric.name)) continue;
    const check = workshopCheck(metric.name);
    if (check === def && reports.some(item => item.id === metric.id)) continue;
    if (check && check !== def && metric.result_kind === 'numeric') continue;
    choices.push(metric);
  }
  return choices;
}

// Normalize typed decimals to JSON number syntax without changing their
// scale. A bare decimal separator, exponent or grouping separator is invalid.
export function decimalToken(input) {
  const match = /^([+-]?)([0-9]*)(?:\.([0-9]+))?$/.exec(input.trim());
  if (!match || (!match[2] && !match[3])) return null;
  const whole = match[2].replace(/^0+/, '') || '0';
  return (match[1] === '-' ? '-' : '') + whole + (match[3] ? '.' + match[3] : '');
}

// Check a normalized decimal without rounding values just above 100.
export function withinHundred(token) {
  const [whole, fraction = ''] = token.split('.');
  return !token.startsWith('-') && (whole.length < 3 || (whole === '100' && !/[1-9]/.test(fraction)));
}

// DEF range and odometer inputs have the same precision limit. Keep the
// original scale for measurement results, including reported zeroes.
export function distanceToken(input) {
  const token = decimalToken(input);
  return token && /^\d{1,10}(?:\.\d{1,4})?$/.test(token) ? token : null;
}

export function odometerValue(input) {
  const token = distanceToken(input);
  // All 14 digits fit. The archive stores four places for every odometer.
  return token == null ? null : Number(token);
}

// Use the quick-entry controls only when they can represent every saved
// result. A lab panel or several points on one wheel need individual rows.
export function correctionMetric(metrics, readings) {
  const [first] = readings;
  const metric = metrics.get(first.metric_id);
  if (!metric || oilAnalysis(metric.name)) return;
  if (readings.length === 1 && first.def_report) {
    const report = defReports.find(item => item.def_report === first.def_report);
    return {...metric, ...report, key: 'def'};
  }
  if (readings.some(r => r.def_report || r.metric_id !== first.metric_id || r.unit !== first.unit ||
      r.point !== first.point || r.notes || r.tire_id)) return;
  const positioned = readings.every(r => r.position) && new Set(readings.map(r => r.position)).size === readings.length;
  if (!positioned && (readings.length !== 1 || first.position != null || first.point != null)) return;
  if (metric.result_kind === 'boolean') return positioned ? undefined : metric;
  // Text fields normalize newlines and trim input on entry. Leave unusual
  // source labels attached to their individual readings unchanged.
  if ([first.point, first.unit].some(s => s != null && (!s || s.trim() !== s || /[\r\n]/.test(s)))) return;
  const check = workshopCheck(metric.name);
  if (check?.key === 'def' || (check?.unit && check.unit !== first.unit)) return;
  if (check?.fluid && positioned) return;
  if (readings.some(r => r.value == null || (r.qualifier != null && !(check?.fluid && ['<', '>'].includes(r.qualifier))))) return;
  if (check && readings.some(r => r.value.startsWith('-') ||
      (['%', 'Shore A'].includes(check.unit) && !withinHundred(r.value)))) return;
  if (check?.key === 'pressure' && (first.point != null || !['psi', 'bar', 'kPa'].includes(first.unit))) return;
  if (check?.key === 'tread' && !['mm', '32nds'].includes(first.unit)) return;
  if (check?.key === 'pads' && !positioned) return;
  return {...check, ...metric, complete: positioned};
}

// Corrections update only the original slots. The grid may display these
// in axle order while the server returns the readings in ID order.
export function correctedReadings(original, changes) {
  const byPosition = new Map(changes.map(r => [r.position, r]));
  return original.map(r => {
    const change = byPosition.get(r.position);
    if (!change) throw new Error('Missing saved position');
    return {...r, ...change};
  });
}
