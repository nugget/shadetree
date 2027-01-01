import {quantity} from './format.js';
import {pressureIn} from './measurement-values.js';
import {field} from './records.js';
import {$, pageSignal, read, sectionLoader} from './shell.js';

function reference(values, axle, value, unit, gauge) {
  if (value == null) return;
  const original = quantity(value, unit);
  if (unit === gauge) return field(values, axle, original);
  const digits = gauge === 'bar' ? 2 : 1;
  const rounded = Number(pressureIn(value, unit, gauge).toFixed(digits));
  const converted = rounded ? '≈ ' + quantity(rounded, gauge) : '< ' + quantity(10 ** -digits, gauge);
  field(values, axle, converted, original);
}

// Load the saved profile only when Tire pressure is selected. Keep this
// optional lookup independent of the four readings and their save.
export function pressureReference(dialog, vehicleID) {
  const panel = $('#pressure-reference');
  const link = $('#edit-pressures');
  const units = $('#measurement-pressure');
  const values = $('#pressure-values');
  function render(profile) {
    const unit = profile.tire_pressure_unit;
    const gauge = units.form.elements[units.id].value;
    values.replaceChildren();
    reference(values, 'Front', profile.front_tire_pressure, unit, gauge);
    reference(values, 'Rear', profile.rear_tire_pressure, unit, gauge);
    $('#pressure-heading').textContent = unit ? 'Recommended cold pressures' : 'Add recommended cold pressures';
    link.setAttribute('aria-label', (unit ? 'Edit' : 'Add') + ' recommended cold pressures (opens in a new tab)');
    $('#pressure-source').textContent = profile.tire_pressure_source || '';
  }
  const load = sectionLoader($('#pressure-status'), 'recommended tire pressures', () => {
    panel.hidden = true;
    units.onchange = null;
    const id = vehicleID();
    link.href = '/app/vehicle/' + id + '/edit#tire-pressures';
    return read('vehicles/' + id);
  }, ({data}) => {
    render(data);
    units.onchange = () => render(data);
    panel.hidden = false;
    return link;
  });

  // A driver can switch between tabs several times before saving the
  // profile. Refresh only the reference and keep the gauge and readings.
  function refresh() {
    if (dialog.open && !$('#pressure-unit').matches(':disabled')) load();
  }
  link.onclick = () => window.addEventListener('focus', refresh, {signal: pageSignal});
  dialog.addEventListener('close', () => window.removeEventListener('focus', refresh));
  return load;
}
