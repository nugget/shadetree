import {checkPage, click, coupe, evaluate, profile, run, text, visible} from './driver.mjs';

await run(async () => {
  await text('#guests', 'Anyone who can connect');
  await profile('#logout');
  await visible('#guest-signin');
  await visible('#vehicles .thumb img');
  await checkPage('guest fleet');
  await coupe();
  await visible('.service-panel');
  if (await evaluate('document.querySelector("#write:not([hidden]), #attach:not([hidden]), #edit-vehicle:not([hidden]), #log-fillup:not([hidden]), #manage-services:not([hidden])") !== null')) {
    throw new Error('Guest offered a write');
  }
  await checkPage('guest vehicle');
  await click('#guest-signin');
  await visible('#personal');
  await click('form button');
  await visible('#edit-vehicle');
});
