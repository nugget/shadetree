import {calendar} from './format.js';
import {onSave} from './forms.js';
import {pagedList} from './records.js';
import {$, canEdit, creator, element, Notice, pageSignal, read, setStatus} from './shell.js';

function openJob(job) {
  const row = element('div');
  const link = element('a', job.summary);
  link.href = '/app/work/' + job.id;
  row.append(link, element('small', job.started_on ? 'Started ' + calendar(job.started_on) : 'Pending'));
  return row;
}

function suggestWork(suggestion) {
  const options = $('#due-options');
  options.replaceChildren();
  $('#due-services').hidden = !suggestion;
  if (!suggestion) return;
  $('#job-summary').value = [...suggestion.services.values()].join(', ');
  $('#milestone-hint').hidden = !suggestion.milestones;
  // A suggested repair is a plan. Only the operator can say it was done.
  for (const [id, name] of suggestion.services) {
    const label = element('label', null, 'choice');
    const checkbox = element('input');
    checkbox.type = 'checkbox';
    checkbox.value = id;
    label.append(checkbox, element('span', name));
    options.append(label);
  }
}

function startWork(vehicle, view, refresh) {
  const dialog = $('#new-job');
  const form = $('#new-work');
  const submit = $('#create-job');
  const fields = form.querySelector('fieldset');
  const discard = $('#discard-start');
  const status = $('#new-work-status');
  let create = creator('work-records');
  $('#new-job-title').textContent = 'Add work record · ' + vehicle.display_name;
  const button = $('#start-work');
  $('#cancel-job').onclick = () => dialog.close();
  function editable() {
    fields.disabled = false;
    discard.hidden = true;
    submit.textContent = 'Create work record';
  }
  discard.onclick = () => {
    if (!confirm('Discard this retry? A work record already saved will stay in the archive.')) return;
    create = creator('work-records');
    form.reset();
    editable();
    setStatus(status);
    dialog.close();
    refresh();
  };
  onSave(form, status, async () => {
    const summary = $('#job-summary').value.trim();
    if (!summary) throw new Notice('Describe the work or the symptom.');
    const notes = $('#job-notes').value.trim();
    const services = [...form.querySelectorAll('#due-options input:checked')].map(input => ({service_id: input.value}));
    try {
      const id = await create({
        vehicle_id: vehicle.id, provider_kind: $('#job-provider').value,
        started_on: $('#job-start').value, summary, ...(notes && {notes}), ...(services.length && {services})
      });
      if (pageSignal.aborted) return;
      submit.disabled = true;
      location.assign('/app/work/' + id);
    } catch (error) {
      // After a lost response, retry this exact job even if the user
      // closes and reopens the dialog.
      if (error instanceof Notice) {
        editable();
        throw error;
      }
      fields.disabled = true;
      discard.hidden = false;
      submit.textContent = 'Retry save';
      throw new Notice('Could not confirm the work record. Retry to check the same save.');
    }
  });
  return (lamp, projecting) => {
    button.hidden = projecting || (lamp?.key !== 'work' && !lamp?.suggestedWork);
    button.onclick = () => {
      if (!fields.disabled) {
        form.reset();
        setStatus(status);
        $('#job-start').max = $('#job-start').value = view.as_of;
        suggestWork(lamp.suggestedWork);
      }
      dialog.showModal();
    };
  };
}

export function workQueue(vehicle, view, role) {
  const queue = $('#work-queue');
  let showing = false;
  const load = pagedList({
    list: $('#open-jobs'), status: $('#open-jobs-status'), more: $('#more-jobs'), label: 'open work records',
    fetchPage: offset => read('vehicles/' + vehicle.id + '/open-work-records?offset=' + offset),
    rows: data => data.work_records.map(openJob),
    rendered(data, hasRows) {
      queue.hidden = !showing || !hasRows;
      if (!hasRows) return $('#service-title');
    },
    unavailable() { queue.hidden = !showing; }
  });
  function refresh() {
    if (showing) load();
  }
  const action = canEdit(role) && startWork(vehicle, view, refresh);
  return (selection, projecting) => {
    if (action) action(selection, projecting);
    const wasShowing = showing;
    showing = selection?.key === 'work';
    if (!showing) queue.hidden = true;
    else if (!wasShowing) {
      queue.hidden = !view.open_work_count;
      load();
    }
  };
}
