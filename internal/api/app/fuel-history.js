import {calendar, quantity, sourceInstant} from './format.js';
import {startVehiclePage} from './vehicles.js';
import {attachment} from './media.js';
import {$, element, read, report, setStatus} from './shell.js';
import {describeFill, fillPage, logLink} from './fuel.js';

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
    if (!value) continue;
    list.append(element('dt', label), element('dd', value));
  }
  return list;
}

// Load evidence only on disclosure, independently of the vehicle file list.
function evidence(item, id) {
  const list = element('div', null, 'fill-files list');
  const more = element('button', 'Show older files');
  const status = element('p');
  status.setAttribute('role', 'status');
  let offset = 0;
  async function load() {
    setStatus(status, 'Checking for attachments…');
    more.disabled = true;
    try {
      const {data} = await read('fuel-fills/' + id + '/media-attachments?offset=' + offset);
      list.append(...data.attachments.map(attachment));
      offset = data.next_offset;
      setStatus(status);
      more.textContent = 'Show older files';
      more.hidden = offset == null;
    } catch (error) {
      report(error, status);
      more.hidden = false;
      more.textContent = 'Retry files';
    } finally {
      more.disabled = false;
    }
  }
  more.hidden = true;
  more.onclick = load;
  item.append(list, status, more);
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

startVehiclePage(async ({id}, user) => {
  logLink(id, user);
  const list = $('#fills');
  const more = $('#older-fills');
  const status = $('#fuel-status');
  let offset = 0;
  async function load() {
    more.disabled = true;
    setStatus(status);
    try {
      const {data} = await fillPage(id, offset);
      const rows = data.fills.map(row);
      list.append(...rows);
      $('.fill-heading').hidden = !list.childElementCount;
      if (!list.childElementCount) list.append(element('p', 'No fillups recorded yet.', 'muted'));
      if (offset) rows[0]?.querySelector('summary').focus();
      offset = data.next_offset;
      more.hidden = offset == null;
      more.textContent = 'Show older fillups';
    } catch (error) {
      report(error, status);
      more.hidden = false;
      more.textContent = 'Retry';
    } finally {
      more.disabled = false;
    }
  }
  more.onclick = load;
  await load();
});
