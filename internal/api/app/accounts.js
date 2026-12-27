import {copyText} from './records.js';
import {onSave, runSave} from './forms.js';
import {roles, timestamp} from './format.js';
import {pictureEditor} from './picture.js';
import {$, creator, displayImage, element, pageAction, pageSignal, picturePath, read,
  request, sectionLoader, setPerson, setStatus} from './shell.js';
import {startWithPicker} from './vehicles.js';

const list = 'admin/users';
const directory = $('#directory');
const search = $('#find-user');
const users = $('#users');
const delivery = $('#delivery');
const nameOf = user => user.display_name || user.username;
const initial = user => [...nameOf(user)][0].toLocaleUpperCase();

function access(user) {
  if (user.disabled) return 'Disabled';
  if (user.pending_link) return user.pending_link.recovery ? 'Recovery pending' : 'Invited';
  return user.has_passkey ? 'Passkey registered' : 'No passkey';
}

function deliver(user, link) {
  $('#link-heading').textContent = (user.has_passkey ? 'Recovery for ' : 'Invitation for ') + user.username;
  $('#secret').value = link.url;
  $('#expiry').textContent = 'Expires ' + timestamp(link.expires);
  $('#delivery [role=status]').textContent = '';
  delivery.showModal();
}

copyText($('#copy'), $('#delivery [role=status]'), $('#secret'), 'Copied.', 'Copy the selected link manually.');
$('#done').onclick = () => delivery.close();
delivery.onclose = () => { $('#secret').value = ''; };

const pictures = new IntersectionObserver(entries => {
  for (const {target, isIntersecting} of entries) {
    if (!isIntersecting || !target.isConnected) continue;
    pictures.unobserve(target);
    request(picturePath(target.dataset.user)).then(response => {
      if (response.status === 200) return displayImage(response, [target]);
    }).catch(() => {
      // The initial identifies the account if its optional picture is unavailable.
    });
  }
});

function filter() {
  const query = search.value.trim().toLocaleLowerCase();
  for (const row of users.children) row.hidden = !row.dataset.search.includes(query);
  $('#no-match').hidden = !!users.querySelector(':scope > div:not([hidden])');
}
search.oninput = filter;

function accountRow(user, me, manageAccount) {
  const row = element('div');
  row.dataset.search = [user.username, user.display_name].join(' ').toLocaleLowerCase();
  const avatar = element('span', initial(user), 'avatar');
  avatar.setAttribute('aria-hidden', 'true');
  if (user.picture_url) avatar.dataset.user = user.id;
  const label = element('div');
  label.append(element('strong', nameOf(user)));
  if (user.display_name) label.append(element('small', user.username));
  if (me) {
    label.append(element('small', 'Your account', 'mine'));
    setPerson(nameOf(user));
  }
  const manage = element('button', 'Manage');
  manage.setAttribute('aria-label', 'Manage ' + user.username);
  manage.dataset.id = user.id;
  manage.onclick = () => manageAccount(user.id);
  row.append(avatar, label, element('span', roles[user.role]), element('span', access(user)), manage);
  return row;
}

function profileFields(form, user, me) {
  const fields = [...form.querySelectorAll('[name]')];
  for (const field of fields) {
    field.value = user[field.name] || '';
    field.disabled = !!user.disabled || (me && field.name === 'role');
  }
  const role = form.elements.role;
  const help = {
    viewer: 'Viewers can read the full archive and download original files.',
    member: 'Members can read, add and edit records throughout the fleet.',
    admin: 'Administrators can edit the fleet, manage accounts, change workshop settings and withdraw records.'
  };
  role.oninput = () => {
    $('#role-help').textContent = me ? 'Another administrator must change your role.' :
      help[role.value] || 'Every role can read the full archive, including original files.';
  };
  role.oninput();
  $('#save').textContent = user.id ? 'Save changes' : 'Create account';
  $('#save').parentElement.hidden = !!user.disabled;
  const value = () => Object.fromEntries(fields.map(field => [field.name, field.value.trim()]));
  const dirty = () => fields.some(field => field.value !== (user[field.name] || ''));
  return {value, dirty};
}

