import {$, applyAppearance, read, report, request, start} from './shell.js';

start((user, preferences) => {
  const menu = $('#appearance');
  const status = $('.detail [role=status]');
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
