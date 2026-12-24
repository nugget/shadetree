// All three interactions commit one move. During a drag the DOM order stays
// intact so dropping outside the list or cancelling needs no rollback.
export function reorder(list, move, choose) {
  let drag, suppressClick;
  const indexOf = handle => Array.prototype.indexOf.call(list.children, handle.parentElement);

  list.onclick = event => {
    const button = event.target.closest('.handle');
    if (!button || list.inert) return;
    if (event.detail && button === suppressClick) return;
    choose(button, indexOf(button));
  };

  list.onkeydown = event => {
    const button = event.target.closest('.handle');
    if (!button || drag || list.inert) return;
    const from = indexOf(button);
    const last = list.childElementCount - 1;
    const to = {ArrowUp: from - 1, ArrowDown: from + 1, Home: 0, End: last}[event.key];
    if (to === undefined) return;
    event.preventDefault();
    move(from, Math.max(0, Math.min(last, to)));
  };

  list.onpointerdown = event => {
    const button = event.target.closest('.handle');
    if (!button || !event.isPrimary || event.button !== 0 || drag || list.inert) return;
    suppressClick = null;
    const row = button.parentElement;
    const rect = row.getBoundingClientRect();
    button.setPointerCapture(event.pointerId);
    drag = {
      button, row, pointer: event.pointerId, from: indexOf(button), height: rect.height,
      start: event.clientY, offset: event.clientY - rect.top
    };
  };

  list.onpointermove = event => {
    if (event.pointerId !== drag?.pointer) return;
    drag.y = event.clientY;
    if (drag.frame) return;
    if (!drag.active) {
      if (Math.abs(drag.y - drag.start) < 4) return;
      drag.active = true;
      drag.row.classList.add('lift');
      list.classList.add('moving');
    }
    paint();
  };

  function offsetAt(y, rect, item) {
    const offset = y - rect.top - list.clientTop + list.scrollTop - item.offset;
    return Math.max(0, Math.min((list.childElementCount - 1) * item.height, offset));
  }

  function paint() {
    if (!list.isConnected || list.inert || drag.button.hidden) return finish();
    drag.frame = null;
    const rect = list.getBoundingClientRect();
    const top = Math.max(rect.top, document.querySelector('.masthead').getBoundingClientRect().bottom);
    const bottom = Math.min(rect.bottom, innerHeight);
    const speed = Math.min(0, drag.y - top - 32) + Math.max(0, drag.y - bottom + 32);
    if (speed) {
      const before = list.scrollTop;
      list.scrollTop += Math.max(-12, Math.min(12, speed / 4));
      if (list.scrollTop !== before) drag.frame = requestAnimationFrame(paint);
    }

    const {from, height} = drag;
    const offset = offsetAt(drag.y, rect, drag);
    const to = Math.round(offset / height);
    drag.row.style.transform = 'translateY(' + (offset - from * height) + 'px)';
    if (to !== drag.to) {
      drag.to = to;
      for (let i = 0; i < list.childElementCount; i++) {
        const row = list.children[i];
        let rank = i;
        if (i === from) rank = to;
        else if (i > from && i <= to) rank--;
        else if (i < from && i >= to) rank++;
        if (i !== from) row.style.transform = 'translateY(' + (rank - i) * height + 'px)';
        row.querySelector('.position').textContent = rank + 1;
      }
    }
  }

  function finish(event) {
    if (!drag || (event && event.pointerId !== drag.pointer)) return;
    const last = drag;
    drag = null;
    if (!last.active) return;
    suppressClick = last.button;
    cancelAnimationFrame(last.frame);
    list.classList.remove('moving');
    last.row.classList.remove('lift');
    for (let i = 0; i < list.childElementCount; i++) {
      list.children[i].style.transform = '';
      list.children[i].querySelector('.position').textContent = i + 1;
    }
    if (event?.type !== 'pointerup' || list.inert || last.button.hidden) return;
    const rect = list.getBoundingClientRect();
    if (event.clientX >= rect.left && event.clientX <= rect.right &&
        event.clientY >= rect.top && event.clientY <= rect.bottom) {
      move(last.from, Math.round(offsetAt(event.clientY, rect, last) / last.height));
    }
  }

  list.onpointerup = list.onpointercancel = list.onlostpointercapture = finish;
  window.addEventListener('keydown', event => { if (event.key === 'Escape') finish(); });
  window.addEventListener('blur', () => finish());
  window.addEventListener('pagehide', () => finish());
}
