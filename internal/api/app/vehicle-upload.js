import {onSave} from './forms.js';
import {count} from './format.js';
import {attachmentPicker, uploadOriginal} from './media.js';
import {creator, Notice, setStatus} from './shell.js';

// Uploads and attachments have separate retry receipts. Keep each original
// at the head of the queue until its link has been confirmed too.
async function attach(item) {
  item.mediaID ??= await uploadOriginal(item.file, item.key, item.source);
  return item.link({vehicle_id: item.vehicleID, media_id: item.mediaID, caption: item.caption});
}

export function vehicleUpload(upload, destination, refresh) {
  let queue;
  const status = upload.querySelector('[role=status]');
  const selectedFiles = attachmentPicker(upload, status);
  const button = upload.querySelector('[type=submit]');
  const discard = upload.querySelector('#discard');
  const fields = upload.querySelector('fieldset');
  function reset() {
    queue = null;
    upload.reset();
    fields.disabled = false;
    button.textContent = 'Upload and attach';
    discard.hidden = true;
  }
  discard.onclick = () => {
    if (!confirm('Stop this batch? Files already saved will remain in the archive.')) return;
    reset();
    setStatus(status);
  };
  onSave(upload, status, async () => {
    const chosen = selectedFiles();
    if (!chosen.length) throw new Notice('Choose at least one file.');
    if (!queue) {
      const vehicleID = destination().id;
      const source = upload.elements.source.value.trim();
      const caption = upload.elements.caption.value.trim() || undefined;
      queue = chosen.map(file => ({file, vehicleID, source, caption, key: crypto.randomUUID(), link: creator('media-attachments')}));
    }
    discard.hidden = true;
    fields.disabled = true;
    try {
      while (queue.length) {
        status.textContent = 'Attaching ' + (chosen.length - queue.length + 1) + ' of ' + chosen.length + '…';
        await attach(queue[0]);
        queue.shift();
      }
      status.textContent = chosen.length === 1 ? 'File attached.' : count(chosen.length, 'file') + ' attached.';
      reset();
    } catch (error) {
      const detail = error instanceof Notice ? error.message : 'Could not confirm the upload or attachment.';
      const saved = queue[0].mediaID ? ' The current original is saved but its attachment is unconfirmed.' : '';
      button.textContent = 'Retry remaining files';
      discard.hidden = false;
      throw new Notice((chosen.length - queue.length) + ' attached. ' + detail + saved + ' Retry here to resume.');
    } finally {
      refresh?.();
    }
  });
  return selectedFiles;
}
