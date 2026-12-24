import {quantity} from './format.js';
import {$, pageSignal} from './shell.js';
import {streetMap} from './street-map.js';

// Keep distances and editing independent of tile availability.
const meters = 111200;
const longitude = degrees => (degrees + 540) % 360 - 180;
const eastScale = center => meters * Math.cos(center.latitude * Math.PI / 180);

function offset(center, point) {
  return [longitude(point.longitude - center.longitude) * eastScale(center),
    (center.latitude - point.latitude) * meters];
}

export function neighbors(recent, center) {
  if (center.latitude == null || center.location_accuracy_m > 100) return [];
  return recent.flatMap(fill => {
    if (fill.latitude == null || fill.location_accuracy_m > 100) return [];
    const distance = Math.hypot(...offset(center, fill));
    return distance <= 100 ? [{fill, distance: Math.round(distance)}] : [];
  });
}

function draw(canvas, points, center, fix, grid, mapped) {
  const ctx = canvas.getContext('2d');
  const styles = getComputedStyle(canvas);
  const ink = styles.color;
  const paper = getComputedStyle(canvas.closest('.panel, dialog')).backgroundColor;
  const {width, height} = canvas;
  const step = width / 6;
  const scale = step / grid;
  ctx.clearRect(0, 0, width, height);
  ctx.save();
  ctx.translate(width / 2, height / 2);
  const [x, y] = offset(center, fix).map(d => d * scale);
  if (!mapped) {
    // Anchor the grid to the original fix while the pin moves.
    ctx.fillStyle = styles.borderTopColor;
    for (let i = -4; i <= 4; i++) {
      ctx.fillRect(x % step + step * i, -height / 2, 2, height);
      ctx.fillRect(-width / 2, y % step + step * i, width, 2);
    }
  }
  function circle(x, y, radius, color) {
    ctx.beginPath();
    ctx.arc(x, y, radius, 0, Math.PI * 2);
    ctx.fillStyle = color;
    ctx.fill();
  }
  ctx.globalAlpha = .13;
  if (fix.location_accuracy_m) circle(x, y, fix.location_accuracy_m * scale, ink);
  ctx.globalAlpha = 1;
  circle(x, y, step * .045, ink);
  for (const point of points) {
    const [dx, dy] = offset(center, point);
    circle(dx * scale, dy * scale, step * .11, paper);
    circle(dx * scale, dy * scale, step * .085, styles.outlineColor);
  }
  const radius = step * .15;
  circle(0, 0, radius * 1.25, paper);
  circle(0, 0, radius, ink);
  circle(0, 0, radius * .38, paper);
  ctx.restore();
}

export function positionMap(recent, place) {
  const points = () => recent.filter(p => p.latitude != null && !(p.location_accuracy_m > 100));
  const dialog = $('#edit-position');
  const canvas = $('.local-map');
  const tile = $('#map');
  const levels = [2, 5, 10, 20, 50, 100];
  let fix, center, level, drag;

  const previewGrid = 40;
  const preview = tile.parentElement;
  const editor = canvas.parentElement;
  const streets = streetMap(paint, pageSignal);
  function paint(view, mapped) {
    if (!fix || pageSignal.aborted) return;
    if (view === preview) {
      draw(tile.querySelector('canvas'), points(), fix, fix, previewGrid, mapped);
    } else {
      draw(canvas, points(), center, fix, levels[level], mapped);
      $('#map-scale').value = mapped ? quantity(6 * levels[level], 'm') + ' across' : quantity(levels[level], 'm') + ' per square';
    }
  }

  function render(newFix = false) {
    if (preview.hidden || pageSignal.aborted) return;
    const view = dialog.open ? editor : preview;
    paint(view, view.classList.contains('mapped'));
    streets(view, dialog.open ? center : fix, 6 * (dialog.open ? levels[level] : previewGrid), newFix);
  }

  function update() {
    render();
    $('#closer').disabled = level === 0;
    $('#farther').disabled = level === levels.length - 1;
    $('#pin').textContent = center.latitude.toFixed(6) + ', ' + center.longitude.toFixed(6) +
      ' · ' + quantity(Math.round(Math.hypot(...offset(center, fix))), 'm') + ' from original';
    $('#place').disabled = center.latitude.toFixed(6) === fix.latitude.toFixed(6) &&
      center.longitude.toFixed(6) === fix.longitude.toFixed(6);
  }
  function move(start, dx, dy) {
    const scale = 6 * levels[level] / canvas.getBoundingClientRect().width;
    center = {
      latitude: Math.max(-89.9, Math.min(89.9, start.latitude - dy * scale / meters)),
      longitude: longitude(start.longitude + dx * scale / eastScale(start))
    };
    update();
  }
  tile.onclick = () => {
    center = fix;
    level = 3;
    drag = null;
    dialog.showModal();
    update();
    canvas.focus();
  };
  $('#closer').onclick = () => { level--; update(); };
  $('#farther').onclick = () => { level++; update(); };
  canvas.onwheel = event => {
    event.preventDefault();
    level = Math.max(0, Math.min(levels.length - 1, level + Math.sign(event.deltaY)));
    update();
  };
  canvas.onkeydown = event => {
    const step = canvas.getBoundingClientRect().width / 30;
    const delta = {ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step]}[event.key];
    if (!delta) return;
    event.preventDefault();
    move(center, ...delta);
  };
  canvas.onpointerdown = event => {
    if (!event.isPrimary || event.button !== 0) return;
    canvas.setPointerCapture(event.pointerId);
    drag = {id: event.pointerId, start: center, x: event.clientX, y: event.clientY};
  };
  canvas.onpointermove = event => {
    if (drag?.id !== event.pointerId) return;
    const dx = drag.x - event.clientX, dy = drag.y - event.clientY;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    drag.moved = true;
    move(drag.start, dx, dy);
  };
  canvas.onpointerup = event => {
    if (drag?.id !== event.pointerId || drag.moved) return;
    const bounds = canvas.getBoundingClientRect();
    move(center, event.clientX - bounds.left - bounds.width / 2, event.clientY - bounds.top - bounds.height / 2);
  };
  canvas.onlostpointercapture = () => { drag = null; };
  dialog.onclose = () => render();
  $('#cancel-pin').onclick = () => dialog.close();
  $('#place').onclick = () => {
    dialog.close();
    place({latitude: +center.latitude.toFixed(6), longitude: +center.longitude.toFixed(6), location_source: 'manual'});
  };
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => render(), {signal: pageSignal});
  return position => {
    const changed = position?.latitude !== fix?.latitude || position?.longitude !== fix?.longitude;
    fix = position;
    preview.hidden = !fix || Math.abs(fix.latitude) > 89.9;
    if (preview.hidden) streets(null);
    else render(changed);
  };
}
