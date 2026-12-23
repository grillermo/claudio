'use strict';
// Turns a text selection into an anchor, shows the Comment / Delete bar, and writes annotations.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;
  const coarse = window.matchMedia('(pointer: coarse)');
  let pending = null;     // last good anchor: tapping the bar can collapse the live selection first
  let barPressed = false; // true while a finger or the mouse is on the bar
  let timer = 0;

  RV.makeAnchor = function (si, so, ei, eo) {
    const { blocks, texts } = RV.state;
    const ctx = RV.anchor.buildAnchor(texts, si, so, ei, eo);
    return {
      start_block: blocks[si].id, end_block: blocks[ei].id,
      start_offset: so, end_offset: eo,
      quote: ctx.quote, prefix: ctx.prefix, suffix: ctx.suffix,
      line_start: blocks[si].line_start, line_end: blocks[ei].line_end,
    };
  };

  // UTF-16 offset of (container, off) from the start of a block body, same units as textContent.length.
  function offsetIn(body, container, off) {
    const r = document.createRange();
    r.setStart(body, 0);
    r.setEnd(container, off);
    return r.toString().length;
  }

  function selectionAnchor() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return null;
    const range = sel.getRangeAt(0);
    if (!$('#doc').contains(range.commonAncestorContainer)) return null;
    let bodies = RV.$$('#doc .blk-body').filter((b) => range.intersectsNode(b));
    if (!bodies.length) return null;
    // A range that merely touches the edge of a body does not count as selecting it.
    if (bodies.length > 1 && bodies[0].contains(range.startContainer) &&
        offsetIn(bodies[0], range.startContainer, range.startOffset) >= bodies[0].textContent.length) bodies = bodies.slice(1);
    if (bodies.length > 1 && bodies[bodies.length - 1].contains(range.endContainer) &&
        offsetIn(bodies[bodies.length - 1], range.endContainer, range.endOffset) === 0) bodies = bodies.slice(0, -1);
    const first = bodies[0];
    const last = bodies[bodies.length - 1];
    const si = Number(first.parentElement.dataset.index);
    const ei = Number(last.parentElement.dataset.index);
    const so = first.contains(range.startContainer) ? offsetIn(first, range.startContainer, range.startOffset) : 0;
    const eo = last.contains(range.endContainer) ? offsetIn(last, range.endContainer, range.endOffset) : last.textContent.length;
    if (si === ei && so >= eo) return null;
    const anchor = RV.makeAnchor(si, so, ei, eo);
    if (!anchor.quote.trim()) return null;
    return { anchor, range };
  }

  function showBar(range) {
    const bar = $('#bar');
    bar.hidden = false;
    if (coarse.matches) {
      bar.className = 'dock';
      bar.style.top = '';
      bar.style.left = '';
      return;
    }
    bar.className = 'float';
    const r = range.getBoundingClientRect();
    bar.style.top = Math.max(8, r.top - 54) + 'px';
    bar.style.left = Math.min(Math.max(8, r.left + r.width / 2 - 100), window.innerWidth - 220) + 'px';
  }

  function hideBar() { $('#bar').hidden = true; }

  function clearPending() {
    pending = null;
    barPressed = false;
    hideBar();
  }

  function onSelectionChange() {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (!RV.isOpen() || RV.state.diffOn || !$('#composer').hidden) return;
      const s = selectionAnchor();
      if (s) {
        pending = s.anchor;
        showBar(s.range);
      } else if (!barPressed) {
        clearPending();
      }
    }, 120);
  }

  RV.actOnSelection = function (kind) {
    if (!pending || !RV.isOpen()) return;
    const anchor = pending;
    clearPending();
    const sel = window.getSelection();
    if (sel) sel.removeAllRanges();
    RV.compose({ kind, anchor });
  };

  // What the open composer holds is kept per review until it is saved or cancelled, so leaving
  // the page (another tab, the app in the background) and coming back shows it again.
  function keepEditor(draft) {
    if (RV.state.review) RV.state.drafts.saveEditor(RV.state.review.id, draft);
  }

  // The composer: a bottom sheet with the quote and a text box. onSave(body) overrides create
  // (used by edit, which passes the annotation's id as `edit`).
  RV.compose = function ({ kind, anchor, initial, onSave, edit = null, caret = null }) {
    const box = $('#composer');
    const ta = el('textarea', {
      rows: '3', maxlength: '16000',
      placeholder: kind === 'deletion' ? 'Reason (optional)' : 'Your comment',
    });
    ta.value = initial || '';
    const keep = () => keepEditor({ kind, anchor, text: ta.value, edit, caret: ta.selectionEnd });
    ta.addEventListener('input', keep);
    const close = () => { box.hidden = true; box.replaceChildren(); keepEditor(null); };
    const save = el('button', { type: 'button', class: 'primary', text: kind === 'deletion' ? 'Mark for deletion' : 'Save' });
    save.addEventListener('click', async () => {
      const body = ta.value.trim();
      if (kind === 'comment' && !body) { ta.focus(); return; }
      save.disabled = true;
      const ok = onSave
        ? await onSave(body)
        : await RV.createAnnotation({ ...anchor, kind, body, source: RV.state.source });
      if (ok) close(); else save.disabled = false;
    });
    box.replaceChildren(
      el('div', { class: 'cmp-title', text: kind === 'deletion' ? 'Delete this text' : 'Comment on' }),
      el('blockquote', { class: 'cmp-quote', text: RV.anchor.clip(anchor.quote, 240) }),
      ta,
      el('div', { class: 'cmp-actions' }, el('button', { type: 'button', text: 'Cancel', onclick: close }), save),
    );
    box.hidden = false;
    hideBar();
    ta.focus();
    if (caret != null) ta.setSelectionRange(caret, caret);
    keep();
  };

  RV.editAnnotation = function (a, text, caret = null) {
    RV.compose({ kind: a.kind, anchor: a, initial: text, edit: a.id, caret, onSave: (body) => RV.updateAnnotation(a.id, body) });
  };

  // Reopens the composer left open on this review, if its text or annotation still exists.
  RV.restoreEditor = function () {
    const id = RV.state.review.id;
    const d = RV.state.drafts.loadEditor(id);
    if (!d) return;
    if (!RV.isOpen()) { RV.state.drafts.saveEditor(id, null); return; }
    if (d.edit != null) {
      const a = RV.state.annotations.find((x) => x.id === d.edit);
      if (a) RV.editAnnotation(a, d.text, d.caret); else RV.state.drafts.saveEditor(id, null);
      return;
    }
    const ids = new Set(RV.state.blocks.map((b) => b.id));
    if (ids.has(d.anchor.start_block) && ids.has(d.anchor.end_block)) {
      RV.compose({ kind: d.kind, anchor: d.anchor, initial: d.text, caret: d.caret });
    } else {
      RV.state.drafts.saveEditor(id, null);
    }
  };

  RV.commentOnBlock = function (i) {
    RV.compose({ kind: 'comment', anchor: RV.makeAnchor(i, -1, i, -1) });
  };

  RV.sectionMenu = function (i, button) {
    RV.closeTransient();
    const range = RV.anchor.sectionRange(RV.state.blocks, i);
    if (!range) return;
    const menu = el('div', { class: 'menu' },
      el('button', {
        type: 'button', text: 'Delete section',
        onclick: () => {
          menu.remove();
          RV.compose({ kind: 'deletion', anchor: RV.makeAnchor(range[0], -1, range[1], -1) });
        },
      }));
    button.parentElement.append(menu);
  };

  RV.closeTransient = function () {
    RV.$$('.menu').forEach((m) => m.remove());
    const box = $('#composer');
    if (!box.hidden) keepEditor(null);
    box.hidden = true;
    box.replaceChildren();
    clearPending();
  };

  RV.createAnnotation = async function (payload) {
    const res = await RV.api('POST', `/api/reviews/${RV.state.review.id}/annotations`, payload);
    if (res.ok) {
      RV.state.annotations.push(res.data);
      RV.refresh();
      return true;
    }
    RV.apiError(res, 'Could not save the annotation.');
    return false;
  };

  RV.updateAnnotation = async function (id, body) {
    const res = await RV.api('PATCH', `/api/reviews/${RV.state.review.id}/annotations/${id}`, { body });
    if (res.ok) {
      RV.state.annotations = RV.state.annotations.map((a) => (a.id === id ? res.data : a));
      RV.refresh();
      return true;
    }
    RV.apiError(res, 'Could not update the annotation.');
    return false;
  };

  RV.deleteAnnotation = async function (id) {
    const res = await RV.api('DELETE', `/api/reviews/${RV.state.review.id}/annotations/${id}`);
    if (res.ok) {
      RV.state.annotations = RV.state.annotations.filter((a) => a.id !== id);
      RV.refresh();
      return true;
    }
    RV.apiError(res, 'Could not delete the annotation.');
    return false;
  };

  document.addEventListener('selectionchange', onSelectionChange);
  const bar = $('#bar');
  bar.addEventListener('pointerdown', () => { barPressed = true; });
  bar.addEventListener('pointerup', () => { setTimeout(() => { barPressed = false; }, 800); });
  bar.addEventListener('mousedown', (e) => e.preventDefault()); // keep the desktop selection alive
  bar.addEventListener('click', (e) => {
    const b = e.target.closest('button[data-act]');
    if (b) RV.actOnSelection(b.dataset.act);
  });
  document.addEventListener('click', (e) => {
    if (!e.target.closest('.menu') && !e.target.closest('.gutter-more')) RV.$$('.menu').forEach((m) => m.remove());
  });
})();
