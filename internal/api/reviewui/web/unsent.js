'use strict';
// Text the user typed that this review can no longer take: a note or a comment written while the
// review was decided or replaced elsewhere, or a comment on a passage that is gone. It stays in
// localStorage (web/drafts.js) and is shown here to copy or discard, never dropped silently.
// unsentTexts has no DOM, so `node --test` runs it (jstest/unsent.test.js).
(function () {
  // The kept texts to offer back for review id: [{ kind, label, text }]. While the review is
  // open, the note and a restorable comment are in their own fields, so only a comment that lost
  // its place (orphan) is listed.
  function unsentTexts(drafts, id, { open, orphan }) {
    const out = [];
    const note = open ? null : drafts.loadNote(id);
    if (note && note.text.trim()) out.push({ kind: 'note', label: 'Your note was not sent', text: note.text });
    const editor = !open || orphan ? drafts.loadEditor(id) : null;
    if (editor && editor.text.trim()) {
      const quote = editor.anchor.quote ? ` on \u201c${editor.anchor.quote.slice(0, 80)}\u201d` : '';
      out.push({ kind: 'editor', label: `Your comment${quote} was not saved`, text: editor.text });
    }
    return out;
  }

  if (typeof module !== 'undefined') module.exports = { unsentTexts };
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { $, el } = RV;

  RV.renderUnsent = function () {
    const r = RV.state.review;
    const drafts = RV.state.drafts;
    const items = unsentTexts(drafts, r.id, { open: RV.isOpen(), orphan: !!RV.state.orphanEditor });
    // Another tab can remove the stored draft: then nothing is waiting, and nothing should block.
    if (!items.some((it) => it.kind === 'editor')) RV.state.orphanEditor = false;
    $('#unsent').replaceChildren(...items.map((it) => {
      const ta = el('textarea', { rows: '3', readonly: true, 'aria-label': it.label });
      ta.value = it.text;
      return el('div', { class: 'banner warn unsent' },
        el('p', { text: it.label }), ta,
        RV.copyButton(() => it.text, { label: 'Copy', what: it.kind === 'note' ? 'note' : 'comment' }),
        el('button', {
          type: 'button', text: 'Discard', onclick: () => {
            if (it.kind === 'note') drafts.saveNote(r.id, { text: '', open: false });
            else { drafts.saveEditor(r.id, null); RV.state.orphanEditor = false; }
            RV.renderUnsent();
          },
        }));
    }));
  };
})();
