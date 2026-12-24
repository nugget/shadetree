import {$, Notice, report} from './shell.js';

// Source coordinates stay independent of the preview size and screen density.
function cropControls(dialog, image, shape) {
  const canvas = dialog.querySelector('canvas');
  const zoom = dialog.querySelector('input');
  const percent = dialog.querySelector('output');
  const {naturalWidth: width, naturalHeight: height} = image;
  const side = Math.min(width, height);
  const wide = shape === 'logo';
  const frameWidth = wide ? width : side;
  const frameHeight = wide ? height : side;
  let x, y, w, h, drag;

  function draw(target, limit) {
    const scale = Math.min(1, limit / Math.max(w, h));
    target.width = Math.max(1, Math.round(w * scale));
    target.height = Math.max(1, Math.round(h * scale));
    const context = target.getContext('2d');
    context.imageSmoothingQuality = 'high';
    context.drawImage(image, x - w / 2, y - h / 2, w, h, 0, 0, target.width, target.height);
  }

  function render() {
    w = frameWidth * 100 / zoom.valueAsNumber;
    h = frameHeight * 100 / zoom.valueAsNumber;
    x = Math.max(w / 2, Math.min(x, width - w / 2));
    y = Math.max(h / 2, Math.min(y, height - h / 2));
    percent.value = zoom.value + '%';
    zoom.setAttribute('aria-valuetext', percent.value);
    draw(canvas, 640);
  }

  function reset() {
    zoom.value = '100';
    x = width / 2;
    y = height / 2;
    render();
  }

  zoom.oninput = render;
  dialog.querySelector('.reset').onclick = reset;
  canvas.style.maxWidth = 'min(22rem, ' + (42 * frameWidth / frameHeight) + 'dvh)';
  canvas.classList.toggle('round', shape === 'avatar');
  canvas.onpointerdown = event => {
    if (!event.isPrimary || event.button !== 0) return;
    canvas.setPointerCapture(event.pointerId);
    drag = {id: event.pointerId, x, y, startX: event.clientX, startY: event.clientY};
  };
  canvas.onpointermove = event => {
    if (drag?.id !== event.pointerId) return;
    if (Math.hypot(event.clientX - drag.startX, event.clientY - drag.startY) < 4 && !drag.moved) return;
    drag.moved = true;
    x = drag.x - (event.clientX - drag.startX) * w / canvas.clientWidth;
    y = drag.y - (event.clientY - drag.startY) * h / canvas.clientHeight;
    render();
  };
  canvas.onpointerup = event => {
    if (drag?.id !== event.pointerId || drag.moved) return;
    const bounds = canvas.getBoundingClientRect();
    x += ((event.clientX - bounds.left) / bounds.width - 0.5) * w;
    y += ((event.clientY - bounds.top) / bounds.height - 0.5) * h;
    render();
  };
  canvas.onlostpointercapture = () => { drag = null; };
  canvas.onkeydown = event => {
    const step = event.shiftKey ? 0.1 : 0.02;
    switch (event.key) {
      case 'ArrowLeft': x += w * step; break;
      case 'ArrowRight': x -= w * step; break;
      case 'ArrowUp': y += h * step; break;
      case 'ArrowDown': y -= h * step; break;
      default: return;
    }
    event.preventDefault();
    render();
  };
  reset();

  // Leave headroom for the server's independent PNG encoder. Keep detail
  // in transparent artwork and reduce noisy photographs until they fit.
  return async limit => {
    const output = document.createElement('canvas');
    while (limit > 0) {
      draw(output, limit);
      const blob = await new Promise(resolve => output.toBlob(resolve, 'image/png'));
      if (!blob) throw new Notice('Could not prepare this image. Try a smaller photo.');
      if (blob.size <= 1.5 * 1024 * 1024) return blob;
      limit = Math.floor(limit * 0.8);
    }
    throw new Notice('Could not prepare this image. Try a smaller photo.');
  };
}

async function edit(file, {title, description, action, shape, limit, save}) {
  const dialog = $('#image-editor').content.firstElementChild.cloneNode(true);
  const form = dialog.querySelector('form');
  const crop = dialog.querySelector('.crop');
  const status = dialog.querySelector('[role=status]');
  const button = dialog.querySelector('.primary');
  dialog.querySelector('h2').textContent = title;
  dialog.querySelector('.muted').textContent = description;
  button.textContent = action;
  dialog.querySelector('.cancel').onclick = () => dialog.close();
  dialog.oncancel = event => { if (form.inert) event.preventDefault(); };
  dialog.onclose = () => dialog.remove();
  $('main').append(dialog);
  dialog.showModal();

  const image = new Image();
  const url = URL.createObjectURL(file);
  let encode;
  try {
    image.src = url;
    await image.decode();
    if (!dialog.open || !dialog.isConnected) return;
    if (!image.naturalWidth || !image.naturalHeight) throw new Error('Missing image dimensions');
    encode = cropControls(dialog, image, shape);
  } catch {
    report(new Notice('This browser could not open the image. Try a JPEG or PNG.'), status);
    return;
  } finally {
    URL.revokeObjectURL(url);
  }
  status.textContent = '';
  crop.hidden = false;
  button.disabled = false;
  crop.querySelector('canvas').focus();

  // If a write was interrupted, keep identical bytes for the retry.
  let prepared;
  form.onsubmit = async event => {
    event.preventDefault();
    if (form.inert || !dialog.open) return;
    form.inert = true;
    status.classList.remove('error');
    status.textContent = 'Preparing image…';
    try {
      prepared ??= await encode(limit);
      if (!dialog.isConnected) return;
      status.textContent = 'Saving…';
      await save(prepared);
      dialog.close();
    } catch (error) {
      if (prepared) {
        crop.inert = true;
        if (error instanceof Notice) {
          button.hidden = true;
          dialog.querySelector('.cancel').textContent = 'Close';
        } else {
          button.textContent = 'Retry';
        }
      }
      report(error, status);
    } finally {
      form.inert = false;
    }
  };
}

// Use the same local editor for a file picker selection and a dropped file.
export function imagePicker(zone, options) {
  const input = zone.querySelector('input[type=file]');
  input.onchange = () => {
    const file = input.files[0];
    input.value = '';
    if (file) edit(file, options);
  };
  zone.ondragover = event => {
    event.preventDefault();
    if (input.matches(':disabled')) return;
    event.dataTransfer.dropEffect = 'copy';
    zone.classList.add('dropping');
  };
  zone.ondragleave = event => {
    if (!zone.contains(event.relatedTarget)) zone.classList.remove('dropping');
  };
  zone.ondrop = event => {
    event.preventDefault();
    zone.classList.remove('dropping');
    if (input.matches(':disabled')) return;
    const files = event.dataTransfer.files;
    if (files.length !== 1) return report(new Notice('Drop one image at a time.'), options.status);
    edit(files[0], options);
  };
}
