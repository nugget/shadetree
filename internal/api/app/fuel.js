import {$, element, read, sectionLoader} from './shell.js';
import {hasDraft} from './fill-draft.js';

export const units = {L: 'L', gal_us: 'US gal', gal_imperial: 'imp gal'};
// A receipt day is already local. Formatting that day must never move it
// to the previous evening in the browser's time zone.
const calendar = new Intl.DateTimeFormat(undefined, {dateStyle: 'medium', timeZone: 'UTC'});
const quantity = new Intl.NumberFormat(undefined, {maximumFractionDigits: 4});
const amount = new Intl.NumberFormat(undefined, {minimumFractionDigits: 2, maximumFractionDigits: 4});

function price(value, currency) {
  return amount.format(value) + (currency ? ' ' + currency : '');
}

export function unitPrice(value, currency, unit) {
  return price(value, currency) + '/' + units[unit];
}

export function describeFill(fill) {
  const meter = fill.odometer_reading;
  const unit = units[fill.volume_unit];
  return {
    day: calendar.format(new Date(fill.filled_on)),
    station: fill.station || fill.brand,
    odometer: meter ? quantity.format(meter.reading) + ' ' + meter.unit : '—',
    volume: quantity.format(fill.volume) + ' ' + unit,
    unitPrice: fill.unit_price == null ? '—' : unitPrice(fill.unit_price, fill.currency, fill.volume_unit),
    total: fill.cost == null ? '—' : price(fill.cost, fill.currency)
  };
}

export function logLink(id, user) {
  if (user.role === 'viewer') return;
  const link = $('#log-fillup');
  link.href = '/app/vehicle/' + id + '/fuel/new';
  link.hidden = false;
  hasDraft(user.id, id).then(found => {
    if (found) link.textContent = 'Resume fillup';
  }).catch(() => {
    // The entry page explains if drafts are unavailable in this browser.
  });
}

export function fillPage(id, offset = 0) {
  return read('vehicles/' + id + '/fuel-fills?offset=' + offset);
}

export function fuelSummary(id, onHistory) {
  $('#fuel-history').href = '/app/vehicle/' + id + '/fuel';
  const target = $('#last-fill');
  const status = $('#history-status') || $('#summary-status');
  const destination = $('#reading') || $('#fuel-history');
  const load = sectionLoader(status, 'recent fillups', () => fillPage(id), ({data}) => {
    onHistory?.(data.fills);
    const fill = data.fills[0];
    if (!fill) {
      target.replaceChildren(element('p', 'No fillups recorded yet.', 'muted'));
      return destination;
    }
    const info = describeFill(fill);
    const list = element('dl', null, 'fuel-stats');
    for (const [title, value] of [
      ['Last fillup', info.day], ['Odometer', info.odometer], ['Volume', info.volume],
      ['Unit price', info.unitPrice], ['Total', info.total]
    ]) {
      const group = element('div');
      group.append(element('dt', title), element('dd', value));
      list.append(group);
    }
    if (info.station) list.firstChild.lastChild.append(element('small', info.station));
    if (fill.partial) list.children[2].lastChild.append(element('small', 'Partial fill'));
    target.replaceChildren(list);
    return destination;
  }, () => onHistory?.(null));
  load();
}
