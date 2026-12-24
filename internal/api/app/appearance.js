import {$, applyAppearance, Notice, read, refreshPicture, report, request, start} from './shell.js';

function editPicture() {
  const form = $('#profile-picture');
  const fields = form.querySelector('fieldset');
  const input = form.querySelector('input');
  const save = form.querySelector('.primary');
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
      status.textContent = message;
    } catch {
      report(new Notice(message ? message + ' Reload to see the current picture.' :
        'Could not load your profile picture. Reload to try again.'), status);
    }
  }

  async function change(file) {
    if (!version || fields.disabled) return;
    if (file && (!file.size || file.size > 2 * 1024 * 1024)) {
      report(new Notice('Choose a square PNG of 2 MiB or less.'), status);
      return;
    }
    if (!file && !confirm('Remove your profile picture?')) return;
    fields.disabled = true;
    status.textContent = '';
    status.classList.remove('error');
    try {
      await request('me/picture', {
        method: file ? 'PUT' : 'DELETE', version, body: file?.slice(0, file.size, 'image/png')
      });
    } catch (error) {
      fields.disabled = false;
      report(error, status);
      return;
    }
    form.reset();
    save.disabled = true;
    await refresh(file ? 'Picture saved.' : 'Picture removed.');
  }

  input.onchange = () => {
    save.disabled = !input.files.length;
    status.textContent = '';
  };
  form.onsubmit = event => {
    event.preventDefault();
    if (input.files.length) change(input.files[0]);
  };
  remove.onclick = () => change();
  refresh();
}

start((user, preferences) => {
  editPicture();
  const menu = $('#appearance');
  const status = $('#appearance-status');
  menu.value = preferences.data.appearance;
  menu.onchange = async () => {
    menu.disabled = true;
    status.textContent = '';
    try {
      await request('me/preferences', {
        method: 'PATCH', version: preferences.version, value: {appearance: menu.value}
      });
      preferences = await read('me/preferences');
      applyAppearance(preferences.data.appearance);
      status.classList.remove('error');
      status.textContent = 'Appearance saved.';
    } catch (error) {
      report(error, status);
    } finally {
      menu.value = preferences.data.appearance;
      menu.disabled = false;
    }
  };
});
