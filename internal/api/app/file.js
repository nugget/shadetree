import {$, displayImage, element, Notice, read, request} from './shell.js';
import {startWithPicker} from './vehicles.js';
import {download} from './media.js';

const id = location.pathname.split('/').pop();
const path = 'media/' + id;

// Never interpolate a submitted title, source or filename into agent instructions.
function handoff(original) {
  const base = location.origin + '/api/v1/' + path;
  const reference = [
    'Shadetree media ID ' + id,
    'SHA-256 ' + original.sha256,
    'Metadata GET ' + base,
    'Original GET ' + base + '/content',
    'File page ' + location.origin + location.pathname
  ].join('\n');
  const status = $('#copy-status');
  const manual = $('#manual-copy');
  $('#copy-reference').onclick = async () => {
    try {
      await navigator.clipboard.writeText(reference);
      manual.hidden = true;
      status.textContent = 'File reference copied.';
    } catch {
      if (!manual.isConnected) return;
      status.textContent = 'Copy the selected reference to share with your agent.';
      manual.hidden = false;
      const field = manual.querySelector('textarea');
      field.value = reference;
      field.focus();
      field.select();
    }
  };
}

function details(original) {
  const metadata = $('#metadata');
  for (const [label, value] of [
    ['Source', original.source], ['Source reference', original.source_reference],
    ['File type', original.content_type], ['Size', original.byte_size.toLocaleString() + ' bytes'],
    ['Media ID', id], ['SHA-256', original.sha256]
  ]) {
    if (!value) continue;
    const pair = element('div');
    pair.append(element('dt', label, 'muted'), element('dd', value));
    metadata.append(pair);
  }
}

async function preview(name, isPDF) {
  const target = $('#preview');
  const status = $('#preview-status');
  const zoom = $('#zoom');
  const retry = $('#retry-preview');
  retry.hidden = true;
  status.textContent = 'Loading preview…';
  try {
    const response = await request(path + '/preview');
    if (response.status === 204) {
      status.textContent = 'No preview available. Download the original to open this file.';
      return;
    }
    await displayImage(response, [target], 'Preview of ' + name);
    if (!target.isConnected) return;
    target.hidden = false;
    status.textContent = isPDF ? 'First page only. Download the original for all pages.' : '';
    const image = target.querySelector('img');
    const width = new ResizeObserver(() => {
      if (!target.isConnected) return width.disconnect();
      zoom.hidden = !target.classList.contains('actual') && image.naturalWidth <= target.clientWidth;
    });
    width.observe(target);
    zoom.onclick = () => {
      const actual = target.classList.toggle('actual');
      zoom.textContent = actual ? 'Fit to width' : 'Actual size';
      if (actual) {
        target.tabIndex = 0;
        target.setAttribute('role', 'region');
        target.setAttribute('aria-label', 'Full size preview');
      } else {
        target.removeAttribute('tabindex');
        target.removeAttribute('role');
        target.removeAttribute('aria-label');
      }
    };
  } catch (error) {
    if (!target.isConnected) return;
    if (error instanceof Notice) {
      status.textContent = error.message;
      return;
    }
    status.textContent = 'Preview temporarily unavailable. You can still download the original.';
    retry.hidden = false;
    retry.onclick = () => preview(name, isPDF);
  }
}

startWithPicker(async () => {
  if (!/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(id)) throw new Notice('Invalid file ID.');
  const {data} = await read(path);
  const heading = $('#filename');
  if (!heading) return;
  const name = data.original_filename || 'Original file';
  heading.textContent = name;
  document.title = name + ' · ' + $('.brand strong').textContent;
  download($('#download'), id, data);
  details(data);
  handoff(data);
  // Keep a slow renderer independent of the download and handoff actions.
  void preview(name, /^application\/pdf(?:;|$)/i.test(data.content_type) || /\.pdf$/i.test(name));
});
