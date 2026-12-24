import {$, creator, element, pageAction, read, report, request, sectionLoader, setPerson, setStatus} from './shell.js';
import {startWithPicker} from './vehicles.js';

const list = 'admin/users';
const editor = $('#editor');
const form = $('#profile');
const delivery = $('#delivery');
const message = $('#editor [role=status]');
const roles = {admin: 'Administrator', member: 'Member', viewer: 'Viewer'};
let busy = false;

function access(user) {
  if (user.disabled) return 'Disabled';
  if (user.pending_link) return user.pending_link.recovery ? 'Recovery pending' : 'Invited';
  return user.has_passkey ? 'Passkey registered' : 'No passkey';
}

function deliver(user, link) {
  editor.close();
  $('#link-heading').textContent = (user.has_passkey ? 'Recovery for ' : 'Invitation for ') + user.username;
  $('#secret').value = link.url;
  $('#expiry').textContent = 'Expires ' + new Date(link.expires).toLocaleString();
  $('#delivery [role=status]').textContent = '';
  delivery.showModal();
}

$('#copy').onclick = async () => {
  const status = $('#delivery [role=status]');
  try {
    await navigator.clipboard.writeText($('#secret').value);
    status.textContent = 'Copied.';
  } catch {
    $('#secret').select();
    status.textContent = 'Copy the selected link manually.';
  }
};
$('#done').onclick = () => delivery.close();
delivery.onclose = () => { $('#secret').value = ''; };
$('#close').onclick = () => editor.close();
editor.oncancel = event => { if (busy) event.preventDefault(); };

async function run(operation) {
  if (busy) return;
  busy = true;
  const buttons = document.querySelectorAll('main button:not(:disabled)');
  buttons.forEach(button => { button.disabled = true; });
  try {
    await operation();
  } catch (error) {
    report(error, editor.open ? message : undefined);
  } finally {
    buttons.forEach(button => { button.disabled = false; });
    busy = false;
  }
}

startWithPicker(async actor => {
  const refresh = sectionLoader($('#users-status'), 'the account list', () => read(list), ({data}) => {
    $('#users').replaceChildren(...data.users.map(user => {
      const row = element('div');
      const label = element('div');
      label.append(element('strong', user.display_name || user.username));
      if (user.display_name) label.append(element('small', user.username));
      if (actor.id === user.id) {
        label.append(element('span', 'Your account', 'mine'));
        setPerson(user.display_name || user.username);
      }
      const manage = element('button', 'Manage');
      manage.setAttribute('aria-label', 'Manage ' + user.username);
      manage.onclick = () => run(() => open(user.id));
      row.append(label, element('span', roles[user.role]), element('span', access(user)), manage);
      return row;
    }));
    return $('#users button') || $('#add');
  });

  const open = pageAction(async id => {
    const path = list + '/' + id;
    const {data: user, version} = id ? await read(path) : {data: {}};
    const me = actor.id === id;
    const pending = user.pending_link;
    const create = creator(list);
    setStatus(message);
    $('#account-heading').textContent = id ? 'Manage ' + user.username : 'New account';
    for (const name of ['username', 'display_name', 'role']) {
      form.elements[name].value = user[name] || '';
      form.elements[name].disabled = !!user.disabled || (me && name === 'role');
    }
    $('#save').textContent = id ? 'Save changes' : 'Create account';
    $('#save').hidden = !!user.disabled;
    $('#access').hidden = !id;
    $('#state').textContent = access(user) + (pending ? ' · expires ' + new Date(pending.expires).toLocaleString() : '');
    $('#issue').hidden = me || !!user.disabled;
    $('#issue').textContent = (pending ? 'Replace ' : 'Issue ') + (user.has_passkey ? 'recovery link' : 'invitation');
    $('#cancel').hidden = !pending;
    $('#toggle').hidden = me;
    $('#toggle').textContent = user.disabled ? 'Restore account' : 'Disable account';
    $('#toggle').classList.toggle('danger', !user.disabled);

    async function change(method, suffix, value) {
      await request(path + suffix, {method, version, value});
      editor.close();
      await refresh();
    }

    form.onsubmit = event => {
      event.preventDefault();
      const {username, display_name, role} = form.elements;
      const value = {username: username.value.trim(), display_name: display_name.value.trim(), role: role.value};
      if (pending && (value.username !== user.username || value.role !== user.role) &&
          !confirm('Changing the username or role cancels the outstanding link. Continue?')) return;
      run(async () => {
        if (id) return change('PUT', '', value);
        const created = await create(value);
        editor.close();
        await refresh();
        if (editor.isConnected) await open(created);
      });
    };
    $('#toggle').onclick = () => {
      const action = user.disabled ? 'Restore access for ' + user.username + '?' :
        'Disable ' + user.username + '? This revokes all sessions, tokens and pending links. Work history is preserved.';
      if (confirm(action)) run(() => user.disabled ? change('POST', '/enable') : change('DELETE', ''));
    };
    $('#cancel').onclick = () => {
      if (confirm('Cancel this link and any enrollment using it?')) run(() => change('DELETE', '/links/' + pending.id));
    };
    $('#issue').onclick = () => {
      const action = user.has_passkey ?
        'Confirm the identity of ' + user.username + ' before issuing recovery. Using this link replaces their passkeys and signs out all their browsers. Continue?' :
        'Issue an invitation for ' + user.username + '?';
      if (!confirm(action + (pending ? ' This replaces the pending link.' : ''))) return;
      run(async () => {
        const response = await request(path + (user.has_passkey ? '/recover' : '/invite'), {method: 'POST', version});
        deliver(user, await response.json());
        await refresh();
      });
    };
    editor.showModal();
  }, id => 'account:' + id);
  $('#add').onclick = () => run(() => open());
  await refresh();
}, true);
