import {runSave} from './forms.js';
import {displayImage, Notice, picturePath, refreshPicture, report, request, setStatus} from './shell.js';
import {imagePicker} from './image.js';

// The caller owns the target and the display surfaces. Keep the picture
// version and any interrupted upload local to this editor.
export function pictureEditor(form, user, {self, scope = form, changed}) {
  const {id, username} = user;
  const path = picturePath(id);
  const avatar = form.querySelector('.avatar');
  if (self) avatar.dataset.selfAvatar = '';
  const initial = avatar.textContent;
  const fields = form.querySelector('fieldset');
  const remove = form.querySelector('[type=button]');
  const status = form.querySelector('[role=status]');
  let version;

  async function load() {
    if (self) return refreshPicture(id);
    const response = await request(path);
    const present = response.status === 200;
    if (present) await displayImage(response, [avatar]);
    else avatar.textContent = initial;
    return {present, version: response.headers.get('ETag')};
  }

  // Only enable writes after reading the current image and its own ETag.
  async function refresh(message = '') {
    try {
      const picture = await load();
      if (!form.isConnected) return;
      if (!picture.version) throw new Error('Missing picture version');
      version = picture.version;
      remove.hidden = !picture.present;
      fields.disabled = false;
      setStatus(status, message);
      return version;
    } catch {
      if (!form.isConnected) return;
      report(new Notice(message ? message + ' Reload to see the current picture.' :
        'Could not load the profile picture. Reload to try again.'), status);
    }
  }

  async function change(file) {
    if (!version || fields.disabled) return;
    if (!file && !confirm(username ? 'Remove the profile picture for ' + username + '?' : 'Remove your profile picture?')) return;
    fields.disabled = true;
    setStatus(status);
    try {
      await request(path, {
        method: file ? 'PUT' : 'DELETE', version, body: file
      });
    } catch (error) {
      // A lost response can hide a committed change. Only offer the same
      // write again after confirming its original precondition still holds.
      if (!(error instanceof Notice)) {
        const attempted = version;
        const current = await refresh('Could not confirm the change.');
        if (current !== attempted) {
          await changed?.();
          if (!current) return;
          status.textContent = 'The picture changed. Check the current picture before editing again.';
          return;
        }
      }
      fields.disabled = false;
      throw error;
    }
    await Promise.all([refresh(file ? 'Picture saved.' : 'Picture removed.'), changed?.()]);
  }

  imagePicker(form, {
    title: username ? 'Profile picture for ' + username : 'Profile picture',
    description: 'The picture is saved as a square and shown in a circle.',
    action: 'Save picture', shape: 'avatar', limit: 640, save: change, status
  });
  remove.onclick = () => runSave(scope, status, () => change());
  refresh();
}
