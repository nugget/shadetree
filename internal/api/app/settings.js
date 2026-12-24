import {timeZones} from './format.js';
import {$, read, report, request} from './shell.js';
import {startWithPicker} from './vehicles.js';
import {colorField, previewAccent} from './color.js';
import {imagePicker} from './image.js';

const form = $('#settings');
const message = $('#settings [role=status]');
const assets = {logomark: 'Square mark', logo: 'Workshop logo', favicon: 'Browser icon', 'app-icon': 'App icon'};

function imageEditor(key) {
  const path = 'site/assets/' + key;
  const row = $('#asset').content.firstElementChild.cloneNode(true);
  const input = row.querySelector('input');
  const status = row.querySelector('[role=status]');
  const publish = row.querySelector('.primary');
  const reset = row.querySelector('[type=button]');
  const [image, preview] = row.querySelectorAll('img');
  const arrow = row.querySelector('.asset-images span');
  row.querySelector('strong').textContent = assets[key];
  input.setAttribute('aria-label', 'Choose image for ' + assets[key].toLowerCase());
  $('#art').append(row);
  let version, staged;
  function show(target, blob) {
    const url = URL.createObjectURL(blob);
    target.onload = target.onerror = () => URL.revokeObjectURL(url);
    target.src = url;
  }
  function stage(file) {
    staged = file;
    if (file) show(preview, file);
    else preview.removeAttribute('src');
    publish.hidden = preview.hidden = arrow.hidden = !file;
    reset.textContent = file ? 'Discard' : 'Reset';
    status.classList.remove('error');
    status.textContent = file ? 'Preview only. Publish to show this image to everyone.' : '';
  }
  imagePicker(row, {
    title: assets[key], action: 'Use image', shape: key, limit: 2048, status,
    description: key === 'logo' ? 'The logo keeps its original proportions.' : 'The published image will be square.',
    save: stage
  });

  async function refresh() {
    // Inherited artwork can change with another slot. Show the new public
    // image alongside any local preview before accepting a publish.
    row.inert = true;
    if (!staged) status.textContent = '';
    status.classList.remove('error');
    try {
      const response = await request(path);
      version = response.headers.get('ETag');
      show(image, await response.blob());
      if (key === 'logomark') {
        for (const mark of document.querySelectorAll('.mark')) mark.src = image.src;
      }
      input.disabled = reset.disabled = publish.disabled = false;
    } catch (error) {
      input.disabled = reset.disabled = publish.disabled = true;
      report(error, status);
    } finally {
      row.inert = false;
    }
  }

  async function change(file) {
    if (!confirm((file ? 'Publish ' : 'Reset ') + assets[key].toLowerCase() + ' for everyone?')) return;
    $('main').inert = true;
    try {
      await request(path, {method: file ? 'PUT' : 'DELETE', version, body: file});
      stage(null);
      // Several slots can inherit this image.
      await Promise.all(editors.map(refresh => refresh()));
      if (!status.textContent) status.textContent = assets[key] + (file ? ' published.' : ' reset.');
    } catch (error) {
      report(error, status);
    } finally {
      $('main').inert = false;
    }
  }
  row.onsubmit = event => {
    event.preventDefault();
    if (staged) change(staged);
  };
  reset.onclick = () => staged ? stage(null) : change();
  return refresh;
}

const editors = [];

startWithPicker(async () => {
  let {data, version} = await read('site/settings');
  const inputs = form.querySelectorAll('input[name]');
  function populate() {
    for (const input of inputs) input.defaultValue = data[input.name] ?? '';
    form.reset();
  }
  populate();
  const accent = $('[data-default-accent]');
  if (accent) {
    const save = form.querySelector('.primary');
    colorField(form.elements.accent_color, accent.dataset.defaultAccent, color => previewAccent(save, color));
  }
  const zones = $('#zones');
  if (zones) {
    for (const zone of timeZones()) zones.append(new Option(zone));
  }
  form.oninput = form.onreset = () => { message.textContent = ''; };
  form.onsubmit = async event => {
    event.preventDefault();
    const patch = {};
    for (const input of inputs) {
      if (input.value === input.defaultValue) continue;
      const text = input.value.trim();
      patch[input.name] = text === '' ? null : input.type === 'number' ? input.valueAsNumber : text;
    }
    if (!Object.keys(patch).length) {
      message.classList.remove('error');
      message.textContent = 'No changes to save.';
      return;
    }
    const branding = ['name', 'short_name', 'accent_color'].some(key => key in patch);
    if (branding && $('#art .primary:not([hidden])') &&
        !confirm('Saving the workshop identity reloads this page. Discard unpublished image selections?')) return;
    $('main').inert = true;
    try {
      await request('site/settings', {method: 'PATCH', version, value: patch});
      if (branding) return location.reload();
      ({data, version} = await read('site/settings'));
      populate();
      message.classList.remove('error');
      message.textContent = 'Settings saved.';
    } catch (error) {
      report(error, message);
    } finally {
      $('main').inert = false;
    }
  };
  if (!$('#art')) return;
  // The phone index lists sections only. Avoid downloading every public
  // image until the workshop identity panel is actually on screen.
  const observer = new IntersectionObserver(entries => {
    if (!entries.some(entry => entry.isIntersecting)) return;
    observer.disconnect();
    if (!form.isConnected) return;
    editors.push(...Object.keys(assets).map(imageEditor));
    for (const refresh of editors) refresh();
  });
  observer.observe($('#art').parentElement);
}, true);
