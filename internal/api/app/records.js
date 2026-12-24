import {element, pageSignal, sectionLoader, setStatus} from './shell.js';

// Append when a More button follows the server's next_offset. Without a
// button, each request replaces the page (for example, a timeline bookmark).
// Rows may be discarded after asynchronous preparation. Register observers
// in appended, once sectionLoader has accepted this page as current.
export function pagedList({list, status, label, more, fetchPage, rows, empty, clear, appended, rendered, unavailable}) {
  const load = sectionLoader(status, label, async (cursor = 0) => {
    if (more) {
      more.onclick = null;
      more.setAttribute('aria-disabled', 'true');
    }
    const {data} = await fetchPage(cursor);
    return {data, entries: await rows(data, cursor)};
  }, ({data, entries}, cursor) => {
    if (!more || !cursor) {
      clear?.(list);
      list.replaceChildren();
    }
    list.append(...entries);
    appended?.(entries);
    const hasRows = list.childElementCount > 0;
    if (!hasRows && empty) list.append(typeof empty === 'string' ? element('p', empty, 'muted') : empty());
    const first = entries[0];
    const target = rendered?.(data, hasRows, cursor) || first?.querySelector('a, summary') || first || list;
    if (target.tabIndex < 0) target.tabIndex = -1;
    if (more) {
      if (document.activeElement === more) target.focus();
      more.hidden = data.next_offset == null;
      more.removeAttribute('aria-disabled');
      more.onclick = () => load(data.next_offset);
    }
    return target;
  }, retry => {
    unavailable?.();
    if (more) {
      if (document.activeElement === more) retry.focus();
      more.hidden = true;
    }
  });
  return load;
}

export function field(list, label, value, detail) {
  if (value == null || value === '') return;
  const row = element('div');
  const content = element('dd', value);
  if (detail) content.append(element('small', detail));
  row.append(element('dt', label), content);
  list.append(row);
}

// Read one-time links from the live control. A clipboard permission prompt
// may outlive the dialog, the link or the authenticated page.
export function copyText(button, status, input, success, fallback, manual) {
  button.onclick = async () => {
    const value = input.value;
    const current = () => !pageSignal.aborted && input.isConnected && input.value === value;
    try {
      await navigator.clipboard.writeText(value);
      if (!current()) return;
      if (manual) manual.hidden = true;
      setStatus(status, success);
    } catch {
      if (!current()) return;
      if (manual) manual.hidden = false;
      setStatus(status, fallback);
      input.focus();
      input.select();
    }
  };
}
