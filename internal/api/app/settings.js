import {$, Notice, read, report, request} from './shell.js';
import {startSettings} from './vehicles.js';
import {colorField, previewAccent} from './color.js';

const form = $('#settings');
const message = $('#settings [role=status]');
const assets = {logomark: 'Square mark', logo: 'Workshop logo', favicon: 'Browser icon', 'app-icon': 'App icon'};

function imageEditor(key) {
  const path = 'site/assets/' + key;
  const row = $('#asset').content.firstElementChild.cloneNode(true);
  const input = row.querySelector('input');
  const status = row.querySelector('[role=status]');
  row.querySelector('span').textContent = assets[key];
  $('#art').append(row);
  let version;
  async function refresh() {
    row.inert = true;
    status.textContent = '';
    status.classList.remove('error');
    try {
      const response = await request(path);
      version = response.headers.get('ETag');
      const url = URL.createObjectURL(await response.blob());
      const image = row.querySelector('img');
      image.onload = image.onerror = () => URL.revokeObjectURL(url);
      image.src = url;
      if (key === 'logomark') {
        for (const mark of document.querySelectorAll('.mark')) mark.src = url;
      }
      row.querySelectorAll('button').forEach(button => { button.disabled = false; });
    } catch (error) {
      row.querySelectorAll('button').forEach(button => { button.disabled = true; });
      report(error, status);
    } finally {
      row.inert = false;
    }
  }

  async function change(file) {
    if (file?.size > 2 * 1024 * 1024) return report(new Notice('Choose a PNG of 2 MiB or less.'), status);
    if (!confirm((file ? 'Publish ' : 'Reset ') + assets[key].toLowerCase() + ' for everyone?')) return;
    $('main').inert = true;
    try {
      await request(path, {method: file ? 'PUT' : 'DELETE', version, body: file?.slice(0, file.size, 'image/png')});
      row.reset();
      // Several slots can inherit this image. Keep any files chosen for
      // other slots while refreshing previews and their independent ETags.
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
    change(input.files[0]);
  };
  row.querySelector('[type=button]').onclick = () => change();
  return refresh;
}

const editors = [];

startSettings(async () => {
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
    for (const zone of Intl.supportedValuesOf?.('timeZone') || []) zones.append(new Option(zone));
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
    if (branding && [...document.querySelectorAll('#art input')].some(input => input.files.length) &&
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
