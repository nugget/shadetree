import {$, displayImage, element, Notice, pageAction, request} from './shell.js';

// Keep the original behind the session-bound download route. Reserve the
// tab during the click, before waiting for the authenticated transfer.
export function openPDF(path) {
  const button = $('#open-pdf');
  button.hidden = false;
  $('#download').classList.remove('primary');
  button.onclick = pageAction(async () => {
    const tab = window.open('about:blank', '_blank');
    if (!tab) throw new Notice('Allow a new tab for this site to open the PDF.');
    tab.opener = null;
    const waiting = tab.document;
    let pending = true;
    tab.addEventListener('pagehide', () => { pending = false; }, {once: true});
    waiting.title = waiting.body.textContent = 'Opening PDF…';
    button.disabled = true;
    let url;
    try {
      const file = await (await request(path + '/content')).blob();
      if (await file.slice(0, 5).text() !== '%PDF-') throw new Notice('The original has no PDF signature.');
      if (!pending || tab.closed) return;
      if (!button.isConnected) return tab.close();
      url = URL.createObjectURL(file.slice(0, file.size, 'application/pdf'));
      tab.location.replace(url);
      // The native viewer needs the URL on reload. Its navigation replaces
      // the waiting document, so watch the tab itself for closure.
      const timer = setInterval(() => {
        if (!tab.closed && button.isConnected) return;
        clearInterval(timer);
        URL.revokeObjectURL(url);
      }, 1000);
    } catch (error) {
      if (url) URL.revokeObjectURL(url);
      if (pending && !tab.closed) tab.close();
      throw error;
    } finally {
      button.disabled = false;
    }
  });
}

