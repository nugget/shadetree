export const metricName = name => name.trim().replace(/\s+/g, ' ').toLowerCase();

// Match only named workshop checks. In particular, a lab's copper result
// and a brake fluid test are different observations even with the same unit.
const checks = [
  {key: 'pads', name: 'Brake pad thickness', aliases: ['Brake pad depth', 'Pad thickness', 'Remaining pad thickness'], unit: 'mm', four: true},
  {key: 'pressure', name: 'Tire pressure', unit: 'psi', four: true},
  {key: 'durometer', name: 'Tire durometer', aliases: ['Durometer', 'Tire hardness'], unit: 'Shore A'},
  {key: 'moisture', name: 'Brake fluid moisture', aliases: ['Brake fluid water content', 'Brake fluid moisture content'], unit: '%', fluid: true},
  {key: 'copper', name: 'Brake fluid copper', aliases: ['Brake fluid copper content'], unit: 'ppm', fluid: true}
];

const names = check => [check.name, ...(check.aliases || [])].map(metricName);
export const workshopCheck = name => checks.find(check => names(check).includes(metricName(name)));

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

export function measurementChoices(metrics) {
  const choices = [];
  for (const check of checks) {
    // Prefer the canonical name when both it and an older label exist.
    // Never recreate a retired definition or change its result kind.
    const matches = names(check).flatMap(name => metrics.filter(item => metricName(item.name) === name));
    const active = matches.find(item => !item.inactive && item.result_kind === 'numeric');
    if (active || !matches.length) choices.push({...check, result_kind: 'numeric', id: active?.id});
  }
  for (const metric of metrics) {
    if (metric.inactive || oilAnalysis(metric.name)) continue;
    if (metric.result_kind === 'numeric' && workshopCheck(metric.name)) continue;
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

export function odometerValue(input) {
  const token = decimalToken(input);
  if (!token || !/^\d{1,10}(?:\.\d{1,4})?$/.test(token)) return null;
  // All 14 digits fit. The archive stores four places for every odometer.
  return Number(token);
}
