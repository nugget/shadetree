import {instant} from './format.js';
import {onSave} from './forms.js';
import {fileThumbnails, uploadOriginal} from './media.js';
import {pagedList} from './records.js';
import {$, canEdit, creator, displayImage, element, Notice, pageAction, pageSignal, picturePath,
  read, request, setStatus} from './shell.js';

// Fetch each contributor's portrait once per page of activity. Profile
// pictures are private even when the workshop shares its vehicle archive.
function portraits(rows) {
  const groups = new Map();
  for (const row of rows) {
    const avatar = row.querySelector('[data-author]');
    if (!avatar) continue;
    const id = avatar.dataset.author;
    if (!groups.has(id)) groups.set(id, []);
    groups.get(id).push(avatar);
  }
  for (const [id, targets] of groups) {
    request(picturePath(id)).then(response => {
      if (response.status === 200) return displayImage(response, targets);
    }).catch(() => {
      // Leave initials in place if the picture is unavailable.
    });
  }
}

function attachments(ids) {
  const files = element('div', null, 'actions journal-files');
  for (const [index, id] of ids.entries()) {
    const link = element('a');
    link.href = '/app/media/' + id;
    link.setAttribute('aria-label', 'Open file ' + (index + 1));
    const thumb = element('span', 'File ' + (index + 1), 'thumb');
    thumb.dataset.original = id;
    link.append(thumb);
    files.append(link);
  }
  return files;
}

function contribution(item, author, pictures, measurement) {
  const row = element('article', null, 'journal-post');
  const avatar = element('span', Array.from(author?.name || '?')[0].toUpperCase(), 'avatar avatar-small');
  avatar.setAttribute('aria-hidden', 'true');
  if (pictures && author?.picture_url) avatar.dataset.author = author.id;
  const body = element('div', null, 'stack journal-content');
  const byline = element('div', null, 'row');
  const time = element('time', instant(item.added));
  time.dateTime = item.added;
  byline.append(element('strong', author?.name || 'Unknown contributor'), time);
  body.append(byline);
  if (item.notes) body.append(element('p', item.notes, 'entry'));
  if (item.kind === 'measurement') {
    const show = element('button', 'View measurements');
    show.onclick = pageAction(async () => {
      const details = await measurement(item.id);
      if (pageSignal.aborted || !show.isConnected) return;
      const focus = document.activeElement === show;
      show.replaceWith(details);
      if (focus) details.querySelector('summary').focus();
    }, () => 'measurement:' + item.id);
    body.append(show);
  } else if (item.media_ids?.length) body.append(attachments(item.media_ids));
  else if (!item.notes?.trim()) body.append(element('small', 'Files withdrawn.'));
  row.append(avatar, body);
  return row;
}

function composer(id, refresh) {
  const form = $('#post-update');
  const fields = form.querySelector('fieldset');
  const status = $('#update-status');
  const input = $('#update-files');
  const chosen = $('#chosen-files');
  const submit = $('#send-update');
  const discard = $('#discard-update');
  let pending;
  form.hidden = false;
  input.onchange = () => {
    chosen.replaceChildren(...Array.from(input.files, file => element('small', file.name)));
  };

  function reset() {
    pending = null;
    form.reset();
    chosen.replaceChildren();
    fields.disabled = false;
    discard.hidden = true;
    submit.textContent = 'Post update';
  }
  discard.onclick = () => {
    if (!confirm('Discard this draft? Any updates and files already saved will stay in the archive.')) return;
    reset();
    setStatus(status, 'Retry discarded. Check activity before reposting. Uploaded files remain in the archive.');
    refresh();
  };
  onSave(form, status, async () => {
    if (!pending) {
      const notes = $('#update-notes').value.trim();
      const files = Array.from(input.files, file => ({file, key: crypto.randomUUID()}));
      if (!notes && !files.length) throw new Notice('Write an update or choose a file.');
      if (files.some(({file}) => !file.size || file.size > 128 * 1024 * 1024)) {
        throw new Notice('Choose nonempty files up to 128 MiB each.');
      }
      // The receipt IDs have the same UUID length as the upload keys.
      // Check the post size before sending any originals.
      const body = JSON.stringify({work_record_id: id, notes, media_ids: files.map(entry => entry.key)});
      if (new TextEncoder().encode(body).length > 64 * 1024) {
        throw new Notice('Shorten the update or split the files across posts.');
      }
      pending = {notes, files, create: creator('work-updates')};
      fields.disabled = true;
    }
    // An interrupted upload and an unconfirmed post have independent
    // receipts. Resume only on explicit retry, keeping the original order.
    const {notes, files, create} = pending;
    try {
      for (const [index, entry] of files.entries()) {
        setStatus(status, 'Uploading file ' + (index + 1) + ' of ' + files.length + '…');
        entry.id ??= await uploadOriginal(entry.file, entry.key);
      }
      setStatus(status, 'Posting…');
      await create({work_record_id: id, notes, media_ids: files.map(entry => entry.id)});
    } catch (error) {
      submit.textContent = 'Retry update';
      discard.hidden = false;
      throw error;
    }
    if (pageSignal.aborted) return;
    reset();
    setStatus(status, 'Update posted.');
    refresh();
  });
}

export function journal(id, user, crew, files, measurement) {
  const authors = new Map(crew.map(person => [person.id, person]));
  const load = pagedList({
    list: $('#journal'), status: $('#journal-status'), more: $('#older-updates'), label: 'activity',
    fetchPage: offset => read('work-records/' + id + '/journal?offset=' + offset),
    rows: data => data.entries.map(item => contribution(item, authors.get(item.added_by), user.role !== 'guest', measurement)),
    empty: 'No updates yet.',
    clear: fileThumbnails.clear,
    appended(rows) {
      fileThumbnails.appended(rows);
      portraits(rows);
    }
  });
  function refresh() {
    load();
    files();
  }
  $('#refresh-journal').onclick = refresh;
  if (canEdit(user.role)) composer(id, refresh);
  load();
}
