import {$, element, read, sectionLoader} from './shell.js';
import {pressureReference} from './tire-pressure.js';
import {label, layoutNames, layoutOf, layouts, tirePositions} from './wheel-layout.js';

// The buttons follow the gauge blades. Leave the keyboard available for
// precise measurements from a different tool.
function padGauge(inputs) {
  const position = $('#pad-position');
  let target;
  function select(input) {
    target = input;
    position.textContent = input.labels[0].textContent;
    for (const field of inputs) field.classList.toggle('gauge-target', field === input);
  }
  select(inputs[0]);
  for (const input of inputs) input.onfocus = () => select(input);
  for (const button of document.querySelectorAll('.gauge-sizes button')) {
    button.onclick = () => {
      target.value = button.textContent;
      select(inputs.find(field => !field.value.trim()) || target);
    };
  }
}

function readingField(position, required) {
  const text = label(position);
  const field = element('label', text[0].toUpperCase() + text.slice(1));
  const input = element('input');
  input.inputMode = 'decimal';
  input.dataset.position = position;
  input.required = Boolean(required);
  field.append(input);
  return field;
}

// Keep each value with its exact position when the driver changes layouts.
// A rear reading cannot become a rear inner or outer reading by accident.
function readingGrid(metric) {
  const single = $('#one-reading');
  const wheels = $('#wheel-readings');
  const grid = $('#wheel-values');
  const fields = new Map();
  return (key, positions) => {
    const names = layouts[key] || (key === 'custom' ? positions : []);
    single.hidden = single.disabled = key !== 'single';
    wheels.hidden = wheels.disabled = !names.length;
    grid.replaceChildren(...names.map(position => {
      if (!fields.has(position)) fields.set(position, readingField(position, metric.complete));
      return fields.get(position);
    }));
    if (metric?.key === 'pads') padGauge([...grid.querySelectorAll('input')]);
  };
}

function addCustom(layout, session) {
  if (session.suggested === 'custom') layout.add(new Option(session.positions.length + ' · Custom', 'custom'));
}

function layoutOptions(layout, metric, session, original) {
  const draw = readingGrid(metric);
  const feedback = $('#wheel-feedback');
  // Corrections must keep the original slots, including a partial check.
  // Today's equipment may have changed since the observation.
  layout.disabled = Boolean(original);
  if (original) {
    const positions = new Map(original.map(r => [r.position, r.value]));
    const names = [...positions.keys()];
    const key = !names[0] ? 'single' : layoutOf(names) || 'custom';
    const title = key === 'single' ? 'Single reading' : layoutNames[key] || 'As recorded';
    layout.replaceChildren(new Option(title, key));
    feedback.hidden = true;
    draw(key, names);
    for (const input of document.querySelectorAll('#wheel-values input')) {
      input.value = positions.get(input.dataset.position);
    }
    return;
  }
  // Brake pads are measured at the four wheel ends, even with dual tires.
  let key = metric?.complete ? 'car' : 'single';
  if (metric?.tire) key = session.choice || session.suggested || '';
  layout.replaceChildren();
  feedback.hidden = Boolean(key);
  if (!key) {
    const prompt = new Option('Wheel layout…', '');
    prompt.disabled = true;
    layout.add(prompt);
  }
  if (!metric?.complete) layout.add(new Option('Single reading', 'single'));
  if (metric?.tire) addCustom(layout, session);
  for (const [id, name] of Object.entries(layoutNames)) layout.add(new Option(name, id));
  layout.value = key;
  layout.onchange = () => {
    if (metric?.tire && layout.value !== 'single') session.choice = layout.value;
    feedback.hidden = true;
    draw(layout.value, session.positions);
  };
  draw(key, session.positions);
}

// One equipment lookup per open dialog. A late response can suggest a
// layout only while the same vehicle still awaits a choice.
export function wheelReadings(dialog) {
  const layout = $('#measurement-layout');
  let active;
  const showPressures = pressureReference(dialog, () => active.id);
  const load = sectionLoader($('#wheel-status'), 'wheel positions', session =>
    read('vehicles/' + session.id + '/wheel-equipment'), ({data}, session) => {
    const positions = tirePositions(data);
    session.positions = positions;
    session.suggested = positions.length ? layoutOf(positions) || 'custom' : 'car';
    if (active === session && session.metric?.tire) {
      if (layout.value) addCustom(layout, session);
      else layoutOptions(layout, session.metric, session);
    }
    return layout;
  });

  return id => {
    const session = active = {id};
    return (metric, original) => {
      if (metric?.key === 'pressure') showPressures();
      session.metric = metric;
      layoutOptions(layout, metric, session, original);
      if (metric?.tire && !original && !session.started) {
        session.started = true;
        load(session);
      }
    };
  };
}
