import {count} from './format.js';
import {onSave, runSave} from './forms.js';
import {labels} from './indicators.js';
import {serviceBadge, serviceDraft, symbolInput} from './service-editor.js';
import {canEdit, $, element, Notice, pageAction, pageSignal, read, rememberedContext, request, sectionLoader, setStatus} from './shell.js';
import {startWithPicker} from './vehicles.js';

const search = $('#search');
const filter = $('#filter');
const list = $('#catalog');
const add = $('#add-service');

function serviceEditor(user, refresh) {
  const dialog = $('#edit-service');
  const form = dialog.querySelector('form');
  const status = form.querySelector('[role=status]');
  const artwork = symbolInput(status);
  const name = form.elements.namedItem('name');
  const retire = $('#retire');
  let record, path, opening;
  const draft = serviceDraft(dialog, () => {
    record = null;
    dialog.close();
    refresh();
  });

  function finish(message, state) {
    if (pageSignal.aborted) return;
    dialog.close();
    setStatus($('#saved'), message);
    filter.value = state;
    search.value = '';
    refresh();
    search.focus({preventScroll: true});
  }

  retire.onclick = () => {
    if (record.attempted) {
      setStatus(status, 'Confirm or discard the pending edit before retiring this service.', true);
      return;
    }
    if (!confirm('Retire “' + record.data.name + '” for the whole workshop? Reminders stop on every vehicle. Earlier work keeps its service name.')) return;
    runSave(dialog, status, async () => {
      await request(path, {method: 'DELETE', version: record.version});
      finish('Service retired.', 'retired');
    });
  };
  $('#cancel').onclick = () => dialog.close();
  onSave(form, status, async () => {
    const value = {name: name.value.trim(), ...artwork.value()};
    if (!value.name) throw new Notice('Enter a service name.');
    if (form.elements.description.value) value.description = form.elements.description.value;
    if (record) await draft.edit(path, record, value);
    else await draft.create('services', value);
    finish('Saved ' + value.name + ' for the workshop.', 'active');
  }, dialog);

  const open = pageAction(async id => {
    if (opening || dialog.open) return;
    if (draft.pending(record)) {
      dialog.showModal();
      return;
    }
    opening = true;
    try {
      path = id && 'services/' + id;
      record = id ? await read(path) : null;
      if (pageSignal.aborted) return;
      $('#service-title').textContent = id ? 'Edit service' : 'Add service';
      name.value = record?.data.name ?? '';
      form.elements.description.value = record?.data.description ?? '';
      artwork.show(record?.data.indicator, record?.data.indicator_png);
      retire.hidden = !id || user.role !== 'admin';
      setStatus(status);
      dialog.showModal();
    } finally {
      opening = false;
    }
  }, id => 'service:' + id);
  add.onclick = () => open();
  return open;
}

function row(service, edit) {
  const line = element('div', null, 'catalog-row');
  const label = element('div');
  label.append(element('strong', service.name));
  if (service.description) label.append(element('p', service.description, 'muted'));
  const type = service.indicator_png ? 'Custom image' : labels[service.indicator] || 'Service wrench';
  line.append(serviceBadge(service), label, element('small', service.inactive ? 'Retired' : type, 'muted'));
  if (edit && !service.inactive) {
    const button = element('button', 'Edit');
    button.setAttribute('aria-label', 'Edit ' + service.name);
    button.setAttribute('aria-haspopup', 'dialog');
    button.onclick = () => edit(service.id);
    line.append(button);
  }
  return line;
}

startWithPicker(async user => {
  const id = rememberedContext(user);
  if (/^[a-f0-9-]{36}$/.test(id)) {
    const link = $('#return-schedule');
    link.href = '/app/vehicle/' + id + '/schedule';
    link.textContent = 'Back to service schedule';
    link.hidden = false;
  }
  const edit = canEdit(user.role) && serviceEditor(user, () => load());
  let services;
  function render() {
    const needle = search.value.trim().toLowerCase();
    const matches = services.filter(s => (filter.value === 'all' || s.inactive === (filter.value === 'retired')) &&
      [s.name, s.description].some(value => value?.toLowerCase().includes(needle)));
    list.replaceChildren(...matches.map(s => row(s, edit)));
    $('#results').textContent = count(matches.length, 'service');
    if (!matches.length) list.append(element('p', services.length ? 'No matching services.' : 'No workshop services yet.', 'muted'));
    return search;
  }
  search.oninput = filter.onchange = render;
  const load = sectionLoader($('#list-status'), 'the service catalog', () => read('services'), ({data}) => {
    services = data.entries;
    add.hidden = !edit;
    $('.service-list').hidden = false;
    return render();
  }, () => { $('.service-list').hidden = add.hidden = true; });
  await load();
});
