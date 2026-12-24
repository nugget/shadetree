import {$, report} from './shell.js';
import {savePreferences, startPersonal} from './personal.js';

startPersonal((user, preferences) => {
  const menu = $('#appearance');
  const status = $('#appearance-status');
  function render() {
    for (const input of menu.elements) input.checked = input.value === preferences.data.appearance;
  }
  render();
  menu.onchange = async event => {
    const input = event.target;
    menu.disabled = true;
    status.textContent = '';
    try {
      preferences = await savePreferences(preferences.version, {appearance: input.value});
      status.classList.remove('error');
      status.textContent = 'Appearance saved.';
    } catch (error) {
      report(error, status);
    } finally {
      render();
      menu.disabled = false;
      input.focus({preventScroll: true});
    }
  };
});
