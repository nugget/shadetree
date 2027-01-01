import {foldedPrimary, lampColumns} from './indicators.js';
import {element, pageSignal} from './shell.js';

export function symbol(key, png) {
  if (png) {
    const mask = document.createElement('span');
    mask.className = 'custom-symbol';
    mask.style.maskImage = 'url("data:image/png;base64,' + png + '")';
    mask.setAttribute('aria-hidden', 'true');
    return mask;
  }
  const icons = document.querySelector('#dashboard-icons').content;
  return icons.querySelector('[data-symbol="' + key + '"]').cloneNode(true);
}

function lampControl(lamp, activate) {
  const control = element(lamp.href ? 'a' : 'button', null, 'lamp');
  if (lamp.rules) control.classList.add('service-lamp');
  if (lamp.id) control.id = lamp.id;
  if (lamp.href) control.href = lamp.href;
  else control.onclick = () => activate(lamp);
  control.dataset.key = lamp.key;
  if (lamp.state) control.dataset.state = lamp.state;
  control.title = lamp.title;
  control.setAttribute('aria-label', lamp.title);
  if (lamp.controls) control.setAttribute('aria-controls', lamp.controls);
  control.append(symbol(lamp.icon, lamp.png), element('span', lamp.label, 'lamp-name'));
  if (lamp.mark) control.append(element('span', lamp.mark, 'lamp-mark'));
  return control;
}

function dynamicColumns(count, width, compact) {
  const phone = matchMedia('(max-width: 36rem)').matches;
  const lampWidth = compact ? (phone ? 44 : 72) : (phone ? 92 : 104);
  const capacity = Math.max(1, Math.floor(width / lampWidth));
  return lampColumns(count, capacity);
}

export function lampPanel(panel, activate) {
  const primary = panel.classList.contains('primary-lamps');
  let lamps = [];
  let folded;
  let selected;
  // The shell keeps main hidden through async page setup. Wait for a
  // measurable panel and disconnect before changing its row count.
  const reveal = new ResizeObserver(layout);
  pageSignal.addEventListener('abort', () => reveal.disconnect(), {once: true});
  window.addEventListener('resize', layout, {signal: pageSignal});
  document.addEventListener('labelchange', layout, {signal: pageSignal});
  function layout() {
    if (!lamps.length) return;
    const compact = document.documentElement.classList.contains('compact-controls');
    panel.classList.toggle('compact', compact);
    const width = panel.clientWidth;
    const narrow = primary && width > 0 && width < (compact ? 352 : 680);
    if (width) {
      reveal.disconnect();
      const tracks = primary ? (narrow ? 4 : 8) : dynamicColumns(lamps.length, width, compact);
      panel.style.setProperty('--lamp-tracks', tracks);
    } else reveal.observe(panel);
    if (folded === narrow) return;
    folded = narrow;
    const controls = (folded ? foldedPrimary(lamps) : lamps).map(lamp => lampControl(lamp, activate));
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.key;
    panel.replaceChildren(...controls);
    select(selected);
    if (focus) controls.find(control => control.dataset.key === focus)?.focus({preventScroll: true});
  }
  function select(key) {
    selected = key;
    for (const control of panel.children) {
      if (control.dataset.key === key) control.setAttribute('aria-current', 'page');
      else control.removeAttribute('aria-current');
    }
  }
  function render(items) {
    lamps = items;
    folded = undefined;
    panel.hidden = !lamps.length;
    if (panel.hidden) panel.replaceChildren();
    else layout();
  }
  return {render, select};
}
