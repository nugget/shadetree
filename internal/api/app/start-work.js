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

function startWork(vehicle, view, refresh) {
  const dialog = $('#new-job');
  const form = $('#new-work');
  const submit = $('#create-job');
  const fields = form.querySelector('fieldset');
  const discard = $('#discard-start');
  const status = $('#new-work-status');
  let create = creator('work-records');
  $('#new-job-title').textContent = 'Start work on ' + vehicle.display_name;
  $('#job-start').max = $('#job-start').defaultValue = view.as_of;
  $('#start-work').onclick = () => dialog.showModal();
  $('#cancel-job').onclick = () => dialog.close();
  function editable() {
    fields.disabled = false;
    discard.hidden = true;
    submit.textContent = 'Start work';
  }
  discard.onclick = () => {
    if (!confirm('Discard this retry? A job already saved will stay in the archive.')) return;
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
    try {
      const id = await create({
        vehicle_id: vehicle.id, provider_kind: $('#job-provider').value,
        started_on: $('#job-start').value, summary, ...(notes && {notes})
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
      submit.textContent = 'Retry start';
      throw new Notice('Could not confirm the job. Retry to check the same save.');
    }
  });
}

export function workQueue(vehicle, view, role) {
  const load = pagedList({
    list: $('#open-jobs'), status: $('#open-jobs-status'), more: $('#more-jobs'), label: 'open jobs',
    fetchPage: offset => read('vehicles/' + vehicle.id + '/open-work-records?offset=' + offset),
    rows: data => data.work_records.map(openJob),
    empty: 'No open jobs.'
  });
  if (canEdit(role)) startWork(vehicle, view, load);
  return load;
}
