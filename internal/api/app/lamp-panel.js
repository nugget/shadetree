import {lampRows} from './indicators.js';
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

function balanceLamps(panel, width) {
  const phone = matchMedia('(max-width: 36rem)').matches;
  const lampWidth = panel.classList.contains('compact') ? (phone ? 44 : 72) : (phone ? 92 : 104);
  const capacity = Math.max(1, Math.floor(width / lampWidth));
  const rows = lampRows(panel.childElementCount, capacity);
  const starts = panel.querySelectorAll('[data-row-start]');
  if (starts.length === rows.length) return;
  // Two tracks per lamp let the shorter rows start half a lamp in.
  panel.style.setProperty('--lamp-tracks', rows[0] * 2);
  for (const lamp of starts) delete lamp.dataset.rowStart;
  let first = 0;
  for (const size of rows) {
    panel.children[first].dataset.rowStart = size === rows[0] ? 'full' : 'inset';
    first += size;
  }
}

export function lampPanel(panel, activate) {
  // The shell keeps main hidden through async page setup. Wait for a
  // measurable panel and disconnect before changing its row count.
  const reveal = new ResizeObserver(layout);
  pageSignal.addEventListener('abort', () => reveal.disconnect(), {once: true});
  window.addEventListener('resize', layout, {signal: pageSignal});
  document.addEventListener('labelchange', layout, {signal: pageSignal});
  function layout() {
    if (!panel.childElementCount) return;
    panel.classList.toggle('compact', document.documentElement.classList.contains('compact-controls'));
    const width = panel.clientWidth;
    if (!width) {
      reveal.observe(panel);
      return;
    }
    reveal.disconnect();
    balanceLamps(panel, width);
  }
  let selected;
  function select(key) {
    selected = key;
    for (const control of panel.children) {
      if (control.dataset.key === key) control.setAttribute('aria-current', 'page');
      else control.removeAttribute('aria-current');
    }
  }
  function render(lamps) {
    const controls = lamps.map(lamp => lampControl(lamp, activate));
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.key;
    panel.replaceChildren(...controls);
    panel.hidden = false;
    select(selected);
    layout();
    if (focus) controls.find(control => control.dataset.key === focus)?.focus({preventScroll: true});
  }
  return {render, select};
}
