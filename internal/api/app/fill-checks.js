import {units, unitPrice} from './format.js';
import {$} from './shell.js';
import {tripCheck} from './fill-trip.js';

export function instruments(fields, recent, date) {
  const {unit, reading, volume_unit, volume, cost, currency, fuel_economy_reset} = fields;
  unit.required = !!reading.value;
  $('#distance-unit').textContent = unit.value;
  $('#pump-unit').textContent = units[volume_unit.value] || '';
  $('#money-unit').textContent = currency.value.toUpperCase();
  const {baseline, trip, warning} = tripCheck(recent, date, unit.value, reading.valueAsNumber,
    fuel_economy_reset.checked, document.activeElement === reading);
  $('#trip-baseline').textContent = baseline;
  $('#trip').value = trip || '—';
  $('#trip-alert').textContent = warning || '';
  $('#trip').classList.toggle('error', !!warning);
  const paid = cost.valueAsNumber;
  $('#price').value = paid >= 0 && volume.valueAsNumber > 0 && volume_unit.value ?
    unitPrice(paid / volume.valueAsNumber, currency.value.toUpperCase(), volume_unit.value) : '';
}
