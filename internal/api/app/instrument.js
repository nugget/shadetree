import {activityRow, originalLinks} from './activity.js';
import {fitment} from './wheels.js';
import {calendar, meter, monthHeading, quantity, sourceInstant} from './format.js';
import {defDescription} from './indicators.js';
import {copyText, field, pagedList} from './records.js';
import {relatedServices} from './related-services.js';
import {$, element, Notice, read, sectionLoader} from './shell.js';

const join = (...values) => values.filter(Boolean).join(' · ');

function statusLine(container) {
  const status = element('p');
  status.setAttribute('role', 'status');
  container.append(status);
  return status;
}

function historyLink(id, kind, label) {
  const link = element('a', label);
  link.href = '/app/vehicle/' + id + '/timeline#kind=' + kind;
  return link;
}

function recent(container, id, kind, label) {
  const heading = element('div', null, 'row');
  const title = element('h3', label);
  title.tabIndex = -1;
  heading.append(title, historyLink(id, kind, 'Full history'));
  const list = element('div', null, 'activity-list');
  container.append(heading, list);
  sectionLoader(statusLine(container), label.toLowerCase(), () => read('vehicles/' + id + '/activity?kind=' + kind),
    ({data}) => {
      list.replaceChildren(...data.activity.slice(0, 6).map(row => activityRow(row, id)));
      if (!data.activity.length) list.append(element('p', 'Nothing recorded yet.', 'muted'));
      return title;
    })();
}

function identifier(list, label, value) {
  const content = field(list, label, value);
  if (!content) return;
  content.parentElement.className = 'identifier';
  const text = element('span', value);
  const button = element('button', null, 'quiet-action copy-identifier');
  button.title = 'Copy ' + label;
  button.setAttribute('aria-label', button.title);
  button.append($('#copy-identifier').content.cloneNode(true));
  content.replaceChildren(text, button);
  copyText(button, statusLine(content), text, label + ' copied.', 'Copy the selected text manually.');
}

function details(container, id) {
  const cards = element('div', null, 'fields');
  cards.tabIndex = -1;
  container.append(cards);
  sectionLoader(statusLine(container), 'vehicle details', () => read('vehicles/' + id), ({data: v}) => {
    function group(title, fields, render = field) {
      const card = element('section', null, 'stack');
      const list = element('dl', null, 'record-fields');
      for (const [label, value] of fields) render(list, label, value);
      if (!list.childElementCount) return;
      card.append(element('h3', title), list);
      cards.append(card);
    }
    const build = v.build_month ?
      monthHeading(String(v.build_year).padStart(4, '0') + '-' + String(v.build_month).padStart(2, '0') + '-01') : v.build_year;
    group('Identifiers', [
      ['VIN', v.vin], ['Plate', v.plate], ['Manufacturer serial', v.manufacturer_serial],
      ['Original engine serial', v.engine_serial], ['Original transmission serial', v.transmission_serial]
    ], identifier);
    group('Vehicle', [
      ['Type', v.vehicle_type], ['Odometer unit', v.odometer_unit],
      ['In service', v.first_in_service_on && calendar(v.first_in_service_on)],
      ['Acquired', v.acquired_on && calendar(v.acquired_on)], ['Retired', v.retired_on && calendar(v.retired_on)],
      ['Notes', v.notes]
    ]);
    group('Factory specifications', [
      ['Model year', v.model_year], ['Make', v.make], ['Model', v.model], ['Trim', v.trim],
      ['Generation', v.generation_code], ['Build', build], ['Body', v.body_style], ['Market', v.original_market],
      ['Steering', v.steering_position], ['Brakes', v.brake_package], ['Options', v.option_codes],
      ['Paint', join(v.paint_name, v.paint_code)], ['Interior', join(v.interior_trim, v.interior_trim_code)],
      ['Roof', join(v.roof_color, v.roof_code)]
    ]);
    group('Recommended cold tire pressures', [
      ['Front', quantity(v.front_tire_pressure, v.tire_pressure_unit)],
      ['Rear', quantity(v.rear_tire_pressure, v.tire_pressure_unit)],
      ['Source', v.tire_pressure_source]
    ]);
    group('Factory powertrain', [
      ['Engine', join(v.engine, v.engine_code)],
      ['Displacement', quantity(v.displacement_cc, 'cm³')], ['Fuel', v.fuel_type],
      ['Transmission', join(v.transmission, v.transmission_code)],
      ['Drive', v.drive_type], ['Axle', v.axle_code]
    ]);
    if (!cards.childElementCount) cards.append(element('p', 'No specifications recorded yet.', 'muted'));
    return cards;
  })();
}

