import {checkPage, click, coupe, evaluate, profile, run, text, until, visible} from './driver.mjs';

await run(async () => {
  await text('#guests', 'Anyone who can connect');
  await profile('#logout');
  await visible('#guest-signin');
  await visible('#vehicles .thumb img');
  await visible('#lamp-format');
  if (await evaluate('!document.querySelector("#capture").hidden')) throw new Error('Guest offered capture actions');
  await checkPage('guest fleet');
  await coupe();
  await visible('.service-panel');
  if (await evaluate('!document.querySelector("#add-measurement").hidden')) throw new Error('Guest offered vehicle measurements');
  if (await evaluate('document.querySelector("#take-photo:not([hidden]), #write:not([hidden]), #attach:not([hidden]), #edit-vehicle:not([hidden]), #log-fillup:not([hidden]), #manage-services:not([hidden])") !== null')) {
    throw new Error('Guest offered a write');
  }
  await checkPage('guest vehicle');
  await click('#details-link');
  await text('#service-title', 'Vehicle details');
  await text('#subject', 'Model year');
  if (await evaluate('!document.querySelector("#edit-vehicle").hidden')) throw new Error('Guest offered vehicle edits');
  await visible('[data-key=oil][data-state=due]');
  await click('[data-key=oil]');
  await visible('[data-key=oil][aria-current=page]');
  if (await evaluate('!document.querySelector("#start-work").hidden')) throw new Error('Guest offered a service write');
  await click('[data-key=work]');
  await visible('#subject a.activity-row');
  await until('document.querySelector("#work-queue").hidden', 'empty guest work queue hidden');
  if (await evaluate('!document.querySelector("#start-work").hidden')) throw new Error('Guest offered a new work record');
  await click('#subject a.activity-row');
  await text('#journal', 'View measurements');
  await text('#work-services', 'Oil and filter');
  await text('#odometer-out', 'Not recorded');
  if (await evaluate('!!document.querySelector("#checkpoints button, #complete-work:not([hidden])")')) {
    throw new Error('Guest offered checkpoint edits or completion');
  }
  if (await evaluate('!document.querySelector("#add-measurement").hidden')) throw new Error('Guest offered job measurements');
  if (await evaluate('!document.querySelector("#edit-work-services").hidden')) throw new Error('Guest offered service edits');
  if (await evaluate('!document.querySelector("#post-update").hidden || !!document.querySelector("#journal [data-author]")')) {
    throw new Error('Guest offered a post or account picture');
  }
  await click('#journal article:last-child button');
  await text('#journal details', 'Crack observed');
  await checkPage('guest work journal');
  await click('[data-key=odometer]');
  await click('#work-measurements summary');
  await text('#work-measurements details[open]', 'Crack observed');
  if (await evaluate('!!document.querySelector("#journal [data-edit-measurement], #work-measurements [data-edit-measurement]")')) {
    throw new Error('Guest offered a measurement correction');
  }
  await click('#vehicle-link');
  await click('[data-key=tires]');
  await text('.fitment', 'Wheel sets');
  if (await evaluate('!!document.querySelector(".fitment [data-operation], .fitment .edit-wheel-set")')) throw new Error('Guest offered wheel changes');
  await click('#vehicle');
  await click('#schedule-link');
  await text('#rules', 'Brake inspection');
  if (await evaluate('document.querySelector("#rules button, #add-rule:not([hidden])") !== null')) {
    throw new Error('Guest offered an interval edit');
  }
  await checkPage('guest service schedule');
  await click('a[href="/app/services"]');
  await text('#catalog', 'Oil and filter');
  if (await evaluate('document.querySelector("#catalog button, #add-service:not([hidden])") !== null')) {
    throw new Error('Guest offered a service edit');
  }
  await checkPage('guest service catalog');
  await click('#return-schedule');
  await click('#vehicle-link');
  await visible('.service-panel');
  await click('#guest-signin');
  await visible('#personal');
  await click('form button');
  await visible('#meter[href]');
  await click('#details-link');
  await visible('#edit-vehicle');
});
