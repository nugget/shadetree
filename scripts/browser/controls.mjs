import {click, evaluate, fits, selector, text, until, visible} from './driver.mjs';

// Let the header choose the destination tab without leaving the workflow.
export async function checkFillupTarget(expected) {
  await visible('#log-fillup[href]');
  const target = await evaluate(`(() => {
    const link = document.querySelector('#log-fillup');
    link.addEventListener('click', event => event.preventDefault(), {once: true, capture: true});
    link.click();
    return link.target || '_self';
  })()`);
  if (target !== expected) throw new Error('Expected Fillup to target ' + expected + ', got ' + target);
}

export async function checkPanelRows(expected, selector = '#lamps') {
  await until(`(() => {
    const panel = document.querySelector('${selector}');
    const lamps = [...panel.children];
    const iconTop = lamp => lamp.querySelector('.icon, .custom-symbol').getBoundingClientRect().top;
    const rows = [...Map.groupBy(lamps, iconTop).values()];
    const bounds = panel.getBoundingClientRect();
    const width = bounds.width / ${expected[0]};
    const aligned = (lamp, column) => {
      const rect = lamp.getBoundingClientRect();
      return Math.abs(rect.left - bounds.left - column * width) < 1 && Math.abs(rect.width - width) < 1 &&
        rect.width >= 44 && rect.height >= 44 && lamp.scrollWidth <= lamp.clientWidth;
    };
    return rows.map(row => row.length).join() === '${expected.join()}' && rows.every(row => row.every(aligned));
  })()`, selector + ' aligned lamp rows of ' + expected.join(', '));
}

export async function checkEdge() {
  await visible('#switcher');
  if (!await evaluate(`(() => {
    const box = css => document.querySelector(css).getBoundingClientRect();
    const picker = box('#switcher :is(.mark, .thumb)');
    const avatar = box('#avatar .avatar');
    const inset = document.documentElement.clientWidth - avatar.right;
    return inset > 0 && Math.abs(picker.left - inset) < 1 && picker.width === avatar.width &&
      picker.height === avatar.height && box('#avatar').width >= 44;
  })()`)) throw new Error('Header thumbnails differ in size or edge spacing at ' + await evaluate('innerWidth'));
  if (!await evaluate(`Math.abs(document.querySelector('.toolbar .brand').getBoundingClientRect().x * 2 +
      document.querySelector('.toolbar .brand').offsetWidth - document.documentElement.clientWidth) < 2`)) {
    throw new Error('Workshop name is off center');
  }
  if (!await evaluate(`[1, 32, 64].every(y => document.elementFromPoint(0, y)?.closest('#switcher'))`)) {
    throw new Error('Vehicle picker missed the left edge');
  }
  if (!await evaluate(`[1, 32, 64].every(y =>
    document.elementFromPoint(document.documentElement.clientWidth - 1, y)?.closest('#avatar'))`)) {
    throw new Error('Profile menu missed the right edge');
  }
}

export async function checkMenuAlignment() {
  if (!await evaluate(`(() => {
    const menu = document.querySelector('.header-menu:popover-open');
    const button = document.querySelector('[popovertarget="' + menu.id + '"]');
    const frame = getComputedStyle(button, '::before');
    const bounds = menu.getBoundingClientRect();
    const trigger = button.getBoundingClientRect();
    const box = css => document.querySelector(css).getBoundingClientRect();
    const aligned = (a, b) => Math.abs(a - b) < 1;
    if (!aligned(bounds.top, box('.masthead').bottom)) return false;
    if (menu.id === 'user-menu') {
      const picture = (button.querySelector('img') || button.querySelector('.avatar')).getBoundingClientRect();
      const left = trigger.left + parseFloat(frame.left);
      const right = trigger.right - parseFloat(frame.right);
      return aligned(bounds.right, right) && aligned(picture.left - left, right - picture.right);
    }
    const icon = box('#switcher :is(.mark, .thumb)');
    return aligned(bounds.left, trigger.left + parseFloat(frame.left)) &&
      ['.picker-head .mark', '#choices .thumb'].every(css =>
        aligned(icon.left, box(css).left) && aligned(icon.width, box(css).width)) &&
      ['.picker-head a > span', '#choices strong'].every(css => aligned(box('#context').left, box(css).left));
  })()`)) throw new Error('Header menu and trigger are misaligned');
}

