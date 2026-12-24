import {$, element, pageSignal, read, report} from './shell.js';
import {startVehiclePage} from './vehicles.js';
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
  for (const y of ordered) year.add(new Option((y === 'undated' ? 'Undated' : y) + ' (' + total(counts, selectedKind, y) + ')', y));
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
    option.append(element('span', count.toLocaleString()));
    if (key === selectedKind) option.setAttribute('aria-current', 'true');
    sidebar.append(option);
    kind.add(new Option(label + ' (' + count + ')', key));
  }
  kind.value = selectedKind;
  sort.value = params.get('sort') || 'newest';
}

function show(data, params, id) {
  const offset = Number(params.get('offset'));
  const count = total(data.counts, params.get('kind'), params.get('year'));
  const end = offset + data.activity.length;
  controls(data.counts, params);
  range.textContent = data.activity.length ? (offset + 1).toLocaleString() + '–' + end.toLocaleString() +
    ' of ' + count.toLocaleString() : 'No matching records';
  const added = params.get('sort') === 'added';
  list.replaceChildren();
  let section;
  for (const item of data.activity) {
    const date = added ? new Date(item.recorded_at) : item.day ? new Date(item.day) : null;
    const month = date ? date.toLocaleDateString(undefined, {year: 'numeric', month: 'long',
      timeZone: added ? undefined : 'UTC'}) : 'Undated';
    if (month !== section) {
      section = month;
      list.append(element('h2', (added ? 'Added in ' : '') + month));
    }
    list.append(activityRow(item, id, added, params));
  }
  if (!data.activity.length) {
    const all = element('a', 'Show all activity');
    all.href = '#';
    list.append(all);
  }
  $('#prev-page').hidden = !offset;
  $('#prev-page').href = link(params, 'offset', Math.max(0, offset - 50));
  $('#next-page').hidden = data.next_offset == null;
  $('#next-page').href = link(params, 'offset', data.next_offset);
}

startVehiclePage(async ({id}) => {
  let current;
  async function load() {
    const params = filters();
    const moving = document.activeElement.closest('.paging, .kind-list, .activity-list');
    const pending = current = read('vehicles/' + id + '/activity?' + params);
    list.replaceChildren();
    range.textContent = '';
    status.classList.remove('error');
    status.textContent = 'Loading activity…';
    $('#prev-page').hidden = $('#next-page').hidden = true;
    try {
      const {data} = await pending;
      if (pending !== current || pageSignal.aborted) return;
      show(data, params, id);
      if (moving && document.activeElement === document.body) range.focus({preventScroll: true});
      status.textContent = '';
    } catch (error) {
      if (pending === current) report(error, status);
    }
  }
  for (const [select, key] of [[year, 'year'], [kind, 'kind'], [sort, 'sort']]) {
    select.onchange = () => { location.hash = link(filters(), key, select.value); };
  }
  refresh.onclick = load;
  window.addEventListener('hashchange', () => {
    window.scrollTo(0, 0);
    load();
  }, {signal: pageSignal});
  await load();
});
