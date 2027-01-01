import {$, element} from './shell.js';
import {darkInk, luminance, rgb} from './color.js';

// Everyone sharing a workshop browser sees the same presentation. Selection
// history and vehicle order still belong to the signed-in account.
const key = 'shadetree.picker.tint';
function loadTint() {
  const tint = {mode: matchMedia('(hover: hover)').matches ? 'hover' : 'all', hover: 44, all: 100};
  try {
    const saved = JSON.parse(localStorage.getItem(key));
    if (saved?.mode === 'hover' || saved?.mode === 'all') tint.mode = saved.mode;
    for (const name of ['hover', 'all']) {
      const value = saved?.[name];
      if (Number.isInteger(value) && value >= 0 && value <= 100) tint[name] = value;
    }
  } catch {
    // A blocked or malformed entry leaves the input-based defaults intact.
  }
  return tint;
}

function saveTint(tint) {
  try {
    localStorage.setItem(key, JSON.stringify(tint));
  } catch {
    // The in-memory values still work for the lifetime of this page.
  }
}

function mix(a, b, fraction) {
  return a.map((channel, i) => Math.round(channel + (b[i] - channel) * fraction));
}

// Choose ink against the actual blended surface. Secondary text can be
// quieter only as long as both labels keep at least 4.5:1 contrast.
function paintRows(picker, fraction) {
  const base = getComputedStyle(picker).backgroundColor.match(/\d+/g).map(Number);
  const surface = luminance(base) + .05;
  for (const row of picker.querySelectorAll('.colored')) {
    const hex = row.style.getPropertyValue('--vehicle-color');
    const fill = mix(base, rgb(hex), fraction);
    const fillLight = luminance(fill);
    const background = fillLight + .05;
    row.classList.toggle('faint', Math.max(background / surface, surface / background) < 1.16);
    const ink = darkInk(fillLight) ? [0, 0, 0] : [255, 255, 255];
    function foreground(strength) {
      for (; strength < 1; strength += .04) {
        const color = mix(fill, ink, strength);
        const light = luminance(color) + .05;
        if (Math.max(light / background, background / light) >= 4.55) return color;
      }
      return ink;
    }
    row.style.setProperty('--fill', 'rgb(' + fill + ')');
    row.style.setProperty('--text', 'rgb(' + foreground(.91) + ')');
    row.style.setProperty('--meta', 'rgb(' + foreground(.64) + ')');
  }
}

// Leave half a row visible at the edge of a scrolling list. Measure the
// actual rows because long garage names can wrap.
function fitChoices(choices) {
  const offset = choices.scrollTop;
  choices.style.maxHeight = '';
  const limit = choices.clientHeight;
  if (!limit || choices.scrollHeight <= limit) return;
  let height;
  for (const row of choices.children) {
    const middle = row.offsetTop + row.offsetHeight / 2;
    if (middle > limit) break;
    if (row !== choices.firstElementChild) height = middle;
  }
  if (height) choices.style.maxHeight = height + choices.clientTop + 'px';
  choices.scrollTop = offset;
}

