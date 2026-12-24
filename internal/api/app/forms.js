import {pageSignal, report, setStatus} from './shell.js';

// Lock the controls that share a write, including alternate actions such as
// reset or remove. Keep an open dialog cancellable again after any failure.
export async function runSave(scope, status, action, focus = document.activeElement) {
  const dialog = scope.closest('dialog');
  if (pageSignal.aborted || !scope.isConnected || scope.closest('[inert]') || (dialog && !dialog.open)) return;
  const preventClose = event => event.preventDefault();
  dialog?.addEventListener('cancel', preventClose);
  scope.inert = true;
  if (status) setStatus(status);
  try {
    await action();
  } catch (error) {
    report(error, status);
  } finally {
    dialog?.removeEventListener('cancel', preventClose);
    scope.inert = false;
    // A successful action may have navigated, closed the dialog or moved
    // focus. Restore only focus lost while the controls were inert.
    if (!pageSignal.aborted && focus?.isConnected &&
        (document.activeElement === document.body || document.activeElement === dialog)) {
      focus.focus({preventScroll: true});
    }
  }
}

export function onSave(form, status, action, scope = form) {
  form.onsubmit = event => {
    event.preventDefault();
    if (event.submitter?.disabled) return;
    return runSave(scope, status, action);
  };
}
