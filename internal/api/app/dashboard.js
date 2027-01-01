import {lampPanel, symbol} from './lamp-panel.js';
import {calendar, count, quantity} from './format.js';
import {coming, due, indicator, missingHistory, sameReminders, stateLabels, vehicleInstruments} from './indicators.js';
import {refreshWheelNames} from './activity.js';
import {fileThumbnails} from './media.js';
import {showMeter} from './overview.js';
import {wheelEditor} from './wheel-editor.js';
import {workQueue} from './start-work.js';
import {instrument} from './instrument.js';
import {serviceSetup} from './service-setup.js';
import {canEdit, $, element, Notice, pageSignal, plainClick, read, sectionLoader} from './shell.js';

const join = (...parts) => parts.filter(Boolean).join(' · ');
const views = {
  '#details': {key: 'details', label: 'Vehicle details', equipment: 'current'},
  '#services': {key: 'all', label: 'All services'},
  '#originals': {key: 'files', label: 'Original files'}
};

function reminderLabel(rule) {
  if (rule.projected_history_gap) return 'Check history at projection';
  if (rule.within_first_interval) return 'Within first interval';
  if (coming(rule)) return 'Coming due';
  if (rule.status === 'overdue') {
    if (rule.unit === rule.distance_unit && rule.reading > rule.due_odometer) {
      const delta = quantity(rule.reading - rule.due_odometer, rule.unit);
      return delta + ' overdue';
    }
    if (rule.due_on < rule.as_of) {
      const days = (Date.parse(rule.as_of) - Date.parse(rule.due_on)) / 86400000;
      return count(days, 'day') + ' overdue';
    }
    return 'Overdue';
  }
  return stateLabels[rule.status];
}

function reminderRow(rule, expanded) {
  const row = element('details', null, 'service-row');
  row.open = expanded;
  const head = element('summary', null, 'disclosure service-brief');
  head.dataset.tone = due(rule.status) ? 'due' : coming(rule) ? 'future' : rule.status;
  const title = element('span');
  const credit = rule.completed_on ? 'Last done ' + calendar(rule.completed_on) : 'No credited visit';
  title.append(element('strong', rule.service_name), element('small', credit));
  head.append(symbol(indicator(rule), rule.indicator_png), title, element('span', reminderLabel(rule), 'rule-state'));
  const body = element('div', null, 'service-evidence');
  const kind = {rolling: 'Rolling', fixed: 'Fixed', one_time: 'One-time'}[rule.schedule_kind];
  body.append(element('small', join(rule.source === 'owner' ? 'Owner' : 'Manufacturer', kind,
    rule.occurrence && 'Milestone ' + quantity(rule.occurrence))));
  function limits(label, day, reading) {
    const values = [day && calendar(day), quantity(reading, rule.distance_unit)].filter(Boolean);
    if (values.length) body.append(element('p', label + values.join(' or ')));
  }
  const interval = [count(rule.interval_months, 'month'), quantity(rule.interval_distance, rule.distance_unit)].filter(Boolean);
  if (interval.length) body.append(element('p', 'Every ' + interval.join(' or ')));
  limits('Due at ', rule.due_on, rule.due_odometer);
  limits('First interval ends at ', rule.first_interval_on, rule.first_interval_odometer);
  if (missingHistory(rule)) body.append(element('p', 'The records leave at least one limit unknown.'));
  if (rule.projected_history_gap) {
    body.append(element('p', 'The projection passes the first interval without a recorded service.'));
  } else if (rule.projected_status && !rule.within_first_interval) {
    const projected = {overdue: 'Overdue', due: 'Due'}[rule.projected_status] || stateLabels[rule.projected_status];
    body.append(element('p', 'At projection · ' + projected));
  }
  if (rule.work_record_id) {
    const link = element('a', 'Open credited work');
    link.href = '/app/work/' + rule.work_record_id;
    body.append(link);
  }
  row.append(head, body);
  return row;
}

