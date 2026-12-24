// Inputs and the API use opaque, six-digit sRGB colors.
export function rgb(hex) {
  return hex.slice(1).match(/../g).map(c => parseInt(c, 16));
}

export function luminance(channels) {
  const [r, g, b] = channels.map(channel => {
    const c = channel / 255;
    return c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4;
  });
  return .2126 * r + .7152 * g + .0722 * b;
}

// Match the public page template's choice of black or white for an accent.
export function darkInk(light) {
  const background = light + .05;
  return background / .05 > 1.05 / background;
}

export function previewAccent(button, color) {
  button.style.setProperty('--accent', color);
  const ink = color && (darkInk(luminance(rgb(color))) ? 'black' : 'white');
  button.style.setProperty('--on-accent', ink);
}

// Only the text input has a name. It can express an empty value separately
// from black, which the native color picker cannot do.
export function colorField(input, fallback = '', preview) {
  const field = input.closest('.color-field');
  const picker = field.querySelector('[type=color]');
  const clear = field.querySelector('button');
  if (fallback) input.placeholder = fallback;

  function sync() {
    const color = input.validity.valid ? input.value.toLowerCase() || fallback : '';
    if (picker.value !== color) picker.value = color || '#808080';
    field.style.setProperty('--swatch', color);
    clear.hidden = !input.value;
    preview?.(color);
  }

  input.oninput = sync;
  picker.oninput = () => {
    input.value = picker.value;
    sync();
  };
  clear.onclick = () => {
    input.value = '';
    input.dispatchEvent(new Event('input', {bubbles: true}));
    input.focus();
  };
  // The reset event fires before native controls regain their default values.
  input.form.addEventListener('reset', () => requestAnimationFrame(sync));
  sync();
  return sync;
}
