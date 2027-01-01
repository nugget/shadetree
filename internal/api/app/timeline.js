import {pagedList} from './records.js';
import {monthHeading, quantity, rangeLabel} from './format.js';
import {logbookEntry} from './logbook.js';
import {$, canEdit, element, pageSignal, read} from './shell.js';
import {startVehicleView} from './vehicle-panel.js';
import {activityRow, kinds, total} from './activity.js';

const year = $('#activity-year');
const kind = $('#activity-kind');
const sort = $('#activity-sort');
const list = $('#activity');
const status = $('#activity-status');
const range = $('#activity-range');
const refresh = $('#refresh-activity');

// Keep the audit position in the URL. Only recognized filters reach the API.
function filters() {
  const hash = new URLSearchParams(location.hash.slice(1));
  const params = new URLSearchParams();
  if (/^(?!0000)(\d{4}|undated)$/.test(hash.get('year'))) params.set('year', hash.get('year'));
  if (Object.hasOwn(kinds, hash.get('kind'))) params.set('kind', hash.get('kind'));
  if (['oldest', 'added'].includes(hash.get('sort'))) params.set('sort', hash.get('sort'));
  const offset = Number(hash.get('offset'));
  if (Number.isInteger(offset) && offset > 0 && offset <= 2147483647) params.set('offset', offset);
  return params;
}

function link(params, key, value) {
  const next = new URLSearchParams(params);
  next.delete('offset');
  if (value && value !== 'newest') next.set(key, value);
  else next.delete(key);
  return '#' + next;
}

function controls(counts, params) {
  const selectedYear = params.get('year') || '';
  const selectedKind = params.get('kind') || '';
  const years = new Set(counts.map(item => item.year));
  if (selectedYear) years.add(selectedYear);
  const ordered = [...years].filter(y => y !== 'undated').sort().reverse();
  if (years.has('undated')) ordered.push('undated');
  year.replaceChildren(new Option('All years', ''));
  for (const y of ordered) year.add(new Option((y === 'undated' ? 'Undated' : y) + ' (' + quantity(total(counts, selectedKind, y)) + ')', y));
  year.value = selectedYear;
  const sidebar = $('#kind-list');
  sidebar.replaceChildren();
  kind.replaceChildren();
  for (const key of ['', ...Object.keys(kinds)]) {
    const label = key ? kinds[key][1] : 'All records';
    const count = total(counts, key, selectedYear);
    if (key && count === 0 && key !== selectedKind) continue;
    const option = element('a', label);
    option.href = link(params, 'kind', key);
    option.append(element('span', quantity(count)));
    if (key === selectedKind) option.setAttribute('aria-current', 'true');
    sidebar.append(option);
    kind.add(new Option(label + ' (' + quantity(count) + ')', key));
  }
  kind.value = selectedKind;
  sort.value = params.get('sort') || 'newest';
}

function activityRows(data, params, id, measure) {
  const added = params.get('sort') === 'added';
  const rows = [];
  let section;
  for (const item of data.activity) {
    const month = monthHeading(added ? item.recorded_at : item.day, added);
    if (month !== section) {
      section = month;
      rows.push(element('h2', (added ? 'Added in ' : '') + month));
    }
    rows.push(activityRow(item, id, {added, filters: params, measure}));
  }
  return rows;
}

function show(data, hasRows, params) {
  const offset = Number(params.get('offset'));
  const count = total(data.counts, params.get('kind'), params.get('year'));
  controls(data.counts, params);
  range.textContent = hasRows ? rangeLabel(offset + 1, offset + data.activity.length, count) : 'No matching records';
  for (const [selector, cursor] of [['#prev-page', data.previous_offset], ['#next-page', data.next_offset]]) {
    $(selector).hidden = cursor == null;
    $(selector).href = link(params, 'offset', cursor);
  }
}

startVehicleView('timeline', ({vehicle, user, measure}) => {
  const {id} = vehicle;
  let showing;
  let moving;
  const page = pagedList({
    list, status, label: 'activity',
    fetchPage(params) {
      moving = document.activeElement.closest('.paging, .kind-list, .activity-list');
      // Keep the last page during a retry, but never show another filter's results.
      const selection = link(params, 'offset', null);
      if (selection !== showing) {
        list.replaceChildren();
        range.textContent = '';
      }
      showing = selection;
      $('#prev-page').hidden = $('#next-page').hidden = true;
      return read('vehicles/' + id + '/activity?' + params);
    },
    rows: (data, params) => activityRows(data, params, id, measure),
    empty() {
      const all = element('a', 'Show all activity');
      all.href = '#';
      return all;
    },
    rendered(data, hasRows, params) {
      show(data, hasRows, params);
      if (moving && document.activeElement === document.body) range.focus({preventScroll: true});
      return range;
    }
  });
  const load = () => page(filters());
  if (canEdit(user.role)) logbookEntry(id, load);
  for (const [select, key] of [[year, 'year'], [kind, 'kind'], [sort, 'sort']]) {
    select.onchange = () => { location.hash = link(filters(), key, select.value); };
  }
  refresh.onclick = load;
  window.addEventListener('hashchange', () => {
    $('#section-title').scrollIntoView({block: 'nearest'});
    load();
  }, {signal: pageSignal});
  load();
  return {refresh: load};
});
