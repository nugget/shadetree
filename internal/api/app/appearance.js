import {runSave} from './forms.js';
import {$, setStatus} from './shell.js';
import {savePreferences, startPersonal} from './personal.js';

startPersonal((user, preferences) => {
  const menu = $('#appearance');
  const status = $('#appearance-status');
  function render() {
    for (const input of menu.elements) input.checked = input.value === preferences.data.appearance;
  }
  render();
  menu.onchange = event => runSave(menu, status, async () => {
    try {
      preferences = await savePreferences(preferences.version, {appearance: event.target.value});
      setStatus(status, 'Appearance saved.');
    } finally {
      render();
    }
  }, event.target);
});
