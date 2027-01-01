import {element, pageSignal} from './shell.js';

const lines = new WeakMap();

// Measure with the line's actual typeface and spacing. Insert all the
// samples before reading any widths so a fleet only needs one layout.
function fit(entries) {
  if (pageSignal.aborted) return;
  const rows = [];
  for (const {target, contentRect} of entries) {
    const line = lines.get(target);
    if (!line || !target.isConnected || (!contentRect.width && !contentRect.height)) continue;
    const samples = contentRect.width ? line.choices.map(text => element('span', text, 'text-sample')) : [];
    target.append(...samples);
    rows.push({target, samples, width: contentRect.width});
  }
  const matches = rows.map(({samples, width}) =>
    samples.find(sample => sample.getBoundingClientRect().width <= width));
  rows.forEach(({target}, index) => {
    target.textContent = matches[index]?.textContent || '';
  });
}

// Omitting a line changes its height. Write outside the resize callback
// so that change can be delivered in the next layout.
const observer = new ResizeObserver(entries => requestAnimationFrame(() => fit(entries)));
pageSignal.addEventListener('abort', () => observer.disconnect(), {once: true});

// The parent gives the line its width. Keep the full description available
// to assistive technology even when no alternative fits on screen.
export function adaptiveText(target, choices) {
  let line = lines.get(target);
  if (!line) {
    line = {full: element('span', null, 'sr-only')};
    lines.set(target, line);
    target.after(line.full);
    target.classList.add('adaptive-text');
    target.setAttribute('aria-hidden', 'true');
    // Reserve one line on first paint, including in a closed picker.
    target.textContent = choices[0] || '';
  }
  line.choices = choices;
  target.title = line.full.textContent = choices[0] || '';
  observer.unobserve(target);
  if (choices.length) observer.observe(target);
  else target.textContent = '';
}

export function clearAdaptiveText(container) {
  for (const target of container.querySelectorAll('.adaptive-text')) observer.unobserve(target);
}