function serviceRows(rules, expanded) {
  const list = $('#reminders');
  list.replaceChildren();
  list.hidden = !rules;
  if (!rules) return;
  if (!rules.length) {
    list.append(element('p', expanded ? 'No active reminder for this selection.' : 'No active service reminders.', 'muted'));
    return;
  }
  if (!expanded) {
    const n = rules.filter(r => due(r.status)).length;
    const unknown = rules.filter(missingHistory).length;
    list.append(element('small', join(count(n, 'service') + ' due', unknown && quantity(unknown) + ' unknown',
      calendar(rules[0].as_of))));
  }
  list.append(...rules.map(row => reminderRow(row, expanded)));
}

function showOpenWork(view, lamp) {
  const link = $('#open-work');
  if (!view.open_work_count) return;
  link.hidden = false;
  link.href = view.open_work_count === 1 ? '/app/work/' + view.open_work_id : lamp.href;
  const info = element('span');
  info.append(element('strong', view.open_work_summary), element('small', count(view.open_work_count, 'open visit')));
  link.append(symbol(lamp.icon), info);
}

function showSquawks(squawks) {
  const reports = $('#active-squawks');
  const queue = $('#squawks');
  if (squawks.length === 1) queue.querySelector('details').open = true;
  queue.scrollTop = 0;
  reports.focus({preventScroll: true});
  reports.scrollIntoView({block: 'nearest'});
}

