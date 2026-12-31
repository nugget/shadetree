import {lampRows} from './indicators.js';
import {$, pageSignal} from './shell.js';

export function balanceLamps(panel) {
  if (!panel.childElementCount) return;
  const lampWidth = matchMedia('(max-width: 36rem)').matches ? 37 : panel.classList.contains('compact') ? 72 : 104;
  const capacity = Math.max(4, Math.floor(panel.clientWidth / lampWidth));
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

export function lampFormat(panel) {
  const button = $('#lamp-format');
  const key = 'shadetree.lamps.compact';
  function apply(compact) {
    panel.classList.toggle('compact', compact);
    balanceLamps(panel);
    button.textContent = compact ? 'Show labels' : 'Icons only';
  }
  window.addEventListener('resize', () => balanceLamps(panel), {signal: pageSignal});
  try {
    apply(localStorage.getItem(key) === 'true');
  } catch {
    // Leave the labels visible if this browser blocks storage.
  }
  button.onclick = () => {
    const compact = !panel.classList.contains('compact');
    apply(compact);
    try {
      localStorage.setItem(key, String(compact));
    } catch {
      // The choice still applies for this page.
    }
  };
}
