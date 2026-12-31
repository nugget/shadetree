// Normalize typed decimals to JSON number syntax without changing their
// scale. A bare decimal separator, exponent or grouping separator is invalid.
export function decimalToken(input) {
  const match = /^([+-]?)([0-9]*)(?:\.([0-9]+))?$/.exec(input.trim());
  if (!match || (!match[2] && !match[3])) return null;
  const whole = match[2].replace(/^0+/, '') || '0';
  return (match[1] === '-' ? '-' : '') + whole + (match[3] ? '.' + match[3] : '');
}

export function odometerValue(input) {
  const token = decimalToken(input);
  if (!token || !/^\d{1,10}(?:\.\d{1,4})?$/.test(token)) return null;
  // All 14 digits fit. The archive stores four places for every odometer.
  return Number(token);
}
