import {atHome, call, checkPage, click, coupe, desktop, evaluate, interceptOnce, fill, fits, input, navigate,
  origin, phone, press, profile, run, section, security, selector, signin, text,
  touch, until, visible} from './driver.mjs';
import {checkTint, closeCrop, mode, openSettingsPicker, ordered, saveCrop, savePicture, selectImage} from './controls.mjs';

async function checkAccent() {
  const picker = '#settings [type=color]';
  const matches = (background, ink) => `(() => {
    const style = getComputedStyle(document.querySelector('#settings .primary'));
    return style.backgroundColor === '${background}' && style.color === '${ink}';
  })()`;
  await input('#accent_color', '#abc');
  await visible('#accent_color:invalid');
  await input('#accent_color', '#FFFFEE');
  await until(matches('rgb(255, 255, 238)', 'rgb(0, 0, 0)'), 'pale accent preview');
  if (await evaluate(selector(picker) + '.value') !== '#ffffee') throw new Error('Hex did not change swatch');
  await input(picker, '#000000');
  await until(matches('rgb(0, 0, 0)', 'rgb(255, 255, 255)'), 'black accent preview');
  await click('#settings [type=reset]');
  await until(matches('rgb(31, 74, 56)', 'rgb(255, 255, 255)'), 'discarded accent preview');
  await input(picker, '#ffffee');
  if (await evaluate(selector('#accent_color') + '.value') !== '#ffffee') throw new Error('Swatch did not change hex');
  if (!await evaluate(`import('/app/shell.js').then(async ({read}) =>
    !(await read('site/settings')).data.accent_color)`)) throw new Error('Preview published an accent');
}

async function checkAccountRefresh(manage) {
  // Let the disable commit, then fail the next list and detail reads.
  await evaluate(`{
    const send = window.fetch;
    let failList = true;
    window.fetch = async (path, options) => {
      if (options?.method === 'GET' && path === '/api/v1/admin/users' && failList) {
        failList = false;
        return new Response(null, {status: 503});
      }
      if (options?.method === 'GET' && path.startsWith('/api/v1/admin/users/')) {
        window.fetch = send;
        return new Response(null, {status: 503});
      }
      return send(path, options);
    };
  }`);
  await click('#toggle');
  await text('#users-status.error', 'account list');
  await click(manage);
  await visible('#status.error');
  await click('#users button:not([aria-label="Manage helper"])');
  await click('#close');
  await visible('#status.error');
  await visible('#users-status.error');
  await checkPage('interrupted account reads');
  await evaluate('document.querySelector("#users-status + button").focus()');
  await press(' ', 32);
  await text('#users', 'Disabled');
  await visible('#users button:focus');
  await visible('#status.error');
  await click(manage);
  await text('#toggle', 'Restore account');
  if (!await evaluate(`document.querySelector('#status:empty:not(.error)') &&
    document.querySelector('#users-status:empty:not(.error)') && document.querySelector('#users-status + button').hidden`)) {
    throw new Error('Account retries left stale errors');
  }
}

async function checkAccountPicture() {
  const image = '#account-picture .avatar img';
  const status = '#account-picture [role=status]';
  const choose = '#account-picture input:enabled';
  await visible(choose);
  await selectImage(choose, 1200, 800, true);
  await text('.image-editor h2', 'helper');
  await press('ArrowLeft', 37);
  await saveCrop();
  await closeCrop();
  await text(status, 'Picture saved');
  if (!await evaluate(`document.querySelector('${image}').naturalWidth === 640 &&
    document.querySelector('#avatar img').naturalWidth === 96 &&
    document.querySelector('[name=display_name]').value === 'Helper'`)) {
    throw new Error('Account crop changed the administrator picture or lost draft details');
  }
  await checkPage('account picture on phone');
  await call('Emulation.setDeviceMetricsOverride', desktop);
  await checkPage('account picture on desktop');
  await selectImage(choose, 45);
  await saveCrop();
  await closeCrop();
  await until(selector(image) + '?.naturalWidth === 45', 'replaced account picture');
  await click('#account-picture .danger');
  await text(status, 'Picture removed');
  if (await evaluate('!!' + selector(image))) throw new Error('Removed account picture still visible');
  await phone();
  await selectImage(choose, 72);
  await saveCrop();
  await closeCrop();
  await text(status, 'Picture saved');
}

