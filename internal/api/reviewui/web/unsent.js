'use strict';
// Text the user typed that this review can no longer take: a note, a comment or an edit written
// while the review was decided or replaced elsewhere, a comment on a passage that is gone, or an
// edit of a text that changed elsewhere or that the server refused. It stays in
// localStorage (web/drafts.js) and is shown here to copy or discard, never dropped silently.
// unsentTexts has no DOM, so `node --test` runs it (jstest/unsent.test.js).
(function () {
  const on = (quote) => (quote ? ` on \u201c${quote.slice(0, 80)}\u201d` : '');

  // The kept texts to offer back for review id: [{ kind, label, text }]. While the review is
  // open, the note and a restorable comment are in their own fields, so only a comment that lost
  // its place (orphan) is listed, plus any set aside. sentNote is the note the decision carries:
  // the same text was sent, even if this page never got the reply. An edit still waiting to be
  // sent shows in the document, so an open review lists only those the server refused.
  function unsentTexts(drafts, id, { open, orphan, sentNote }) {
    const out = [];
    const note = open ? null : drafts.loadNote(id);
    if (note && note.text.trim() && note.text.trim() !== (sentNote || '').trim()) out.push({ kind: 'note', label: 'Your note was not sent', text: note.text });
    const editor = !open || orphan ? drafts.loadEditor(id) : null;
    if (editor && editor.text.trim()) {
      out.push({ kind: 'editor', label: `Your comment${on(editor.anchor.quote)} was not saved`, text: editor.text });
    }
    drafts.loadAside(id).forEach((a) => {
      out.push({ kind: 'aside', item: a, label: `Your ${a.edit ? 'edit' : 'comment'}${on(a.quote)} was not saved`, text: a.text });
    });
    drafts.loadEdits(id).filter((it) => !open || it.refused).forEach((it) => {
      out.push({ kind: 'edit', item: it, label: 'Your edit was not saved', text: it.text });
    });
    return out;
  }

  if (typeof module !== 'undefined') module.exports = { unsentTexts };
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { $, el } = RV;

  RV.renderUnsent = function () {
    const r = RV.state.review;
    const drafts = RV.state.drafts;
    const items = unsentTexts(drafts, r.id, { open: RV.isOpen(), orphan: !!RV.state.orphanEditor, sentNote: r.note });
    // Another tab can remove the stored draft: then nothing is waiting, and nothing should block.
    if (!items.some((it) => it.kind === 'editor')) RV.state.orphanEditor = false;
    $('#unsent').replaceChildren(...items.map((it) => {
      const ta = el('textarea', { rows: '3', readonly: true, 'aria-label': it.label });
      ta.value = it.text;
      return el('div', { class: 'banner warn unsent' },
        el('p', { text: it.label }), ta,
        RV.copyButton(() => it.text, { label: 'Copy', what: it.kind === 'note' ? 'note' : it.kind === 'edit' ? 'edit' : 'comment' }),
        el('button', {
          type: 'button', text: 'Discard', onclick: () => {
            if (it.kind === 'note') drafts.saveNote(r.id, { text: '', open: false });
            else if (it.kind === 'aside') drafts.dropAside(r.id, it.item);
            else if (it.kind === 'edit') RV.discardEdit(it.item);
            else { drafts.saveEditor(r.id, null); RV.state.orphanEditor = false; }
            RV.renderUnsent();
          },
        }));
    }));
  };
})();
