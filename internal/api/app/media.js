import {fileSize} from './format.js';
import {displayImage, element, pageAction, pageSignal, request} from './shell.js';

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
  const extension = original.original_filename?.match(/\.([a-z0-9]{1,5})$/i)?.[1];
  const thumb = element('span', extension?.toUpperCase() || 'FILE', 'thumb');
  thumb.setAttribute('aria-hidden', 'true');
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