async function checkAdminProfile() {
  await click('#users > div:has(.mine) button');
  await visible('#account-picture .avatar img');
  if (!await evaluate(`document.querySelector('[name=role]').disabled &&
    !document.querySelector('#toggle').getClientRects().length`)) {
    throw new Error('Administrator can change their own access');
  }
  await selectImage('#account-picture input:enabled', 96);
  await saveCrop();
  await closeCrop();
  await text('#account-picture [role=status]', 'Picture saved');
  await until('document.querySelector("#avatar img")?.naturalWidth === 96', 'updated administrator picture');
  await click('#close');
  await visible('#users > div:has(.mine) button:focus');
}

async function checkConcurrentProfile(manage) {
  // Another client changes the profile while this editor has a draft.
  // Saving the picture must not silently accept that newer account ETag.
  await click(manage);
  await visible('#account-picture input:enabled');
  await fill('[name=display_name]', 'Local edit');
  await evaluate(`import('/app/shell.js').then(async ({read, request}) => {
    const path = 'admin/users/' + ${selector(manage)}.dataset.id;
    const {data, version} = await read(path);
    await request(path, {method: 'PUT', version, value: {
      username: data.username, display_name: 'Concurrent edit', role: data.role
    }});
  })`);
  await click('#account-picture .danger');
  await text('#profile-status.error', 'Reopen');
  await click('#save');
  await text('#profile-status.error', 'changed');
  await click('#close');
  await text('#users', 'Concurrent edit');
  await click(manage);
  await visible('#account-picture input:enabled');
  await fill('[name=display_name]', 'Helper');
  await selectImage('#account-picture input:enabled', 72);
  await saveCrop();
  await closeCrop();
  await click('#save');
  await text('#users', 'Helper');
}

async function inviteViewer() {
  await profile('#site-link');
  await visible('.sections');
  await openSettingsPicker('Fleet', '.mark');
  await click('#switcher');
  if (await evaluate(selector('.detail') + '.offsetWidth')) throw new Error('Mobile index exposed detail');
  await section('accounts');
  await checkAdminProfile();
  await click('#add');
  await fill('[name=username][data-1p-ignore]', 'helper');
  await fill('[name=role]', 'member');
  await evaluate(interceptOnce('/admin/users/', {hold: true, fail: false}));
  await click('#save');
  await until('window.requestCount === 1', 'loading newly created account');
  if (!await evaluate('!!document.querySelector("#add").closest("[inert]")')) {
    throw new Error('Account list unlocked while opening the new profile');
  }
  await evaluate('window.releaseRequest()');
  await text('#account-heading', 'helper');
  await checkPage('account editor');
  await fill('[name=display_name][data-1p-ignore]', 'Helper');
  await input('[name=role]', 'viewer');
  await text('#role-help', 'Viewers');
  await checkAccountPicture();
  await click('#save');
  await text('#users', 'Helper');
  const manage = '[aria-label="Manage helper"]';
  await input('#find-user[data-1p-ignore]', 'missing');
  await visible('#no-match');
  await input('#find-user', 'HELP');
  await visible('#users > div:not([hidden]) .avatar img');
  if (!await evaluate('document.querySelectorAll("#users > div:not([hidden])").length === 1')) {
    throw new Error('Account search included unrelated users');
  }
  await input('#find-user', '');
  await checkPage('accounts on phone');
  await checkConcurrentProfile(manage);
  await click(manage);
  await visible('#account-picture .avatar img');
  await checkAccountRefresh(manage);
  if (await evaluate('document.querySelector("#account-picture").getClientRects().length')) {
    throw new Error('Disabled account exposed its picture');
  }
  await click('#toggle');
  await until('!document.querySelector("#editor") && !document.querySelector("#users").textContent.includes("Disabled")', 'restored account');
  await click(manage);
  await visible('#account-picture .avatar img');
  await click('#issue');
  await visible('#secret[data-1p-ignore]');
  await fits('link dialog');
  await evaluate("Object.defineProperty(navigator, 'clipboard', {value: null}); void 0");
  await click('#copy');
  await visible('#secret:focus');
  await text('#delivery [role=status]', 'manually');
  await click('#done');
  await click(manage);
  await click('#cancel');
  await until('!document.querySelector("#editor") && !' + selector(manage) + '.parentElement.textContent.includes("Invited")', 'link cancellation');
  await click(manage);
  await click('#issue');
  await visible('#secret');
  const invite = await evaluate(selector('#secret') + '.value');
  await click('#done');
  return invite;
}