export function setupPicker() {
  const picker = $('#picker');
  const choices = $('#choices');
  const tune = $('#tune');
  const drawer = $('#picker-drawer');
  const mode = $('#tint-mode');
  const slider = $('#tint');
  const tint = loadTint();
  const button = $('#switcher');
  pullToSelect(button, picker, choices);
  arrowKeys(button, picker);

  function render() {
    const hover = tint.mode === 'hover';
    const value = tint[tint.mode];
    mode.toggleAttribute('data-hover', hover);
    mode.title = hover ? 'Tint all rows' : 'Tint only on hover or focus';
    mode.querySelector('span').textContent = hover ? 'On hover' : 'All rows';
    slider.value = value;
    slider.setAttribute('aria-valuetext', value + '%');
    drawer.querySelector('output').value = value + '%';
    picker.toggleAttribute('data-all', !hover);
    drawer.style.setProperty('--amount', value / 100);
    paintRows(picker, value / 100);
  }

  function clearSample() {
    choices.querySelector('.sample')?.classList.remove('sample');
  }

  function sample() {
    clearSample();
    const bounds = choices.getBoundingClientRect();
    const visible = row => {
      if (!row) return false;
      const rect = row.getBoundingClientRect();
      return rect.bottom > bounds.top && rect.top < bounds.bottom;
    };
    let row = choices.querySelector('.colored[aria-current]');
    if (!visible(row)) row = [...choices.querySelectorAll('.colored')].find(visible);
    const color = row?.style.getPropertyValue('--vehicle-color') || 'var(--ink)';
    drawer.style.setProperty('--sample', slider.value === '0' ? 'var(--control)' : color);
    if (tint.mode === 'hover') row?.classList.add('sample');
  }

  function expand(open) {
    tune.setAttribute('aria-expanded', String(open));
    drawer.inert = !open;
    if (open) sample();
    else clearSample();
  }

  tune.onclick = () => expand(drawer.inert);
  slider.oninput = () => {
    tint[tint.mode] = slider.valueAsNumber;
    render();
    sample();
  };
  slider.onchange = () => saveTint(tint);
  mode.onclick = () => {
    tint.mode = tint.mode === 'hover' ? 'all' : 'hover';
    render();
    sample();
    saveTint(tint);
  };
  drawer.onfocusin = drawer.onpointerenter = sample;
  choices.onfocusin = choices.onpointerenter = choices.onpointerdown = clearSample;

  const scheme = matchMedia('(prefers-color-scheme: dark)');
  function escape(event) {
    if (event.key === 'Escape' && !drawer.inert) {
      event.preventDefault();
      expand(false);
      tune.focus({preventScroll: true});
    }
  }
  function layout() {
    fitChoices(choices);
    const focused = document.activeElement;
    const current = picker.contains(focused) ? focused : choices.querySelector('[aria-current]');
    if (choices.contains(current)) current.scrollIntoView({block: 'nearest'});
  }
  // An adaptive description can add or remove a line after opening.
  // Observe the rows and drawer independently of the list height.
  const resize = new ResizeObserver(layout);
  picker.onbeforetoggle = event => {
    if (event.newState === 'open') {
      render();
      resize.observe(drawer);
      for (const row of choices.children) resize.observe(row);
      window.addEventListener('resize', layout);
      scheme.addEventListener('change', render);
      document.addEventListener('keydown', escape);
    } else {
      resize.disconnect();
      window.removeEventListener('resize', layout);
      expand(false);
      scheme.removeEventListener('change', render);
      document.removeEventListener('keydown', escape);
    }
  };
}

function arrowKeys(button, picker) {
  button.onkeydown = event => {
    if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
    event.preventDefault();
    if (!picker.matches(':popover-open')) picker.showPopover({source: button});
    picker.querySelector('[aria-current]').focus();
  };
  picker.onkeydown = event => {
    // The slider handles its own arrows, Home and End.
    if (!event.target.matches('a') || event.altKey || event.ctrlKey || event.metaKey) return;
    const rows = [...picker.querySelectorAll('a')];
    const index = rows.indexOf(event.target);
    switch (event.key) {
      case 'ArrowDown': rows[Math.min(index + 1, rows.length - 1)].focus(); break;
      case 'ArrowUp': rows[Math.max(index - 1, 0)].focus(); break;
      case 'Home': rows[0].focus(); break;
      case 'End': rows.at(-1).focus(); break;
      default: return;
    }
    event.preventDefault();
  };
}

// The thumbnail's blob URL has already been revoked. Reuse its decoded
// pixels for the drag preview without retaining the original or fetching it again.
function previewIcon(row) {
  const icon = row.querySelector('.thumb, .mark');
  const image = icon.querySelector('img');
  if (!image) return icon.cloneNode(true);
  const canvas = element('canvas', null, 'thumb');
  const size = Math.min(image.naturalWidth, image.naturalHeight);
  canvas.width = canvas.height = Math.ceil(icon.offsetWidth * devicePixelRatio);
  const context = canvas.getContext('2d');
  if (!context) return element('span', row.querySelector('strong').textContent.slice(0, 2), 'thumb');
  context.drawImage(image, (image.naturalWidth - size) / 2, (image.naturalHeight - size) / 2,
    size, size, 0, 0, canvas.width, canvas.height);
  return canvas;
}

