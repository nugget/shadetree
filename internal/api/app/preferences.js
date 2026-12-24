import {$, element, report, request} from './shell.js';
import {accessSummary, startPersonal} from './personal.js';

const dialog = $('#rename');
const form = $('#rename form');
const input = $('#label');
const message = $('#rename [role=status]');
const save = $('#rename .primary');
const cancel = $('#rename [type=button]');
cancel.onclick = () => dialog.close();
dialog.oncancel = event => { if (save.disabled) event.preventDefault(); };

function timestamp(label, value) {
  const date = new Date(value);
  const now = new Date();
  const day = date.toDateString() === now.toDateString() ? 'today' : date.toLocaleDateString(undefined, {
    month: 'short', day: 'numeric', year: date.getFullYear() === now.getFullYear() ? undefined : 'numeric'
  });
  const time = element('time', day + ', ' + date.toLocaleTimeString(undefined, {timeStyle: 'short'}));
  time.dateTime = value;
  time.title = date.toLocaleString();
  const line = element('small', label + ' ');
  line.append(time);
  return line;
}

function rename(path, label, button, browser) {
  $('#rename-heading').textContent = browser ? 'Rename this browser' : 'Rename passkey';
  $('#scope').textContent = browser
    ? 'This name lasts until you sign out or the session expires.'
    : 'This changes the name shown here. Your passkey provider keeps its own name.';
  input.value = label.textContent;
  message.textContent = '';
  form.onsubmit = async event => {
    event.preventDefault();
    if (save.disabled) return;
    const name = input.value.trim();
    if (!name || [...name].length > 100 || /[\p{Cc}\p{Cs}]/u.test(name)) {
      message.textContent = 'Enter a name of 1 to 100 characters without control characters.';
      input.focus();
      return;
    }
    input.disabled = save.disabled = cancel.disabled = true;
    try {
      await request(path, {method: 'PATCH', value: {name}});
      label.textContent = name;
      button.setAttribute('aria-label', 'Rename ' + name);
      dialog.close();
    } catch (error) {
      report(error, message);
    } finally {
      input.disabled = save.disabled = cancel.disabled = false;
    }
  };
  dialog.showModal();
  input.select();
}

function entry(item, browser) {
  const row = element('div');
  const details = element('div');
  const label = element('strong', item.name);
  details.append(label);
  if (browser) {
    const type = item.personal ? 'Personal' : 'Shared';
    details.append(item.current ? element('small', 'This browser · ' + type, 'current') : element('small', type));
    details.append(timestamp('Signed in', item.added));
    if (!item.current) details.append(timestamp('Last active', item.last_active_at));
  } else {
    if (item.current) details.append(element('small', 'Used for this sign-in', 'current'));
    details.append(item.last_used_at ? timestamp('Last used', item.last_used_at) : timestamp('Added', item.added));
  }

  const path = (browser ? 'me/sessions/' : 'me/passkeys/') + item.id;
  const remote = browser && !item.current;
  const button = element('button', remote ? 'Sign out' : 'Rename');
  button.setAttribute('aria-label', button.textContent + ' ' + item.name);
  row.append(details, button);
  button.onclick = async () => {
    if (!remote) return rename(path, label, button, browser);
    if (!confirm('Sign out ' + item.name + ' (signed in ' + new Date(item.added).toLocaleString() + ')?')) return;
    button.disabled = true;
    try {
      await request(path, {method: 'DELETE'});
      if (!row.isConnected) return;
      row.remove();
      accessSummary($('#browsers').childElementCount, $('#passkeys').childElementCount);
      $('#status').classList.remove('error');
      $('#status').textContent = 'Signed out ' + item.name + '.';
    } catch (error) {
      report(error);
      button.disabled = false;
    }
  };
  return row;
}

startPersonal((user, preferences, {sessions, passkeys}) => {
  sessions.sort((a, b) => Number(b.current) - Number(a.current));
  $('#browsers').replaceChildren(...sessions.map(session => entry(session, true)));
  $('#passkeys').replaceChildren(...passkeys.map(key => entry(key, false)));
});
