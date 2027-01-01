import {onSave} from './forms.js';
import {$, creator, Notice, setStatus} from './shell.js';

export function logbookEntry(id, saved) {
  const button = $('#write');
  const form = $('#note');
  const status = form.querySelector('[role=status]');
  const {title, body, occurred_on} = form.elements;
  button.hidden = false;
  button.onclick = () => {
    form.hidden = !form.hidden;
    button.setAttribute('aria-expanded', String(!form.hidden));
    if (form.hidden) return;
    form.scrollIntoView({block: 'start'});
    occurred_on.focus({preventScroll: true});
  };
  let create = creator('logbook-entries');
  onSave(form, status, async () => {
    if (!body.value.trim()) throw new Notice('Enter a logbook entry.');
    await create({vehicle_id: id, occurred_on: occurred_on.value, title: title.value.trim() || undefined, body: body.value});
    create = creator('logbook-entries');
    form.reset();
    setStatus(status, 'Logbook entry saved.');
    saved();
  });
}