export function documentReader(path, count) {
  const reader = $('#reader');
  const stage = $('#preview');
  const input = $('#page-number');
  const previous = $('#previous-page');
  const next = $('#next-page');
  const scale = $('#scale');
  const smaller = $('#zoom-out');
  const larger = $('#zoom-in');
  const expand = $('#expand');
  const dialog = $('.reader-dialog');
  const first = stage.querySelector('img');
  const ratio = first.naturalWidth / first.naturalHeight;
  const pages = new Map();
  let current = 1;
  let fraction = 0;
  let center = .5;
  let busy = false;

  first.alt = 'Page 1 of ' + count;
  $('#page-count').textContent = count;
  $('.reader-controls').hidden = false;
  stage.classList.add('pages');
  stage.tabIndex = 0;
  stage.setAttribute('role', 'region');
  stage.setAttribute('aria-label', 'PDF pages');

  // Keep a small continuous window even for very large documents. Only
  // nearby pages retain decoded images. A jump skips intervening renders.
  function windowAround(number) {
    const start = Math.max(1, number - 20);
    const end = Math.min(count, number + 20);
    for (const [n, page] of pages) {
      if (n < start || n > end) {
        page.remove();
        pages.delete(n);
      }
    }
    for (let n = end; n >= start; n--) {
      if (pages.has(n)) continue;
      const page = element('div', 'Page ' + n, 'sheet');
      page.dataset.page = n;
      page.dataset.ratio = ratio;
      pages.set(n, page);
      stage.insertBefore(page, pages.get(n + 1) || null);
    }
  }

  function layout() {
    const width = stage.clientWidth;
    const height = stage.clientHeight;
    const factor = Number(scale.value) / 100 || 1;
    for (const page of pages.values()) {
      page.style.aspectRatio = page.dataset.ratio;
      const size = scale.value === 'page' ? Math.min(width, height * Number(page.dataset.ratio)) : width * factor;
      page.style.width = Math.round(size) + 'px';
    }
    // Allow the final page to reach the top even in a tall viewport.
    const last = pages.get(count);
    if (last) last.style.marginBottom = Math.max(0, height - last.offsetHeight) + 'px';
  }

  function go(number) {
    current = Math.min(count, Math.max(1, number));
    fraction = 0;
    resize();
  }

  // Preserve the reading position across resizes, zoom and mixed page sizes.
  function resize() {
    if (!stage.clientHeight) return;
    windowAround(current);
    layout();
    const page = pages.get(current);
    stage.scrollTop = page.offsetTop + fraction * page.offsetHeight;
    stage.scrollLeft = center * stage.scrollWidth - stage.clientWidth / 2;
    update();
  }

  function update(pageResized = false) {
    if (!stage.isConnected || !stage.clientHeight) return;
    const top = stage.scrollTop;
    const visible = [...stage.children].filter(page =>
      page.offsetTop + page.offsetHeight > top && page.offsetTop < top + stage.clientHeight);
    if (!visible.length) return;
    const first = visible[0];
    current = Number(first.dataset.page);
    fraction = (top - first.offsetTop) / first.offsetHeight;
    center = (stage.scrollLeft + stage.clientWidth / 2) / stage.scrollWidth;
    // A decode can finish before the scroll event. Read the live position
    // above before changing page dimensions or moving the page window.
    if (pageResized || !pages.has(Math.max(1, current - 5)) || !pages.has(Math.min(count, current + 5))) {
      resize();
      return;
    }
    if (document.activeElement !== input) input.value = current;
    previous.disabled = current === 1;
    next.disabled = current === count;
    smaller.disabled = first.offsetWidth <= Math.round(stage.clientWidth / 2);
    larger.disabled = scale.value === '400';
    const nearby = [...visible, pages.get(current + visible.length), pages.get(current - 1)].filter(Boolean);
    for (const page of pages.values()) {
      if (!nearby.includes(page) && page.firstElementChild) {
        page.textContent = 'Page ' + page.dataset.page;
        delete page.dataset.size;
      }
    }
    if (busy) return;
    // The renderer serializes conversions. Re-evaluate the viewport after
    // each request so that a fast scroll never queues the entire document.
    const missing = visible.find(page => !page.firstElementChild);
    if (missing) return void load(missing, 2048);
    const detail = visible.find(page => page.dataset.size === '2048' &&
      Math.max(page.offsetWidth, page.offsetHeight) * devicePixelRatio > 2048);
    if (detail) return void load(detail, 4096);
    const ahead = nearby.find(page => !page.firstElementChild);
    if (ahead) void load(ahead, 2048);
  }

  async function load(page, size) {
    busy = true;
    const n = page.dataset.page;
    let pageResized = false;
    try {
      const response = await request(path + '/preview?page=' + n + '&size=' + size);
      if (!page.isConnected) return;
      if (response.status !== 200 || response.headers.get('X-Shadetree-Preview-Page') !== n ||
          Number(response.headers.get('X-Shadetree-Preview-Pages')) !== count) throw new Error('Missing page');
      await displayImage(response, [page], 'Page ' + n + ' of ' + count);
      if (!page.isConnected) return;
      page.dataset.size = size;
      const image = page.firstElementChild;
      const ratio = image.naturalWidth / image.naturalHeight;
      pageResized = Number(page.dataset.ratio) !== ratio;
      page.dataset.ratio = ratio;
    } catch {
      if (!page.isConnected) return;
      // Keep a readable rendition if the larger one fails.
      if (page.querySelector('img')) {
        page.dataset.size = 'fallback';
        return;
      }
      const retry = element('button', 'Retry page ' + n);
      page.replaceChildren(retry);
      retry.onclick = () => {
        delete page.dataset.size;
        page.textContent = 'Page ' + n;
        update();
      };
    } finally {
      busy = false;
      update(pageResized);
    }
  }

  function zoom(direction) {
    const steps = [50, 75, 100, 125, 150, 200, 300, 400];
    const percent = Math.round(pages.get(current).offsetWidth / stage.clientWidth * 100);
    const target = (direction > 0 ? steps : steps.reverse()).find(step => direction * (step - percent) > 0);
    if (!target) return;
    scale.value = target === 100 ? 'width' : String(target);
    resize();
  }

  previous.onclick = () => go(current - 1);
  next.onclick = () => go(current + 1);
  input.onfocus = () => input.select();
  input.onblur = () => {
    const n = Number(input.value);
    if (Number.isInteger(n) && n > 0 && n <= count && n !== current) go(n);
    input.value = current;
  };
  input.onkeydown = event => {
    if (event.key !== 'Enter') return;
    event.preventDefault();
    input.blur();
    stage.focus({preventScroll: true});
  };
  smaller.onclick = () => zoom(-1);
  larger.onclick = () => zoom(1);
  scale.onchange = resize;
  stage.onkeydown = event => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    switch (event.key) {
      case 'PageDown': go(current + 1); break;
      case 'PageUp': go(current - 1); break;
      case '+': case '=': zoom(1); break;
      case '-': zoom(-1); break;
      default: return;
    }
    event.preventDefault();
  };

  function expanded(open) {
    const label = open ? 'Close expanded reader' : 'Expand reader';
    expand.title = label;
    expand.setAttribute('aria-label', label);
    expand.querySelector('path').setAttribute('d', open ? 'M5 5l14 14M19 5 5 19' : 'M4 9V4h5m6 0h5v5m0 6v5h-5m-6 0H4v-5');
    resize();
  }
  expand.onclick = () => {
    if (dialog.open) return dialog.close();
    dialog.append(reader);
    dialog.showModal();
    expanded(true);
    stage.focus({preventScroll: true});
  };
  dialog.onclose = () => {
    dialog.before(reader);
    expanded(false);
    expand.focus({preventScroll: true});
  };

  stage.replaceChildren();
  windowAround(1);
  pages.get(1).replaceChildren(first);
  pages.get(1).dataset.size = 2048;
  go(1);
  stage.onscroll = () => update();
  const observer = new ResizeObserver(() => {
    if (!stage.isConnected) return observer.disconnect();
    resize();
  });
  observer.observe(stage);
}
