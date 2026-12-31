'use strict';
// Turns a text selection into an anchor, shows the Comment / Delete bar, and writes annotations.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;
  const coarse = window.matchMedia('(pointer: coarse)');
  let pending = null;     // last good anchor: tapping the bar can collapse the live selection first
  let section = null;     // [first, last] block of the selected heading's section, or null
  let barPressed = false; // true while a finger or the mouse is on the bar
  let timer = 0;
  let composers = 0;      // counts composers opened, so a late reply can tell it was replaced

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
    return { anchor, range, section: RV.anchor.selectionSection(RV.state.blocks, si, ei) };
  }

  function showBar(range) {
    const bar = $('#bar');
    bar.hidden = false;
    $('#bar [data-act="section"]').hidden = !section;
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
    section = null;
    barPressed = false;
    hideBar();
  }

  function onSelectionChange() {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (!RV.isOpen() || RV.state.diffOn || !$('#composer').hidden) return;
      if (RV.editing && RV.editing()) { clearPending(); return; } // selecting inside an edit is only that
      const s = selectionAnchor();
      if (s) {
        pending = s.anchor;
        section = s.section;
        showBar(s.range);
      } else if (!barPressed) {
        clearPending();
      }
    }, 120);
  }

  RV.actOnSelection = function (kind) {
    if (!pending || !RV.isOpen()) return;
    // "Delete section" marks the whole section under the selected heading, not just the selection.
    const anchor = kind === 'section' && section ? RV.makeAnchor(section[0], -1, section[1], -1) : pending;
    if (kind === 'section') kind = 'deletion';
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
  // `key` names a new comment for the server, so saving again after a lost reply is the same one.
  RV.compose = function ({ kind, anchor, initial, onSave, edit = null, caret = null, base = null, key = null }) {
    // Only one composer draft is kept per review: a new one would overwrite the unsent text.
    if (RV.state.orphanEditor) { RV.toast('Discard the unsaved comment at the top of the page first.'); return false; }
    // A decision that succeeds clears the drafts, so text typed meanwhile would be lost.
    if (RV.deciding && RV.deciding()) { RV.toast('Sending your decision. Try again in a moment.'); return false; }
    if (edit == null && !key) key = newKey();
    composers += 1;
    const box = $('#composer');
    const ta = el('textarea', {
      rows: '3', maxlength: '16000',
      placeholder: kind === 'deletion' ? 'Reason (optional)' : 'Your comment',
    });
    ta.value = initial || '';
    const keep = () => keepEditor({ kind, anchor, text: ta.value, edit, caret: ta.selectionEnd, base, key });
    ta.addEventListener('input', keep);
    const close = () => { box.hidden = true; box.replaceChildren(); keepEditor(null); };
    const cancel = el('button', { type: 'button', text: 'Cancel', onclick: close });
    const save = el('button', { type: 'button', class: 'primary', text: kind === 'deletion' ? 'Mark for deletion' : 'Save' });
    const sending = (on) => { save.disabled = cancel.disabled = ta.readOnly = on; };
    save.addEventListener('click', async () => {
      // Dictating: wait for the last words (as a decision does) before reading the text.
      if (RV.mic && RV.mic.active()) {
        save.disabled = cancel.disabled = true;
        await RV.mic.settle();
      }
      const body = ta.value.trim();
      if (kind === 'comment' && !body) { sending(false); ta.focus(); return; }
      sending(true);
      const ok = onSave
        ? await onSave(body)
        : await RV.createAnnotation({ ...anchor, kind, body, source: RV.state.source, client_key: key });
      // Escape, or a composer opened since, took this one away: what is in the box now stays.
      if (!box.contains(ta)) {
        const d = RV.state.drafts.loadEditor(RV.state.review.id);
        const same = !!d && d.text.trim() === ta.value.trim();
        if (ok) {
          if (same && d.key === key && d.edit === edit) keepEditor(null);
        } else if (!same && body) { // not saved, and no draft holds it: set it aside
          RV.state.drafts.addAside(RV.state.review.id, { text: ta.value, quote: anchor.quote });
        }
        RV.renderUnsent();
        return;
      }
      if (ok) { close(); return; }
      sending(false);
      if (ok === null) { key = newKey(); keep(); } // that key's comment is gone: the next Save adds it anew
    });
    box.replaceChildren(
      el('div', { class: 'cmp-title', text: kind === 'deletion' ? 'Delete this text' : 'Comment on' }),
      el('blockquote', { class: 'cmp-quote', text: RV.anchor.clip(anchor.quote, 240) }),
      ta,
      el('div', { class: 'cmp-actions' }, cancel, save),
    );
    box.hidden = false;
    hideBar();
    ta.focus();
    if (caret != null) ta.setSelectionRange(caret, caret);
    keep();
    return true;
  };

  RV.editAnnotation = function (a, text, caret = null, base = a.updated_at) {
    RV.compose({ kind: a.kind, anchor: a, initial: text, edit: a.id, caret, base, onSave: (body) => RV.updateAnnotation(a.id, body, base, a) });
  };

  function newKey() {
    // crypto.randomUUID needs https; getRandomValues does not.
    return [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('');
  }

  // Reopens the composer left open on this review, if its text or annotation still exists.
  RV.restoreEditor = function () {
    const id = RV.state.review.id;
    const d = RV.state.drafts.loadEditor(id);
    if (!d) return;
    if (!RV.isOpen()) return; // web/unsent.js offers the text back
    if (d.edit != null) {
      const a = RV.state.annotations.find((x) => x.id === d.edit);
      if (a) RV.editAnnotation(a, d.text, d.caret, d.base || a.updated_at); else orphan(d);
      return;
    }
    const ids = new Set(RV.state.blocks.map((b) => b.id));
    if (ids.has(d.anchor.start_block) && ids.has(d.anchor.end_block)) {
      RV.compose({ kind: d.kind, anchor: d.anchor, initial: d.text, caret: d.caret, key: d.key });
    } else {
      orphan(d);
    }
  };

  // The kept draft d lost its place. Without text there is nothing to offer back (or to discard).
  function orphan(d) {
    if (!d.text.trim()) { RV.state.drafts.saveEditor(RV.state.review.id, null); return; }
    RV.state.orphanEditor = true;
    RV.renderUnsent();
  }

  RV.closeTransient = function () {
    const box = $('#composer');
    if (!box.hidden) keepEditor(null);
    box.hidden = true;
    box.replaceChildren();
    clearPending();
  };

  RV.createAnnotation = async function (payload) {
    const res = await RV.api('POST', `/api/reviews/${RV.state.review.id}/annotations`, payload);
    if (res.ok) {
      // A retried save answers with a comment the page may already list.
      RV.state.annotations = [...RV.state.annotations.filter((a) => a.id !== res.data.id), res.data];
      RV.refresh();
      return true;
    }
    // The review is gone, or an earlier try under this client_key was saved (its reply lost) and
    // deleted since. Only a new key gets past the second.
    if (res.status === 404 && payload.client_key) {
      RV.toast('Could not save: the comment or its review is no longer there. Save again to retry.');
      return null;
    }
    RV.apiError(res, 'Could not save the annotation.');
    return false;
  };

  // base is the updated_at the edit started from. When someone else changed the comment since,
  // the composer stays open with this text and theirs is shown in the page; saving again from
  // there replaces it on purpose. When the comment `was` has been deleted, the text reopens as
  // a new comment on the same passage.
  RV.updateAnnotation = async function (id, body, base, was) {
    const asked = composers;
    const res = await RV.api('PATCH', `/api/reviews/${RV.state.review.id}/annotations/${id}`,
      base ? { body, expected_updated_at: base } : { body });
    if (res.status === 409 && res.data && res.data.code === 'stale') {
      const theirs = res.data.annotation;
      RV.state.annotations = RV.state.annotations.map((a) => (a.id === id ? theirs : a));
      RV.refresh();
      if (composers !== asked) return false; // a newer composer: compose's save keeps this text
      RV.editAnnotation(theirs, body);
      RV.toast('Changed on another device to: \u201c' + RV.anchor.clip(theirs.body || '', 120) + '\u201d. Save again to replace it.');
      return false;
    }
    if (res.status === 404 && was) {
      RV.state.annotations = RV.state.annotations.filter((a) => a.id !== id);
      RV.refresh();
      if (composers !== asked) return false;
      const { start_block, end_block, start_offset, end_offset, quote, prefix, suffix, line_start, line_end } = was;
      RV.compose({
        kind: was.kind, initial: body,
        anchor: { start_block, end_block, start_offset, end_offset, quote, prefix, suffix, line_start, line_end },
      });
      RV.toast('That comment was deleted. Save again to add this as a new one.');
      return false;
    }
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
})();