export async function checkCurrentRow() {
  await visible('#picker:popover-open [aria-current] #picker-check');
  if (!await evaluate(`(() => {
    const mark = document.querySelector('#picker-check');
    const box = mark.getBoundingClientRect();
    const row = mark.closest('a').getBoundingClientRect();
    const center = rect => rect.top + rect.height / 2;
    return document.querySelectorAll('#picker-check').length === 1 &&
      Math.abs(center(box) - center(row)) < 1 && box.height > parseFloat(getComputedStyle(mark).fontSize) &&
      getComputedStyle(mark).stroke === getComputedStyle(mark.closest('a')).color;
  })()`)) throw new Error('Misaligned or mismatched picker check mark');
}

export async function openSettingsPicker(name, image) {
  await checkEdge();
  await visible('#switcher[popovertarget=picker] > .icon:last-child');
  await visible('#switcher ' + image);
  await text('#context', name);
  await click('#switcher');
  await checkCurrentRow();
  await checkMenuAlignment();
  await text('#picker a[aria-current=true]', name === 'Fleet' ? 'All vehicles' : name);
  await fits('settings vehicle picker');
}

export async function checkTint(mode, percent, color) {
  const actual = await evaluate(`({
    mode: document.querySelector('#tint-mode span').textContent,
    percent: document.querySelector('#tint').valueAsNumber,
    output: document.querySelector('#picker output').value,
    color: getComputedStyle(document.querySelector('#choices .colored')).backgroundColor
  })`);
  if (actual.mode !== mode || actual.percent !== percent || actual.output !== percent + '%' || actual.color !== color) {
    throw new Error(`Expected ${mode} at ${percent}% (${color}), got ${JSON.stringify(actual)}`);
  }
}

export const crop = '.image-editor[open]';
export const saveCrop = () => click(crop + ' .primary');
export const closeCrop = () => until('!' + selector(crop), 'image editor closed');

export async function selectImage(css, width, height = width, dropJPEG = false) {
  await visible(css);
  await evaluate(`(async () => {
    const canvas = document.createElement('canvas');
    canvas.width = ${width};
    canvas.height = ${height};
    const context = canvas.getContext('2d');
    context.fillStyle = '#315b97';
    context.fillRect(0, 0, canvas.width / 2, canvas.height);
    context.fillStyle = '#e04016';
    context.fillRect(canvas.width / 2, 0, canvas.width / 2, canvas.height);
    const input = ${selector(css)};
    const transfer = new DataTransfer();
    if (${dropJPEG}) {
      // A full-size source may exceed the server's presentation limits.
      const jpg = await new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg'));
      transfer.items.add(new File([jpg, new Uint8Array(2 ** 21)], 'photo.jpg', {type: jpg.type}));
      input.dispatchEvent(new DragEvent('drop', {bubbles: true, cancelable: true, dataTransfer: transfer}));
    } else {
      context.clearRect(0, 0, canvas.width / 4, canvas.height);
      const png = await new Promise(resolve => canvas.toBlob(resolve));
      transfer.items.add(new File([png], 'picture.png', {type: png.type}));
      input.files = transfer.files;
      input.dispatchEvent(new Event('change'));
    }
  })()`);
  await visible(crop + ' canvas');
}

export async function savePicture(size) {
  await selectImage('#profile-picture input', size);
  await saveCrop();
  await closeCrop();
  await text('#profile-picture [role=status]', 'Picture saved');
  if (!await evaluate(`['#avatar', '#profile-picture'].every(selector =>
    document.querySelector(selector + ' img')?.naturalWidth === ${size})`)) throw new Error('Missing updated picture');
}

export const ordered = (n, name) => text('#order:not([inert]) #order-list li:nth-child(' + n + ') strong', name);
export async function mode(value) {
  await click('#modes input[value=' + value + ']');
  await visible('#modes:enabled input[value=' + value + ']:checked');
}
