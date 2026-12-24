import {$, report, start} from './shell.js';
import {displayFleet, fleet} from './vehicles.js';

start(async (user, preferences) => {
  const menu = $('#fleet');
  const display = async () => {
    menu.disabled = true;
    try {
      const list = await fleet(user, preferences.data, menu.value);
      displayFleet(user, list, menu.value);
    } finally {
      menu.disabled = false;
    }
  };
  menu.onchange = () => display().catch(error => report(error));
  await display();
});
