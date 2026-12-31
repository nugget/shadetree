import {fileSize} from './format.js';
import {displayImage, element, Notice, pageAction, pageSignal, report, request, setStatus} from './shell.js';

// Native pickers replace their FileList on each selection. Take the files
// immediately and allow the same input to be used again, even for another
// shot with the same name. Cancelling leaves earlier selections alone.
export function onFiles(group, status, add) {
  for (const input of group.querySelectorAll('input[type=file]')) {
    input.onchange = () => {
      const files = [...input.files];
      input.value = '';
      if (!files.length || pageSignal.aborted || input.matches(':disabled') || input.closest('[inert]')) return;
      if (files.some(file => !file.size || file.size > 128 * 1024 * 1024)) {
        return report(new Notice('Choose nonempty files up to 128 MiB each.'), status);
      }
      setStatus(status);
      add(files);
    };
  }
}

function fileThumb(name) {
  const extension = name?.match(/\.([a-z0-9]{1,5})$/i)?.[1];
  const thumb = element('span', extension?.toUpperCase() || 'FILE', 'thumb');
  thumb.setAttribute('aria-hidden', 'true');
  return thumb;
}

// Keep previews local and optional. The form owns the save and retry keys.
// Reading the selection returns the original files in the order added.
export function attachmentPicker(form, status) {
  const picker = form.querySelector('.attachment-picker');
  const list = picker.querySelector('.selected-files');
  const selected = new Map();
  function remove(row) {
    const {url} = selected.get(row);
    if (url) URL.revokeObjectURL(url);
    selected.delete(row);
    row.remove();
  }
  function clear() {
    for (const row of selected.keys()) remove(row);
  }
  form.addEventListener('reset', clear);
  pageSignal.addEventListener('abort', clear, {once: true});
  onFiles(picker, status, files => {
    for (const file of files) {
      const row = element('div');
      const thumb = fileThumb(file.name);
      let url;
      if (/^image\/(jpeg|png|webp|gif|avif|heic|heif)$/i.test(file.type)) {
        const image = new Image();
        image.alt = '';
        image.loading = 'lazy';
        const fallback = thumb.firstChild;
        image.onload = () => fallback.remove();
        image.onerror = () => image.remove();
        url = URL.createObjectURL(file);
        image.src = url;
        thumb.append(image);
      }
      const discard = element('button', 'Remove');
      discard.type = 'button';
      discard.setAttribute('aria-label', 'Remove ' + file.name);
      discard.onclick = () => {
        const next = row.nextElementSibling || row.previousElementSibling;
        remove(row);
        (next?.querySelector('button') || picker.querySelector('input')).focus({preventScroll: true});
      };
      row.append(thumb, element('span', file.name), discard);
      selected.set(row, {file, url});
      list.append(row);
    }
  });
  return () => Array.from(selected.values(), item => item.file);
}

export async function uploadOriginal(file, key, source) {
  const body = new FormData();
  body.set('file', file);
  if (source) body.set('source', source);
  const response = await request('media', {method: 'POST', body, key});
  return (await response.json()).id;
}

export function download(button, id, original) {
  button.onclick = pageAction(async () => {
    button.disabled = true;
    try {
      const response = await request('media/' + id + '/content');
      const url = URL.createObjectURL(await response.blob());
      const link = element('a');
      link.href = url;
      link.download = original.original_filename || 'original';
      if (button.isConnected) link.click();
      setTimeout(() => URL.revokeObjectURL(url), 60000);
    } finally {
      button.disabled = false;
    }
  }, () => 'download:' + id);
}

const thumbnails = new IntersectionObserver(entries => {
  for (const {target, isIntersecting} of entries) {
    if (!isIntersecting || !target.isConnected) continue;
    thumbnails.unobserve(target);
    request('media/' + target.dataset.original + '/thumbnail').then(response => {
      if (response.status === 200) return displayImage(response, [target]);
    }).catch(() => {
      // The file type and download remain available without a renderer.
    });
  }
});

pageSignal.addEventListener('abort', () => thumbnails.disconnect(), {once: true});

// Only observe the newly committed rows. Appending another page must not
// restart requests for thumbnails already shown on an earlier page.
export const fileThumbnails = {
  appended(entries) {
    for (const row of entries) {
      if (!row.isConnected) continue;
      for (const thumb of row.querySelectorAll('[data-original]')) thumbnails.observe(thumb);
    }
  },
  clear(list) {
    for (const thumb of list.querySelectorAll('[data-original]')) thumbnails.unobserve(thumb);
  }
};

export function fileLink(item) {
  const {original, media_id: id} = item;
  const link = element('a', null, 'file-link');
  link.href = '/app/media/' + id;
  const thumb = fileThumb(original.original_filename);
  thumb.dataset.original = id;
  const label = element('span');
  label.append(element('strong', item.caption || original.original_filename || 'Original file'));
  label.append(element('small', [item.caption && original.original_filename, original.source,
    original.source_reference, fileSize(original.byte_size)].filter(Boolean).join(' · ')));
  link.append(thumb, label);
  return link;
}

export function attachment(item) {
  const row = element('div', null, 'row');
  const link = fileLink(item);
  const button = element('button', 'Download');
  download(button, item.media_id, item.original);
  row.append(link, button);
  return row;
}
