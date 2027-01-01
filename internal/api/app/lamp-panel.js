import {lampRows, symbol} from './indicators.js';
import {$, element, pageSignal} from './shell.js';

export function lampControl(tag, {key, label, icon = key, png}, title = label) {
  const control = element(tag, null, 'lamp');
  control.dataset.key = key;
  control.title = title;
  control.setAttribute('aria-label', title);
  control.append(symbol(icon, png), element('span', label, 'lamp-name'));
  return control;
}

function balanceLamps(panel, width) {
  const lampWidth = matchMedia('(max-width: 36rem)').matches ? 37 : panel.classList.contains('compact') ? 72 : 104;
  const capacity = Math.max(4, Math.floor(width / lampWidth));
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
  const button = $('#lamp-format');
  const key = 'shadetree.lamps.compact';
  // The shell keeps main hidden through async page setup. Wait for a
  // measurable panel and disconnect before changing its row count.
  const reveal = new ResizeObserver(layout);
  pageSignal.addEventListener('abort', () => reveal.disconnect(), {once: true});
  window.addEventListener('resize', layout, {signal: pageSignal});
  function layout() {
    if (!panel.childElementCount) return;
    const width = panel.clientWidth;
    if (!width) {
      reveal.observe(panel);
      return;
    }
    reveal.disconnect();
    balanceLamps(panel, width);
  }
  function apply(compact) {
    panel.classList.toggle('compact', compact);
    button.textContent = compact ? 'Show labels' : 'Icons only';
  }
  try {
    apply(localStorage.getItem(key) === 'true');
  } catch {
    // Leave the labels visible if this browser blocks storage.
  }
  button.onclick = () => {
    const compact = !panel.classList.contains('compact');
    apply(compact);
    layout();
    try {
      localStorage.setItem(key, String(compact));
    } catch {
      // The choice still applies for this page.
    }
  };
  return controls => {
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.key;
    panel.replaceChildren(...controls);
    panel.hidden = button.hidden = false;
    layout();
    if (focus) controls.find(control => control.dataset.key === focus)?.focus({preventScroll: true});
  };
}