async function workshopSettings() {
  await click('.settings-home');
  await section('identity');
  await visible('#settings');
  await checkPage('settings');
  await checkAccent();
  // Keep the save buttons above the artwork clear of the sticky toolbar.
  await evaluate('document.querySelector("#settings .actions").scrollIntoView()');
  await visible('#art .asset:not([inert]) input');
  await until('document.querySelectorAll("#art .asset:not([inert])").length === 4', 'workshop images');
  await fill('[name=name]', 'Test workshop');
  const logo = '#art .asset:nth-child(2)';
  await selectImage(logo + ' input', 2400, 600, true);
  await checkPage('phone logo crop');
  await saveCrop();
  await closeCrop();
  await selectImage('#art input', 16, 32);
  await saveCrop();
  await closeCrop();
  await checkPage('unpublished artwork');
  await click('#art .primary');
  await text('#art', 'published');
  await until('document.querySelector("#switcher .mark").naturalWidth === 16', 'header mark');
  if (!await evaluate(`(() => {
    const context = document.createElement('canvas').getContext('2d');
    context.drawImage(document.querySelector('#switcher .mark'), 0, 0);
    return context.getImageData(0, 0, 1, 1).data[3] === 0 && context.getImageData(9, 0, 1, 1).data[3] === 255;
  })()`)) throw new Error('Workshop mark lost transparency');
  // The newly inherited mark changes the logo's ETag while its draft stays put.
  await visible(logo + ' .primary');
  await until(selector(logo + ' img') + '.naturalWidth === 16', 'inherited mark with a staged logo');
  await click(logo + ' .primary');
  await text(logo, 'published');
  await until(selector(logo + ' img') + '.naturalWidth === 2048 && ' +
    selector(logo + ' img') + '.naturalHeight === 512', 'published logo proportions');
  await click('#settings .primary');
  await text('.brand', 'Test workshop');
  await visible('#settings');
  await until(`document.querySelector('meta[name=theme-color]').content === '#ffffee' &&
    getComputedStyle(document.querySelector('#settings .primary')).color === 'rgb(0, 0, 0)'`, 'saved accent');
  await click('#settings .color-field button');
  await click('#settings .primary');
  await until(`document.querySelector('meta[name=theme-color]')?.content === '#1f4a38'`, 'cleared accent');
  await visible('#settings');
  await click('.settings-home');
  await section('contact');
  const contactEmail = '#settings input[name=email][type=email][data-1p-ignore]';
  await fill(contactEmail, 'workshop@example.com');
  await click('#settings .primary');
  await text('#settings [role=status]', 'saved');
  await click('.settings-home');
  await section('defaults');
  await fill('[name=registration_warning_days]', '0');
  await click('#settings .primary');
  await text('#settings [role=status]', 'saved');
  if (await evaluate(selector('[name=registration_warning_days]') + '.value') !== '0') throw new Error('Lost zero');
  await fill('[name=registration_warning_days]', '');
  await click('#settings .primary');
  await text('#settings [role=status]', 'saved');
  await click('.settings-home');
  await section('contact');
  if (await evaluate(selector(contactEmail) + '.value') !== 'workshop@example.com') throw new Error('Lost workshop email');
  if (await evaluate(selector('.sections a[href$="about"]') + ' !== null')) throw new Error('About in site settings');
  await profile('#about-link:last-child');
  await text('h1', 'About Shadetree');
  await text('#about', 'Running since');
  await until(selector('#switcher .mark') + '?.naturalWidth === 16', 'custom workshop mark on About');
  const icon = 'h1 img[src="/app/shadetree.png"]';
  await visible(icon);
  await until(selector(icon) + '.naturalWidth > 0', 'loaded Shadetree icon');
  await checkPage('administrator About');
  await profile('#site-link');
  await section('identity');
  await evaluate('document.querySelector("#art").scrollIntoView()');
  await click(logo + ' [type=button]');
  await text(logo, 'reset');
  await click('#art [type=button]');
  await text('#art .asset:first-child', 'reset');
  // Simulate a second administrator editing the settings after this page loaded.
  await evaluate(`import('/app/shell.js').then(async ({request, read}) => {
    const {version} = await read('site/settings');
    await request('site/settings', {method: 'PATCH', version, value: {short_name: 'Bay'}});
  })`);
  await fill('[name=short_name]', 'Conflict');
  await click('#settings .primary');
  await text('#settings [role=status]', 'changed');
  await click('.masthead .brand');
  await until('document.querySelector("meta[name=application-name]")?.content === "Bay"', 'preserved concurrent settings');
  await atHome('#vehicles a');
  await visible('.toolbar .brand span');
  await text('.toolbar .brand span', 'Bay');
  if (await evaluate('document.querySelector(".toolbar .brand strong").offsetWidth')) throw new Error('Long name on phone');
}

