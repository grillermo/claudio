'use strict';
// Pure helpers for the comments summary button in the decision footer and the comments panel
// (the drawer) it opens. No DOM, so `node --test` runs them (see jstest/comments.test.js).
(function () {
  function blockNumber(id) {
    const m = /^b(\d+)$/.exec(String(id));
    return m ? parseInt(m[1], 10) : -1;
  }

  // Annotations in document order: by start block, then start offset (-1, a whole block, first),
  // then id so equal anchors keep the order they were made in. Returns a new array.
  function ordered(annotations) {
    return (annotations || []).slice().sort((a, b) =>
      blockNumber(a.start_block) - blockNumber(b.start_block)
      || a.start_offset - b.start_offset
      || a.id - b.id);
  }

  // The footer's count: 'No comments yet', '1 comment', '3 comments'. Deletions count too:
  // the panel lists them with the comments.
  function countLabel(n) {
    if (!(n > 0)) return 'No comments yet';
    return n === 1 ? '1 comment' : n + ' comments';
  }

  // '1 edit', '3 edits', or '' for none.
  function editsLabel(n) {
    return n > 0 ? n + (n === 1 ? ' edit' : ' edits') : '';
  }

  // What an edit changed: { before, after }, the words that differ with a few around them.
  // quote and body are a block's markdown before and after; either result can be ''.
  function changedText(quote, body, around = 24) {
    const a = Array.from(quote || ''); // by character, so an emoji is never split
    const b = Array.from(body || '');
    const min = Math.min(a.length, b.length);
    let s = 0;
    while (s < min && a[s] === b[s]) s++;
    let e = 0;
    while (e < min - s && a[a.length - 1 - e] === b[b.length - 1 - e]) e++;
    const space = (c) => c === undefined || /\s/.test(c);
    while (s > 0 && !space(a[s - 1])) s--; // whole words
    while (e > 0 && !space(a[a.length - e])) e--;
    const from = Math.max(0, s - around);
    const keep = Math.max(0, e - around); // characters left out at the end
    const cut = (t) => (from > 0 ? '…' : '') + t.slice(from, t.length - keep).join('').trim() + (keep > 0 ? '…' : '');
    return { before: a.length ? cut(a) : '', after: b.length ? cut(b) : '' };
  }

  // One line of at most n characters (whitespace folded), ending in an ellipsis when cut.
  // Never splits an emoji's surrogate pair.
  function truncate(s, n) {
    const one = String(s == null ? '' : s).replace(/\s+/g, ' ').trim();
    if (one.length <= n) return one;
    let cut = one.slice(0, n);
    const c = cut.charCodeAt(cut.length - 1);
    if (c >= 0xd800 && c <= 0xdbff) cut = cut.slice(0, -1);
    return cut.replace(/\s+$/, '') + '…';
  }

  // The most recently made annotation: the highest id (the server hands them out in order).
  function latest(annotations) {
    let best = null;
    for (const a of annotations || []) if (!best || a.id > best.id) best = a;
    return best;
  }

  // The footer's second line: the latest annotation's quoted text, prefixed by its kind for a
  // deletion. '' when there are none.
  function preview(annotations, n = 80) {
    const a = latest(annotations);
    if (!a) return '';
    if (a.kind === 'edit') return a.body ? 'Edited “' + truncate(changedText(a.quote, a.body).after, n) + '”' : 'Deleted “' + truncate(a.quote, n) + '”';
    const quote = '“' + truncate(a.quote, n) + '”';
    return a.kind === 'deletion' ? 'Delete ' + quote : quote;
  }

  // '1 of 3 answered', or '' for a document without questions.
  function answeredLabel(q) {
    return q && q.total > 0 ? q.answered + ' of ' + q.total + ' answered' : '';
  }

  // Everything the summary button shows. questions: {total, answered}, when the document has any.
  function summary(annotations, note, questions) {
    const list = annotations || [];
    const edits = list.filter((a) => a.kind === 'edit').length;
    const comments = list.length - edits;
    const parts = [comments ? countLabel(comments) : '', editsLabel(edits), answeredLabel(questions)].filter(Boolean);
    return {
      count: list.length,
      label: parts.join(' · ') || countLabel(0),
      preview: preview(list),
      hasNote: !!(note && String(note).trim()),
    };
  }

  const api = { ordered, countLabel, editsLabel, changedText, truncate, latest, preview, answeredLabel, summary };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVComments = api;
})();
