import {runSave} from './forms.js';
import {$, Notice, refreshPicture, report, request, setStatus} from './shell.js';
import {startPersonal} from './personal.js';
import {imagePicker} from './image.js';

startPersonal(() => {
  const form = $('#profile-picture');
  const fields = form.querySelector('fieldset');
  const remove = form.querySelector('[type=button]');
  const status = form.querySelector('[role=status]');
  let version;

  // Only enable writes after reading the current image and its own ETag.
  async function refresh(message = '') {
    try {
      const picture = await refreshPicture();
      if (!picture.version) throw new Error('Missing picture version');
      version = picture.version;
      remove.hidden = !picture.present;
      fields.disabled = false;
      setStatus(status, message);
      return version;
    } catch {
      report(new Notice(message ? message + ' Reload to see the current picture.' :
        'Could not load your profile picture. Reload to try again.'), status);
    }
  }

  async function change(file) {
    if (!version || fields.disabled) return;
    if (!file && !confirm('Remove your profile picture?')) return;
    fields.disabled = true;
    setStatus(status);
    try {
      await request('me/picture', {
        method: file ? 'PUT' : 'DELETE', version, body: file
      });
    } catch (error) {
      // A lost response can hide a committed change. Only offer the same
      // write again after confirming its original precondition still holds.
      if (!(error instanceof Notice)) {
        const attempted = version;
        const current = await refresh('Could not confirm the change.');
        if (!current) return;
        if (current !== attempted) {
          status.textContent = 'The picture changed. Check the current picture before editing again.';
          return;
        }
      }
      fields.disabled = false;
      throw error;
    }
    await refresh(file ? 'Picture saved.' : 'Picture removed.');
  }

  imagePicker(form, {
    title: 'Profile picture', description: 'Your picture is saved as a square and shown in a circle.',
    action: 'Save picture', shape: 'avatar', limit: 640, save: change, status
  });
  remove.onclick = () => runSave(form, status, () => change());
  refresh();
});
