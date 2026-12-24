import {calendar, meter, money, unitPrice, volume} from './format.js';
import {$, element, read, sectionLoader} from './shell.js';
import {hasDraft} from './fill-draft.js';

export function describeFill(fill) {
  return {
    day: calendar(fill.filled_on),
    station: fill.station || fill.brand,
    odometer: fill.odometer_reading ? meter(fill.odometer_reading) : '—',
    volume: volume(fill),
    unitPrice: unitPrice(fill.unit_price, fill.currency, fill.volume_unit) || '—',
    total: money(fill.cost, fill.currency) || '—'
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