async function switchAccount(invite) {
  await profile('#logout');
  await atHome('#personal');
  await text('.brand', 'Test workshop');
  await call('Emulation.setUserAgentOverride', {userAgent: 'Unknown test browser'});
  await navigate(invite);
  await visible('#recovery');
  await text('form button', 'Create passkey');
  await signin();
}

async function memberAbout(invite) {
  await switchAccount(invite);
  await text('#role', 'Member');
  if (!await evaluate(selector('#site-link') + '.hidden')) throw new Error('Member admin link');
  await coupe();
  const {identifier} = await call('Page.addScriptToEvaluateOnNewDocument', {
    source: interceptOnce('/api/v1/about')
  });
  await profile('#about-link:last-child');
  await visible('#about-status.error');
  await call('Page.removeScriptToEvaluateOnNewDocument', {identifier});
  await evaluate('document.querySelector("#about-status + button").focus()');
  await press(' ', 32);
  const source = 'https://forge.example.test/owner/shadetree';
  await visible(`#about-release a.primary:focus[href="${source}/releases/tag/v1.2.3"][rel=noreferrer]`);
  await text('#about-release a', 'Release notes for v1.2.3');
  await visible('#about-release small');
  await text('#about', 'v1.2.3-4-g0123456');
  await text('#context', 'Test coupe');
  await visible('#switcher .thumb img');
  await press('Tab', 9);
  await visible(`#about-links a:focus[href="${source}/commit/0123456789abcdef0123456789abcdef01234567"]`);
  await visible(`#about-links a[href="${source}"]`);
  await checkPage('member About on phone');
  await call('Emulation.setDeviceMetricsOverride', desktop);
  await checkPage('member About on desktop');
}

async function viewer(invite) {
  await switchAccount(invite);
  await text('#role', 'Viewer');
  await until('document.querySelector("#avatar img")?.naturalWidth === 72', 'picture saved by the administrator');
  // Device tint survives a change of account. The viewer uses the light canvas.
  await click('#switcher');
  await checkTint('All rows', 50, 'rgb(188, 166, 240)');
  await profile('a[href="/app/preferences"]');
  await section('vehicles');
  await text('#order-summary', 'Alphabetical');
  await mode('recent');
  await ordered(1, 'Test coupe');
  await click('.settings-home');
  await text('#order-summary', 'Recent');
  await section('profile');
  await savePicture(128);
  await checkPage('viewer profile picture');
  await security();
  await visible('#avatar img');
  await text('#browsers', 'Shared');
  await text('#browsers', 'Web browser');
  await text('#passkeys', 'Used for this sign-in');
  if (await evaluate('document.querySelector("main").textContent.includes("Workshop key")')) throw new Error('Another account’s passkey shown');
  await click('.masthead .brand');
  await atHome('#vehicles a');
  if (!await evaluate(selector('#site-link') + '.hidden')) throw new Error('Viewer admin link');
  if (!await evaluate(selector('#about-link') + '.hidden')) throw new Error('Viewer About link');
  await click('#vehicles a');
  await click('#files-link');
  await visible('#files-link[aria-current=page]');
  await text('#files', 'b.txt');
  if (await evaluate(selector('#attach') + '.offsetWidth')) throw new Error('Viewer offered document uploads');
  await click('#logbook-link');
  await visible('#logbook-link[aria-current=page]');
  await text('#entries', 'A note from the workshop');
  if (await evaluate(`['#write', '#note', '#take-photo', '#log-fillup', '#add-measurement'].some(css => document.querySelector(css).offsetWidth)`)) {
    throw new Error('Viewer write control');
  }
  const overview = await evaluate(selector('#vehicle') + '.href');
  await click('#details-link');
  await text('#subject', 'Model year');
  if (await evaluate('!document.querySelector("#edit-vehicle").hidden')) throw new Error('Viewer offered vehicle edits');
  await click('#vehicle');
  await click('#schedule-link');
  await text('#results', '0 intervals');
  if (!await evaluate(selector('#add-rule') + '.hidden')) throw new Error('Viewer can add an interval');
  await click('a[href="/app/services"]');
  await text('#catalog', 'Oil and filter');
  if (await evaluate('document.querySelector("#catalog button, #add-service:not([hidden])") !== null')) {
    throw new Error('Viewer can edit a workshop service');
  }
  await navigate(overview + '/edit');
  await text('#status', 'Only members and administrators');
  if (!await evaluate(selector('#vehicle-editor') + '.hidden')) throw new Error('Viewer opened vehicle editor');
  await navigate(overview);
  await click('#last-work');
  await text('#activity', 'Winter service');
  await visible('#timeline[aria-current=page]');
  if (await evaluate(selector('#write') + '.offsetWidth')) throw new Error('Viewer offered timeline entry');
  await click('#activity a.activity-row');
  await text('#work-files', 'Workshop invoice');
  await text('#work-state', 'Complete');
  await checkPage('viewer work record');
  await click('#vehicle-link');
  await click('#fuel-link');
  await visible('#fuel-link[aria-current=page]');
  await text('#fills', 'CAD');
  await visible('main');
  if (!await evaluate(selector('#log-fillup') + '.hidden')) throw new Error('Viewer can log a fillup');
  await navigate(await evaluate('location.href') + '/new');
  await text('#status', 'Only members');
  if (await evaluate(selector('#fillup') + '.offsetWidth')) throw new Error('Viewer saw the fillup form');
  await navigate(origin + '/app/about');
  await text('#status', 'Only members and administrators can open About Shadetree.');
  if (!await evaluate(selector('main') + '.hidden')) throw new Error('Viewer saw About');
  await navigate(origin + '/app/settings/accounts');
  await text('#status', 'Only administrators');
  // Revoke the session outside the UI, as if signed out in another tab.
  await evaluate("import('/app/shell.js').then(async ({request}) => { await request('auth/logout', {method:'POST'}); })");
  await profile('#logout');
  await visible('#continue');
  if (await evaluate("document.querySelector('main > *, #identity > *, #workspace > *') !== null")) {
    throw new Error('Private page survived a stale session');
  }
  await click('#continue');
  await atHome('#personal');
  await navigate(origin + '/app/preferences/security');
  await atHome('#personal');
  await click('form button');
  await visible('#passkeys');
  if (!await evaluate("document.title.startsWith('Sign-in and security · Personal settings · ')")) throw new Error('Section title');
  if (await evaluate('location.pathname') !== '/app/preferences/security') throw new Error('Lost sign-in destination');
}