function defObservation(report) {
  const row = element('div', null, 'stack');
  const day = sourceInstant(report.observed_at, report.time_zone) || calendar(report.observed_on);
  const observed = report.reading != null && 'Odometer ' + meter(report);
  row.append(element('strong', defDescription(report)), element('small', join(day, observed)));
  if (report.notes) row.append(element('p', report.notes, 'entry'));
  if (report.media_ids?.length) row.append(originalLinks(report.media_ids));
  return row;
}

// Look ahead updates only the comparison. Leave the original reading,
// attachments and any older pages in place while the sliders move.
function defPanel(body, id, report, measure) {
  const head = element('div', null, 'row');
  head.append(element('h3', 'Vehicle report'));
  const record = element('button', 'Record DEF', 'primary');
  if (measure) {
    record.id = 'record-def';
    record.setAttribute('aria-haspopup', 'dialog');
    record.onclick = () => measure('def');
    head.append(record);
  }
  const comparison = element('dl', null, 'record-fields');
  body.append(head, defObservation(report), comparison);
  const earlier = element('h3', 'Earlier reports');
  const list = element('div', null, 'list');
  body.append(earlier, list);
  const status = statusLine(body);
  const more = element('button', 'Show older reports');
  more.hidden = true;
  body.append(more);
  pagedList({
    list, status, more, label: 'DEF reports', empty: 'No earlier reports.',
    fetchPage: offset => read('vehicles/' + id + '/def-reports?offset=' + offset),
    rows({def_reports}, offset) {
      if (!offset && def_reports[0]?.measurement_set_id !== report.measurement_set_id) {
        throw new Notice('The latest DEF report changed. Reload the vehicle.');
      }
      return def_reports.slice(offset ? 0 : 1).map(defObservation);
    }
  })();
  return ({estimate}, projecting) => {
    record.hidden = projecting;
    comparison.hidden = !estimate;
    if (!estimate) return;
    comparison.replaceChildren();
    field(comparison, 'Estimated limit', estimate.endpoint);
    if (estimate.remaining) field(comparison, 'Remaining now', estimate.remaining);
    if (!estimate.comparison) field(comparison, 'Range', 'Distance estimate unavailable', estimate.reason);
    else if (projecting) field(comparison, 'Look ahead', estimate.comparison);
  };
}

// Each load owns nodes inside this visit to a lamp. A late reply can
// finish in the detached section without replacing the next lamp's data.
export function instrument(container, vehicle, view, selection, editor, measure) {
  const id = vehicle.id;
  const body = element('div', null, 'stack timeline-page');
  container.append(body);
  if (selection.report) return defPanel(body, id, selection.report, measure);
  if (selection.key === 'details') {
    details(body, id);
    fitment(body, vehicle, view.unit || vehicle.odometer_unit || 'mi', true);
    return;
  }
  if (selection.key === 'registration') {
    if (view.current_expires_on) body.append(element('p', 'Current coverage ends ' + calendar(view.current_expires_on)));
    if (view.remind_on) body.append(element('p', 'Reminder set for ' + calendar(view.remind_on)));
  }
  let history = body;
  if (selection.equipment) {
    body.classList.add('wheel-page');
    fitment(body, vehicle, view.unit || vehicle.odometer_unit || 'mi', false, editor);
    history = element('section', null, 'stack wheel-changes');
    body.append(history);
  }
  if (selection.history) recent(history, id, selection.history.kind, selection.history.label);
  if (selection.rules) relatedServices(body, id, selection.key);
}
