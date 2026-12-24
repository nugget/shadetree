import {Notice, pageSignal} from './shell.js';

// Keep files in their own store. Typing a digit should not rewrite a photo.
// Both stores change in one transaction, including removal after confirmation.
function database() {
  return new Promise((resolve, reject) => {
    const open = indexedDB.open('shadetree.fillups', 1);
    open.onupgradeneeded = () => {
      open.result.createObjectStore('drafts');
      open.result.createObjectStore('photos');
    };
    open.onerror = () => reject(open.error);
    open.onsuccess = () => {
      const db = open.result;
      db.onversionchange = () => db.close();
      resolve(db);
    };
  });
}

// Keep a fresh revision after completion or discard. An idle tab opened
// before the first edit must still detect that the draft changed.
function activeDraft(record) {
  return record?.cleared ? undefined : record;
}

export async function hasDraft(user, vehicle) {
  const db = await database();
  try {
    return await new Promise((resolve, reject) => {
      const request = db.transaction('drafts').objectStore('drafts').get([user, vehicle]);
      request.onsuccess = () => resolve(!!activeDraft(request.result));
      request.onerror = () => reject(request.error);
    });
  } finally {
    db.close();
  }
}

export async function openDraft(user, vehicle) {
  const db = await database();
  if (pageSignal.aborted) db.close();
  pageSignal.addEventListener('abort', () => db.close(), {once: true});
  const key = [user, vehicle];
  const stores = ['drafts', 'photos'];
  const record = await new Promise((resolve, reject) => {
    const tx = db.transaction(stores);
    const get = tx.objectStore('drafts').get(key);
    get.onsuccess = () => {
      for (const photo of get.result?.photos || []) {
        const data = tx.objectStore('photos').get(photo.key);
        data.onsuccess = () => { photo.file = data.result; };
      }
    };
    tx.onabort = () => reject(tx.error);
    tx.oncomplete = () => resolve(get.result);
  });

  let revision = record?.revision;
  // The revision check and the write share a read/write transaction. A stale
  // tab cannot overwrite or submit a draft another tab has changed or saved.
  function write(next, files) {
    return new Promise((resolve, reject) => {
      const tx = db.transaction(stores, 'readwrite');
      const drafts = tx.objectStore('drafts');
      const photos = tx.objectStore('photos');
      const get = drafts.get(key);
      get.onsuccess = () => {
        if (get.result?.revision !== revision) {
          reject(new Notice(get.result?.cleared ?
            'This fillup was saved or discarded in another tab. Check fuel history before starting again.' :
            'This fillup changed in another tab. Reload to see the latest draft.'));
          tx.abort();
          return;
        }
        const previous = get.result?.photos || [];
        for (const photo of previous) {
          if (!files.has(photo.key)) photos.delete(photo.key);
        }
        for (const [id, file] of files) {
          if (!previous.some(photo => photo.key === id)) photos.add(file, id);
        }
        drafts.put(next, key);
      };
      tx.onabort = () => reject(tx.error);
      tx.oncomplete = () => {
        revision = next.revision;
        resolve();
      };
    });
  }

  let pending = Promise.resolve();
  function save(value) {
    const files = new Map();
    const photos = value?.photos.map(({file, ...photo}) => {
      files.set(photo.key, file);
      return photo;
    });
    const next = value ? {...value, photos} : {cleared: true};
    next.revision = crypto.randomUUID();
    // Snapshot the controls now, and serialize writes even when an earlier
    // attempt failed (e.g. the user removed a photo after hitting quota).
    const run = () => write(next, files);
    pending = pending.then(run, run);
    return pending;
  }
  return {draft: activeDraft(record), save};
}