await run(async () => {
  await phone();
  await profile('a[href="/app/preferences"]');
  await section('profile');
  await savePicture(84);
  await security();
  await click('#passkeys button');
  await fill('#label', 'Workshop key');
  await click('#rename .primary');
  await text('#passkeys', 'Workshop key');
  await click('.settings-home');
  await section('appearance');
  await click('#appearance input[value=dark]');
  await text('#theme-summary', 'Dark');
  await until('document.documentElement.style.colorScheme === "dark"', 'dark appearance');
  const invite = await inviteViewer();
  await workshopSettings();
  await coupe();
  // Write fresh evidence before changing accounts. The viewer can read
  // this vehicle's history without being offered any write controls.
  await evaluate(`import('/app/shell.js').then(async ({creator, request}) => {
    const vehicle_id = location.pathname.split('/').pop();
    const body = new FormData();
    body.set('file', new File(['sample'], 'b.txt'));
    const response = await request('media', {method: 'POST', key: crypto.randomUUID(), body});
    await creator('media-attachments')({vehicle_id, media_id: (await response.json()).id});
    await creator('fuel-fills')({vehicle_id, filled_on: '2026-01-02', volume: 25, volume_unit: 'L',
      currency: 'CAD', cost: 10});
    await creator('logbook-entries')({vehicle_id, occurred_on: '2026-01-05', body: 'A note from the workshop'});
  })`);
  await click('#switcher');
  await click('#tune');
  await visible('#picker-drawer:not([inert]) #tint');
  await until('document.querySelector("#picker-drawer").offsetHeight >= 63', 'touch slider');
  await touch('touchStart', '#tint');
  await touch('touchEnd');
  await until('document.querySelector("#tint").valueAsNumber === 50', 'touch tint adjustment');
  const memberInvite = await evaluate(`import('/app/shell.js').then(async ({creator, read, request}) => {
    const id = await creator('admin/users')({username: 'mechanic', role: 'member'});
    const path = 'admin/users/' + id;
    const {version} = await read(path);
    const response = await request(path + '/invite', {method: 'POST', version});
    return (await response.json()).url;
  })`);
  await viewer(invite);
  await memberAbout(memberInvite);
});