// Pulling from the opener is optional. Inside the list, links and scrolling
// stay native. Only an actual link under the pointer can commit a selection.
function pullToSelect(button, picker, choices) {
  let gesture;
  let suppressClick = false;
  function hit() {
    return document.elementFromPoint(gesture.x, gesture.y)?.closest('#picker a');
  }
  function preview(row) {
    if (row === gesture.row) return;
    gesture.row?.classList.remove('preview');
    gesture.row = row;
    button.querySelector('.preview')?.remove();
    if (!row) return;
    row.classList.add('preview');
    const label = element('span', row.querySelector('strong')?.textContent || 'Fleet');
    const box = element('span', null, 'preview');
    box.setAttribute('aria-hidden', 'true');
    box.append(previewIcon(row), label);
    button.append(box);
  }
  function follow() {
    const row = hit();
    preview(row);
    const rect = choices.getBoundingClientRect();
    // Scrolling can move a gap between rows under a stationary finger.
    const {x, y} = gesture;
    const inside = x >= rect.left && x < rect.right && y >= rect.top && y < rect.bottom;
    const direction = !inside ? 0 : y < rect.top + 22 ? -1 : y > rect.bottom - 22 ? 1 : 0;
    if (gesture.direction === direction) return;
    clearInterval(gesture.scroll);
    gesture.direction = direction;
    if (!direction) return;
    // Pause before scrolling so the first and last visible rows are easy to pick.
    const start = performance.now();
    gesture.scroll = setInterval(() => {
      if (performance.now() - start < 300) return;
      const before = choices.scrollTop;
      choices.scrollTop += direction * 5;
      if (choices.scrollTop === before) clearInterval(gesture.scroll);
      else follow();
    }, 20);
  }
  function finish(row) {
    const {id, controller, open, offset} = gesture;
    clearInterval(gesture.scroll);
    controller.abort();
    preview(null);
    gesture = null;
    if (button.hasPointerCapture(id)) button.releasePointerCapture(id);
    if (row && picker.isConnected) row.click();
    else if (!open && picker.matches(':popover-open')) picker.hidePopover();
    else choices.scrollTop = offset;
  }
  button.ondragstart = event => event.preventDefault();
  button.onpointerdown = event => {
    if (gesture || !event.isPrimary || event.button !== 0) return;
    suppressClick = false;
    const controller = new AbortController();
    const {signal} = controller;
    const id = event.pointerId;
    button.setPointerCapture(id);
    gesture = {id, controller, x: event.clientX, y: event.clientY,
      open: picker.matches(':popover-open'), offset: choices.scrollTop};
    function cancel() {
      suppressClick = true;
      finish();
    }
    window.addEventListener('blur', cancel, {signal});
    window.addEventListener('resize', cancel, {signal});
    document.addEventListener('pointerdown', e => {
      if (e.pointerId !== id) cancel();
    }, {capture: true, signal});
    picker.addEventListener('beforetoggle', e => {
      if (e.newState === 'closed') {
        gesture.open = true;
        cancel();
      }
    }, {signal});
    button.addEventListener('lostpointercapture', cancel, {signal});
    button.addEventListener('pointercancel', cancel, {signal});
    document.addEventListener('keydown', e => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        cancel();
      }
    }, {capture: true, signal});
  };
  button.onpointermove = event => {
    if (event.pointerId !== gesture?.id) return;
    if (!suppressClick) {
      if (Math.hypot(event.clientX - gesture.x, event.clientY - gesture.y) < 9) return;
      suppressClick = true;
      if (!gesture.open) picker.showPopover({source: button});
    }
    gesture.x = event.clientX;
    gesture.y = event.clientY;
    follow();
  };
  button.onpointerup = event => {
    if (event.pointerId !== gesture?.id) return;
    gesture.x = event.clientX;
    gesture.y = event.clientY;
    if (suppressClick) finish(hit());
    else {
      suppressClick = !button.contains(document.elementFromPoint(gesture.x, gesture.y));
      finish();
    }
  };
  button.onclick = event => {
    if (event.detail && suppressClick) event.preventDefault();
  };
}
