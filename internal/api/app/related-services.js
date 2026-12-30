import {calendar, count, meter, quantity} from './format.js';
import {serviceIntervals} from './indicators.js';
import {pagedList} from './records.js';
import {element, read} from './shell.js';

const join = (...values) => values.filter(Boolean).join(' · ');

function creditRow(credit) {
  const row = element('a', null, 'credit');
  row.href = '/app/work/' + credit.work_record_id;
  const info = element('span');
  info.append(element('strong', credit.service_name), element('small', join(calendar(credit.completed_on), meter(credit))));
  if (credit.notes) info.append(element('small', credit.notes, 'entry'));
  row.append(info, element('span', null, 'interval'));
  return row;
}

// Loading an older visit can complete a previous page's interval or change
// the longest interval used to scale every bar.
function showIntervals(list, credits, more) {
  const intervals = serviceIntervals(credits, more);
  let longest = 0;
  for (const span of intervals.values()) longest = Math.max(longest, span.days);
  for (const [index, credit] of credits.entries()) {
    const span = intervals.get(credit);
    if (!span) continue;
    const label = element('small', 'Since previous ' + credit.service_name);
    const bar = element('span', null, 'interval-bar');
    bar.style.width = 100 * span.days / longest + '%';
    const value = join(count(span.days, 'day'), quantity(span.distance, credit.unit));
    list.children[index].querySelector('.interval').replaceChildren(label, element('strong', value), bar);
  }
}

// The catalog symbol or custom service ID selects completed work even
// when this vehicle has no active reminder for that service.
export function relatedServices(container, vehicleID, key) {
  const section = element('section', null, 'stack related-services');
  const list = element('div', null, 'list credits');
  const status = element('p');
  status.setAttribute('role', 'status');
  const more = element('button', 'Show older services');
  more.hidden = true;
  section.append(element('h3', 'Related services'), list, status, more);
  container.append(section);
  const credits = [];
  pagedList({
    list, status, more, label: 'related services', empty: 'No completed services recorded for this lamp.',
    fetchPage: offset => read('vehicles/' + vehicleID + '/service-credits?lamp=' + key + '&offset=' + offset),
    rows: data => data.credits.map(creditRow),
    rendered(data) {
      credits.push(...data.credits);
      showIntervals(list, credits, data.next_offset != null);
    }
  })();
  return section;
}