export function dashboard(vehicle, view, role, preferences, {loadFiles, recentActivity, measure}) {
  const jobs = workQueue(vehicle, view, role);
  const panel = $('#lamps');
  const toggle = $('#look-ahead');
  const drawer = $('#projection');
  const reset = $('#end-projection');
  const point = $('#projection-point');
  const offset = $('#projection-offset');
  const months = $('#months');
  const distance = $('#distance');
  const setup = $('#manage-services');
  const all = $('#all-services');
  const outlook = $('#outlook');
  const path = 'service-reminders?vehicle_id=' + vehicle.id;
  let selection, current, pending, updateInstrument;
  // Folding the controls must not change the comparison or enable edits.
  let projecting = false;
  // The banner and active holds are usable during a reminder outage.
  // Wait for the schedules before deciding a custom lamp has disappeared.
  let instruments = vehicleInstruments(view);
  showOpenWork(view, instruments.work);
  $('#hold').href = instruments.squawks.href;
  const controls = lampPanel(panel);

  const title = document.title;
  const subject = $('#subject');
  const details = $('#details-link');
  const files = $('#files-link');
  const home = $('#vehicle');

  function refreshEquipment() {
    if (selection?.equipment) showSelection(true);
  }

  // The vehicle already supplied this report. Keep it available even
  // while the separate schedule request is pending or needs a retry.
  function showReports() {
    instruments = vehicleInstruments(view, current);
    controls.render(current ? instruments.lamps : instruments.lamps.filter(item => !item.rules));
  }

  // A checkpoint may change the display unit. Use the new meter for
  // mileage and the next change, even if the reminders load slowly.
  const reloadMeter = sectionLoader($('#meter-refresh'), 'updated odometer',
    () => read('vehicles/' + vehicle.id + '/overview'), ({data}) => {
      for (const key of ['reading', 'unit', 'observed_on', 'as_of', 'def_report']) view[key] = data[key];
      showMeter(data);
      showPoint(data);
      if (view.def_report || selection?.report) {
        showReports();
        showSelection(!!selection?.equipment);
      } else refreshEquipment();
      load(null, true);
      return $('#meter');
    }, refreshEquipment);
  function meterChanged() {
    recentActivity();
    if (projecting) backToToday();
    else reveal(false);
    toggle.disabled = true;
    if (selection?.equipment) {
      fileThumbnails.clear(subject);
      subject.replaceChildren();
    }
    reloadMeter();
  }
  const editor = canEdit(role) && wheelEditor(vehicle, view, preferences, () => {
    refreshWheelNames();
    meterChanged();
  });

  function showSelection(refresh = false) {
    const previous = selection?.key;
    const report = selection?.report;
    const slug = new URLSearchParams(location.hash.slice(1)).get('lamp');
    const {lamps, reminders} = instruments;
    const group = lamps.find(item => item.slug === slug);
    selection = group || views[location.hash];
    const selected = selection?.key;
    if (reminders && slug && !group) history.replaceState(null, '', home.href);
    controls.select(selected);
    if (selected === 'details') details.setAttribute('aria-current', 'page');
    else details.removeAttribute('aria-current');
    $('#edit-vehicle').hidden = selected !== 'details' || !canEdit(role);
    const label = selection?.heading || selection?.label;
    $('.service-selection').hidden = !selected;
    $('#service-title').textContent = label || '';
    document.title = selected ? label + ' · ' + title : title;
    const rules = reminders && (selected === 'all' ? reminders : group?.rules);
    setup.hidden = !rules || !canEdit(role) || projecting || !view.coverage_status;
    setup.textContent = group?.equipment ? 'Service setup' : 'Set up';
    serviceRows(group?.equipment && !rules?.length ? null : rules, !!group);
    $('.vehicle-activity').classList.toggle('detail-view', !!selected);
    $('.history-column').hidden = $('.overview-records').hidden = $('.lamp-tools').hidden = !!selected;
    $('#open-work').hidden = !view.open_work_count || !!selected;
    $('#work-queue').hidden = selected !== 'work';
    $('#start-work').hidden = !canEdit(role) || projecting;
    if (selected === 'work' && previous !== selected) jobs();
    $('#active-squawks').hidden = !!selected && selected !== 'squawk';
    $('#coverage').hidden = !!selected && selected !== 'registration';
    $('#last-work').hidden = !!selected && selected !== 'work';
    $('.record-links').hidden = $('#coverage').hidden && $('#last-work').hidden;
    $('#file-history').hidden = selected !== 'files';
    if (selected === 'files' && previous !== selected) loadFiles();
    if (refresh || previous !== selected || report !== selection?.report) {
      const refocus = document.activeElement === $('#record-def');
      fileThumbnails.clear(subject);
      subject.replaceChildren();
      subject.hidden = !selected || selected === 'all' || selected === 'files';
      updateInstrument = subject.hidden ? undefined : instrument(subject, vehicle, view, selection, !projecting && editor, measure);
      if (refocus) $('#record-def')?.focus({preventScroll: true});
    }
    updateInstrument?.(selection, projecting);
  }

  function navigate(url, fromName = false) {
    const previous = selection?.key;
    if (url !== location.href) history.pushState(null, '', url);
    showSelection();
    if (fromName) {
      $('#overview').focus({preventScroll: true});
      // Restore the page's own top spacing, including any guest notice.
      window.scrollTo(0, 0);
    } else if (selection?.key === 'squawk') {
      showSquawks(view.squawks);
    } else if (selection) {
      $('#service-title').focus({preventScroll: true});
      $('.service-selection').scrollIntoView({block: 'nearest'});
    } else {
      const source = [...panel.children].find(link => link.dataset.key === previous) ||
        {details, files, all}[previous];
      const target = !source || source.hidden ? home : source;
      target.focus({preventScroll: true});
      target.scrollIntoView({block: 'nearest'});
    }
  }

  function follow(event) {
    const link = event.target.closest('a');
    if (!link || !plainClick(event)) return;
    event.preventDefault();
    navigate(link.href, link === home);
  }
  for (const target of [panel, home, details, files, all, $('#hold')]) target.onclick = follow;
  if (view.open_work_count > 1) $('#open-work').onclick = follow;
  window.addEventListener('popstate', () => showSelection(), {signal: pageSignal});

  function showPoint(data, ahead) {
    if (!data.projected_on) {
      point.textContent = join('Today', calendar(data.as_of));
      offset.textContent = '';
      return;
    }
    const meter = view.reading == null ? 'No reading' : quantity(view.reading + ahead.travel, view.unit);
    point.textContent = join('Projected', calendar(data.projected_on), meter);
    offset.textContent = join(ahead.months && '+' + quantity(ahead.months, 'mo'),
      ahead.travel && '+' + quantity(ahead.travel, view.unit));
  }

  function show(data, refresh = false, ahead) {
    instruments = vehicleInstruments(view, data, ahead?.travel);
    showPoint(data, ahead);
    outlook.textContent = instruments.outlook;
    all.hidden = $('.projection').hidden = false;
    controls.render(instruments.lamps);
    showSelection(refresh);
  }

  const load = sectionLoader($('#service-status'), 'service reminders', async ahead => {
    // Supersede the old load as soon as a slider moves, including during
    // the pause before sending the next query.
    const attempt = pending = {};
    let url = path;
    if (ahead) {
      if (!ahead.travel && !ahead.months) return current;
      outlook.textContent = 'Checking projection…';
      await new Promise(resolve => setTimeout(resolve, 120));
      if (attempt !== pending || pageSignal.aborted) return;
      if (ahead.travel) url += '&distance=' + ahead.travel + '&unit=' + view.unit;
      if (ahead.months) url += '&months=' + ahead.months;
    }
    const {data} = await read(url);
    if (data.as_of !== view.as_of || data.reminders.some(r => r.reading !== view.reading ||
      r.unit !== view.unit || r.observed_on !== view.observed_on)) {
      throw new Notice('The odometer or workshop day changed. Reload to compare reminders.');
    }
    if (ahead && !sameReminders(current.reminders, data.reminders)) {
      throw new Notice('Service reminders changed. Reload to compare the latest records.');
    }
    return data;
  }, (data, ahead, meterOnly) => {
    // Equipment already reloaded after the save. Keep the new controls
    // and their focus intact when the reminder response catches up.
    const refreshed = !ahead && !!current && !meterOnly;
    if (!ahead) {
      current = data;
      distance.disabled = view.reading == null;
      sliderLabels();
      toggle.disabled = false;
    }
    show(data, refreshed, ahead);
    if (ahead) return drawer.hidden ? toggle : outlook;
    return selection ? $('#service-title') : all;
  }, () => {
    if (projecting) {
      show(current);
      outlook.textContent = 'Projection unavailable. Showing recorded status.';
    }
  });

  function sliderLabels() {
    $('#travel').textContent = distance.disabled ? 'No reading' : '+' + quantity(distance.valueAsNumber, view.unit);
    $('#elapsed').textContent = '+' + count(months.valueAsNumber, 'month');
    distance.setAttribute('aria-valuetext', $('#travel').textContent);
    months.setAttribute('aria-valuetext', $('#elapsed').textContent);
  }

  function adjust() {
    sliderLabels();
    const ahead = {travel: distance.valueAsNumber, months: months.valueAsNumber};
    const active = Boolean(ahead.travel || ahead.months);
    if (projecting !== active) {
      projecting = active;
      reset.hidden = !active;
      showSelection(selection?.equipment === 'inventory');
    }
    load(ahead);
  }

  function reveal(open) {
    drawer.hidden = !open;
    toggle.setAttribute('aria-expanded', String(open));
  }

  function backToToday() {
    reveal(false);
    distance.value = months.value = '0';
    adjust();
  }

  distance.oninput = months.oninput = adjust;
  toggle.onclick = () => reveal(drawer.hidden);
  reset.onclick = () => {
    backToToday();
    toggle.focus({preventScroll: true});
  };
  $('.projection').onkeydown = event => {
    if (event.key !== 'Escape' || drawer.hidden) return;
    reveal(false);
    toggle.focus({preventScroll: true});
  };
  const overview = $('#back-to-overview');
  overview.href = home.href;
  overview.onclick = follow;
  if (canEdit(role)) {
    serviceSetup(vehicle, view, preferences, () => selection, () => {
      reveal(false);
      toggle.disabled = true;
      load();
    });
  }
  if (view.def_report) showReports();
  showSelection();
  load();
  return {view, meterChanged};
}