function signInAccess(user, me, change, issue) {
  const pending = user.pending_link;
  $('#state').textContent = access(user) + (pending ? ' · expires ' + timestamp(pending.expires) : '') +
    (user.disabled ? ' since ' + timestamp(user.disabled) : '');
  $('#links').hidden = !!user.disabled || (me && !pending);
  $('#issue').hidden = me;
  $('#issue').textContent = (pending ? 'Replace ' : 'Issue ') + (user.has_passkey ? 'recovery link' : 'invitation');
  $('#cancel').hidden = !pending;
  $('#account-state').hidden = me;
  $('#toggle').textContent = user.disabled ? 'Restore account' : 'Disable account';
  $('#toggle').classList.toggle('danger', !user.disabled);
  $('#account-state small').textContent = user.disabled ? 'Restoring access keeps registered passkeys. Revoked tokens stay revoked.' :
    'Disabling revokes sessions, tokens and links. Work history stays intact.';
  $('#toggle').onclick = () => {
    const action = user.disabled ? 'Restore access for ' + user.username + '?' :
      'Disable ' + user.username + '? This revokes all sessions, tokens and pending links. Work history is preserved.';
    if (confirm(action)) change(user.disabled ? 'POST' : 'DELETE', user.disabled ? '/enable' : '');
  };
  $('#cancel').onclick = () => {
    if (confirm('Cancel this link and any enrollment using it?')) change('DELETE', '/links/' + pending.id);
  };
  $('#issue').onclick = () => {
    const action = user.has_passkey ?
      'Confirm the identity of ' + user.username + ' before issuing recovery. Using this link replaces their passkeys and signs out all their browsers. Continue?' :
      'Issue an invitation for ' + user.username + '?';
    if (confirm(action + (pending ? ' This replaces the pending link.' : ''))) issue();
  };
}

startWithPicker(async actor => {
  const refresh = sectionLoader($('#users-status'), 'the account list', () => read(list), ({data}) => {
    pictures.disconnect();
    users.replaceChildren(...data.users.map(user => accountRow(user, actor.id === user.id, manageAccount)));
    for (const avatar of users.querySelectorAll('[data-user]')) pictures.observe(avatar);
    filter();
    return $('#users > div:not([hidden]) button') || search;
  });

  const manageAccount = id => runSave(directory, undefined, () => open(id));
  const open = pageAction(async id => {
    const path = list + '/' + id;
    const {data: user, version: original} = id ? await read(path) : {data: {}};
    let version = original;
    if (pageSignal.aborted) return;
    const me = actor.id === id;
    const create = creator(list);
    const editor = $('#account-template').content.firstElementChild.cloneNode(true);
    $('#account').replaceChildren(editor);
    directory.hidden = true;
    const form = $('#profile');
    const profile = profileFields(form, user, me);
    const status = $('#profile-status');
    const heading = $('#account-heading');
    heading.textContent = id ? user.username : 'New account';
    (id ? $('#close') : form.elements.username).focus({preventScroll: true});
    editor.scrollIntoView({block: 'start'});

    function close() {
      editor.remove();
      directory.hidden = false;
      const button = users.querySelector('button[data-id="' + id + '"]');
      (button && !button.parentElement.hidden ? button : $('#add')).focus();
    }
    const discard = () => !profile.dirty() || confirm('Discard unsaved account details?');
    $('#close').onclick = () => { if (discard()) close(); };

    async function change(method, suffix, value) {
      await request(path + suffix, {method, version, value});
      await refresh();
      if (!pageSignal.aborted) close();
    }

    onSave(form, status, async () => {
      const value = profile.value();
      if (user.pending_link && (value.username !== user.username || value.role !== user.role) &&
          !confirm('Changing the username or role cancels the outstanding link. Continue?')) return;
      if (id) return change('PUT', '', value);
      const created = await create(value);
      search.value = '';
      await refresh();
      if (pageSignal.aborted) return;
      close();
      await manageAccount(created);
    }, editor);

    $('#account-picture').hidden = !id || !!user.disabled;
    $('#access').hidden = !id;
    if (!id) return;
    const run = action => {
      if (discard()) return runSave(editor, $('#access [role=status]'), action);
    };
    signInAccess(user, me, (method, suffix) => run(() => change(method, suffix)), () => run(async () => {
      const response = await request(path + (user.has_passkey ? '/recover' : '/invite'), {method: 'POST', version});
      const link = await response.json();
      if (pageSignal.aborted) return;
      close();
      deliver(user, link);
      refresh();
    }));
    if (user.disabled) return;

    // Adding or removing a picture changes the account ETag. Never
    // silently accept another administrator's changes under a draft.
    async function refreshVersion() {
      try {
        const current = await read(path);
        const expected = {...user, picture_url: current.data.picture_url};
        if (JSON.stringify(current.data) === JSON.stringify(expected)) {
          version = current.version;
          return;
        }
      } catch {
        // Leave the original precondition in place until the next read.
      }
      setStatus(status, 'Reopen this account to review the latest details before making other changes.', true);
    }

    $('#account-picture .avatar').textContent = initial(user);
    pictureEditor($('#account-picture'), user, {
      self: me, scope: editor,
      // Finish rebuilding the rows before All accounts can restore focus.
      changed: () => Promise.all([refresh(), refreshVersion()])
    });
  }, id => 'account:' + id);
  $('#add').onclick = () => manageAccount();
  await refresh();
}, true);
