import {activityRow, directory} from './activity.js';
import {calendar, count, meter, monthHeading, quantity} from './format.js';
import {serviceIntervals} from './indicators.js';
import {field, pagedList} from './records.js';
import {element, read, sectionLoader} from './shell.js';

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

function configuration(container, id) {
  const cards = element('div', null, 'fields');
  cards.tabIndex = -1;
  container.append(cards);
  sectionLoader(statusLine(container), 'vehicle configuration', () => read('vehicles/' + id), ({data: v}) => {
    function group(title, fields) {
      const card = element('section', null, 'stack');
      const list = element('dl', null, 'record-fields');
      for (const [label, value] of fields) field(list, label, value);
      if (!list.childElementCount) return;
      card.append(element('h3', title), list);
      cards.append(card);
    }
    const build = v.build_month ?
      monthHeading(String(v.build_year).padStart(4, '0') + '-' + String(v.build_month).padStart(2, '0') + '-01') : v.build_year;
    group('Vehicle', [
      ['Type', v.vehicle_type], ['VIN', v.vin], ['Serial', v.manufacturer_serial], ['Plate', v.plate],
      ['Odometer unit', v.odometer_unit], ['In service', v.first_in_service_on && calendar(v.first_in_service_on)],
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
    group('Factory powertrain', [
      ['Engine', join(v.engine, v.engine_code)], ['Engine serial', v.engine_serial],
      ['Displacement', quantity(v.displacement_cc, 'cm³')], ['Fuel', v.fuel_type],
      ['Transmission', join(v.transmission, v.transmission_code)], ['Transmission serial', v.transmission_serial],
      ['Drive', v.drive_type], ['Axle', v.axle_code]
    ]);
    if (!cards.childElementCount) cards.append(element('p', 'No specifications recorded yet.', 'muted'));
    return cards;
  })();
}

async function installed(id) {
  const positions = [];
  let offset = 0;
  do {
    const {data} = await read('vehicles/' + id + '/wheel-installations?offset=' + offset);
    positions.push(...data.wheel_installations.filter(item => item.installed));
    // The API orders installed wheels before all closed periods.
    if (data.wheel_installations.some(item => !item.installed)) break;
    offset = data.next_offset;
  } while (offset != null);
  if (!positions.length) return [];
  const [wheels, tires, mounts, mileage] = await Promise.all([
    directory('wheels'), read('tires'), read('tire-mountings'), read('tire-mileage')
  ]);
  return positions.map(item => ({
    position: item.position, wheel: wheels.get(item.wheel_id),
    tire: tires.data.tires.find(t => t.id === item.tire_id),
    mounting: mounts.data.tire_mountings.find(m => m.id === item.tire_mounting_id),
    total: mileage.data.tire_mileage.find(m => m.tire_id === item.tire_id)
  }));
}

function fitment(container, id, unit) {
  const heading = element('div', null, 'row');
  heading.append(element('h3', 'Currently fitted'), historyLink(id, 'wheels', 'Wheel changes'));
  const cards = element('div', null, 'tiles fitment');
  cards.tabIndex = -1;
  container.append(heading, cards);
  sectionLoader(statusLine(container), 'installed wheels and tires', () => installed(id), positions => {
    if (!positions.length) cards.append(element('p', 'No current wheel installations recorded.', 'muted'));
    for (const {position, tire, mounting, wheel, total} of positions) {
      const card = element('section');
      card.append(element('h4', position.replaceAll('_', ' ')), element('strong', tire?.name || 'Tire unknown'));
      if (tire) {
        const size = join(tire.make, tire.model, tire.size_designation);
        if (size) card.append(element('small', size));
        if (tire.tin) card.append(element('small', 'TIN ' + tire.tin));
        const distance = unit === 'km' ? quantity(total?.known_km, 'km') : quantity(total?.known_miles, 'mi');
        card.append(element('p', distance ? distance + (total.incomplete ? ' recorded · partial' : ' on tire') : 'Mileage unknown'));
      }
      const date = mounting?.mounted_on;
      card.append(element('small', join(wheel, date && 'Mounted ' + calendar(date))));
      cards.append(card);
    }
    return cards;
  })();
}

function creditRow(credit) {
  const row = element('a', null, 'credit');
  row.href = '/app/work/' + credit.work_record_id;
  const info = element('span');
  info.append(element('strong', credit.service_name), element('small', join(calendar(credit.completed_on), meter(credit))));
  if (credit.notes) info.append(element('small', credit.notes, 'entry'));
  row.append(info, element('span', null, 'interval'));
  return row;
}

function completed(container, id, key) {
  const list = element('div', null, 'list credits');
  const more = element('button', 'Show older services');
  more.hidden = true;
  const credits = [];
  container.append(element('h3', 'Completed services'), list);
  const status = statusLine(container);
  container.append(more);
  pagedList({
    list, status, more, label: 'completed services', empty: 'No completed services recorded for this lamp.',
    fetchPage: offset => read('vehicles/' + id + '/service-credits?lamp=' + key + '&offset=' + offset),
    rows: data => data.credits.map(creditRow),
    rendered(data) {
      credits.push(...data.credits);
      const intervals = serviceIntervals(credits, data.next_offset != null);
      let longest = 0;
      for (const span of intervals.values()) longest = Math.max(longest, span.days);
      for (const [index, credit] of credits.entries()) {
        const span = intervals.get(credit);
        if (!span) continue;
        const label = element('small', 'Since previous ' + credit.service_name);
        const bar = element('span', null, 'interval-bar');
        bar.style.width = 100 * span.days / longest + '%';
        const value = join(count(span.days, 'day'), quantity(span.distance, credit.unit));
        list.children[index].lastElementChild.replaceChildren(label, element('strong', value), bar);
      }
    }
  })();
}

// Each load owns nodes inside this visit to a lamp. A late reply can
// finish in the detached section without replacing the next lamp's data.
export function instrument(container, vehicle, view, key) {
  const id = vehicle.id;
  const body = element('div', null, 'stack timeline-page');
  container.append(body);
  if (key === 'configuration') {
    configuration(body, id);
    fitment(body, id, view.unit || vehicle.odometer_unit);
  } else if (key === 'registration') {
    if (view.current_expires_on) body.append(element('p', 'Current coverage ends ' + calendar(view.current_expires_on)));
    if (view.remind_on) body.append(element('p', 'Reminder set for ' + calendar(view.remind_on)));
    recent(body, id, 'registration', 'Registration terms');
  } else if (key === 'work') {
    if (!view.open_work_count) body.append(element('p', 'No open visits.', 'muted'));
    recent(body, id, 'work', 'Recent visits');
  } else if (key === 'squawk') {
    recent(body, id, 'squawk', 'Report history');
  } else {
    if (key === 'tires') fitment(body, id, view.unit || vehicle.odometer_unit);
    completed(body, id, key);
  }
}
