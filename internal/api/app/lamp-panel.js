import {lampRows, symbol} from './indicators.js';
import {element, pageSignal} from './shell.js';

export function lampControl(tag, {key, label, icon = key, png}, title = label) {
  const control = element(tag, null, 'lamp');
  control.dataset.key = key;
  control.title = title;
  control.setAttribute('aria-label', title);
  control.append(symbol(icon, png), element('span', label, 'lamp-name'));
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

export function lampPanel(panel) {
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
  return controls => {
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.key;
    panel.replaceChildren(...controls);
    panel.hidden = false;
    layout();
    if (focus) controls.find(control => control.dataset.key === focus)?.focus({preventScroll: true});
  };
}
