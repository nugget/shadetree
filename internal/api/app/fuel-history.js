import {field, pagedList} from './records.js';
import {calendar, count, money, quantity, sourceInstant} from './format.js';
import {startVehicleView} from './vehicle-panel.js';
import {attachment, fileThumbnails} from './media.js';
import {$, element, read} from './shell.js';
import {describeFill, fillPage} from './fuel.js';

function cell(label, value, detail) {
  const item = element('span');
  item.append(element('span', label + ' ', 'sr-only'), value);
  if (detail) item.append(element('small', detail));
  return item;
}

function details(fill) {
  const list = element('dl', null, 'record-fields');
  const meter = fill.odometer_reading;
  for (const [label, value] of [
    ['Tank', fill.partial ? 'Partial fill' : 'Full tank'],
    ['Fuel economy', fill.fuel_economy_reset ? 'Break before this fillup' : null],
    ['Brand', fill.brand], ['Grade', fill.fuel_grade],
    ['Currency', fill.currency || (fill.cost != null ? 'Unknown' : null)],
    ['Instant', sourceInstant(fill.filled_at, fill.time_zone)], ['Source zone', fill.time_zone],
    ['Odometer date', meter && calendar(meter.observed_on)],
    ['Coordinates', fill.latitude != null ? fill.latitude + ', ' + fill.longitude : null],
    ['Location source', fill.location_source],
    ['GPS accuracy', fill.location_accuracy_m != null ? '±' + quantity(fill.location_accuracy_m, 'm') : null],
    ['Elevation', fill.elevation_m != null ? quantity(fill.elevation_m, 'm') : null],
    ['Temperature', fill.temperature_c != null ? quantity(fill.temperature_c, '°C') : null],
    ['Payment', [fill.payment_source, fill.payment_wallet].filter(Boolean).join(' · ')],
    ['Notes', fill.notes]
  ]) {
    field(list, label, value);
  }
  return list;
}

// Load evidence only on disclosure, independently of the vehicle file list.
function evidence(item, id) {
  const list = element('div', null, 'fill-files list');
  const more = element('button', 'Show older files');
  const status = element('p');
  status.setAttribute('role', 'status');
  more.hidden = true;
  item.append(list, status, more);
  const load = pagedList({
    list, status, more, label: 'fillup files', empty: 'No files attached.',
    ...fileThumbnails,
    fetchPage: offset => read('fuel-fills/' + id + '/media-attachments?offset=' + offset),
    rows: data => data.attachments.map(attachment)
  });
  load();
}

function row(fill) {
  const info = describeFill(fill);
  const item = element('details');
  const summary = element('summary', null, 'fill-row disclosure');
  const flags = [fill.partial && 'Partial', fill.fuel_economy_reset && 'Reset'].filter(Boolean).join(' · ');
  summary.append(
    cell('Date', info.day, flags), cell('Station', info.station || '—', fill.fuel_grade),
    cell('Odometer', info.odometer), cell('Volume', info.volume),
    cell('Unit price', info.unitPrice), cell('Total', info.total)
  );
  item.append(summary, details(fill));
  item.ontoggle = () => {
    if (!item.open) return;
    item.ontoggle = null;
    evidence(item, fill.id);
  };
  return item;
}

// The ledger is paged. Use the overview's full history for each currency.
function showTotals({view}) {
  const rows = (view.recorded_costs || []).filter(row => row.fuel_records);
  if (!rows.length) return;
  const totals = [count(rows.reduce((sum, row) => sum + row.fuel_records, 0), 'fillup')];
  for (const row of rows) {
    totals.push(row.currency ? money(row.fuel_total, row.currency) :
      quantity(row.fuel_records) + ' missing price or currency');
  }
  const summary = $('#fuel-totals');
  summary.textContent = totals.join(' · ');
  summary.hidden = false;
}

startVehicleView('fuel', ({vehicle: {id}}) => {
  const load = pagedList({
    list: $('#fills'), more: $('#older-fills'), status: $('#fuel-status'), label: 'fuel history',
    fetchPage: offset => fillPage(id, offset), rows: data => data.fills.map(row),
    empty: 'No fillups recorded yet.',
    rendered(data, hasRows) { $('.fill-heading').hidden = !hasRows; }
  });
  load();
  return {ready: showTotals};
});
