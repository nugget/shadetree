import {keepDraft} from './capture.js';
import {calendar, count, quantity} from './format.js';
import {primaryLamps, sameReminders, vehicleInstruments} from './indicators.js';
import {lampPanel} from './lamp-panel.js';
import {measurementEditor} from './measurement.js';
import {overview, showMeter} from './overview.js';
import {canEdit, $, Notice, pageSignal, plainClick, read, sectionLoader, start} from './shell.js';
import {selectedVehicle, vehicleBanner} from './vehicles.js';

// Fuel and Timeline have their own documents. The other instruments
// select views of the overview document without replacing staged edits.
export function startVehicleView(section, prepare) {
  start(async (user, preferences) => {
    const id = location.pathname.split('/')[3];
    const vehicle = await selectedVehicle(id, user, preferences.data);
    const home = $('#vehicle');
    home.textContent = vehicle.display_name;
    home.href = '/app/vehicle/' + id;
    vehicleBanner(vehicle);
    const title = section ? $('#section-title').textContent + ' · ' : '';
    document.title = title + vehicle.display_name + ' · ' + $('.brand strong').textContent;
    if (section) $('#vehicle-link').href = home.href;

    // Keep the page and editor usable during a status outage. A saved
    // reading also invalidates the comparison made by Look ahead.
    let panel;
    const measure = canEdit(user.role) && measurementEditor(vehicle, {
      preferences: preferences.data, overview: () => panel?.view,
      saved({reading, def}) {
        if (panel && (reading || def)) panel.meterChanged();
        else page.refresh?.();
      }
    });
    const page = prepare({vehicle, user, preferences: preferences.data, measure});
    overview(id, view => {
      panel = vehiclePanel(vehicle, view, section, page.refresh);
      const events = page.ready?.(panel);
      panel.start(events);
    });
  });
}

const join = (...parts) => parts.filter(Boolean).join(' · ');

function vehiclePanel(vehicle, view, section, refreshPage) {
  const home = $('#vehicle');
  const primary = lampPanel($('#primary-lamps'));
  const controls = lampPanel($('#lamps'));
  const toggle = $('#look-ahead');
  const drawer = $('#projection');
  const reset = $('#end-projection');
  const point = $('#projection-point');
  const offset = $('#projection-offset');
  const months = $('#months');
  const distance = $('#distance');
  const outlook = $('#outlook');
  const path = 'service-reminders?vehicle_id=' + vehicle.id;
  let current, pending, events;
  let projecting = false;
  let instruments = vehicleInstruments(view);

  const records = primaryLamps(vehicle.id, instruments);
  // Other documents link back to the vehicle. The target sections and
  // their aria-controls IDs exist only on the overview.
  function links(items) {
    if (!section) return items;
    return items.map(item => ({
      ...item, controls: undefined, href: item.href.startsWith('#') ? home.pathname + item.href : item.href
    }));
  }

  function render() {
    controls.render(links(current ? instruments.lamps : instruments.lamps.filter(item => !item.rules)));
  }

  function select(key) {
    primary.select(key);
    controls.select(key);
  }

  // A normal click must not replace a document that owns a pending write.
  for (const nav of [$('#overview'), $('#vehicle-link')]) {
    nav?.addEventListener('click', event => {
      const link = event.target.closest('a');
      if (!link) return;
      if (section && link.pathname === location.pathname && plainClick(event)) {
        // Stay on the current page, including timeline filters and drafts.
        event.preventDefault();
        $('#section-title').focus({preventScroll: true});
        $('#section-title').scrollIntoView({block: 'nearest'});
      } else if (link.pathname !== location.pathname) link.target = keepDraft() ? '_blank' : '_self';
    });
  }

  // A checkpoint may change the display unit. Use the new meter for
  // mileage and the next change, even if the reminders load slowly.
  const reloadMeter = sectionLoader($('#meter-refresh'), 'updated odometer',
    () => read('vehicles/' + vehicle.id + '/overview'), ({data}) => {
      for (const key of ['reading', 'unit', 'observed_on', 'as_of', 'def_report']) view[key] = data[key];
      showMeter(data);
      showPoint(data);
      instruments = vehicleInstruments(view, current);
      render();
      events?.meterUpdated();
      load(null, true);
      return $('#meter');
    }, () => events?.meterUpdated());
  function meterChanged() {
    refreshPage?.();
    if (projecting) backToToday();
    else reveal(false);
    toggle.disabled = true;
    events?.meterUpdating();
    reloadMeter();
  }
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
    $('.projection').hidden = false;
    render();
    events?.changed(refresh);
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
    return events?.target() || toggle;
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
      events?.projectionChanged();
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

  return {
    view, records, select, meterChanged,
    get instruments() { return instruments; },
    get projecting() { return projecting; },
    start(handlers) {
      events = handlers;
      $('#hold').href = (section ? home.pathname : '') + instruments.squawks.href;
      primary.render(links(records));
      render();
      select(section);
      events?.changed();
      load();
    },
    reload() {
      reveal(false);
      toggle.disabled = true;
      load();
    }
  };
}
