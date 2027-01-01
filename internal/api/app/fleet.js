import {$, sectionLoader, start} from './shell.js';
import {displayFleet, fleet} from './vehicles.js';

start((user, preferences) => {
  const menu = $('#fleet');
  // The first active list also supplies the header picker.
  menu.disabled = true;
  const tiles = $('#vehicles');
  const display = sectionLoader($('#fleet-status'), 'the vehicle list', selection => {
    // Never show active vehicles under the retired heading, or vice versa.
    tiles.hidden = true;
    return fleet(user, preferences.data, selection);
  }, (list, selection) => {
    displayFleet(user, preferences.data, list, selection);
    tiles.hidden = false;
    return tiles.querySelector('a') || menu;
  });
  menu.onchange = () => display(menu.value);
  display(menu.value).finally(() => { menu.disabled = false; });
});
