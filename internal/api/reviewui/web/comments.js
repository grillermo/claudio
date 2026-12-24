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
    const answered = answeredLabel(questions);
    return {
      count: list.length,
      label: !answered ? countLabel(list.length)
        : list.length ? countLabel(list.length) + ' · ' + answered : answered,
      preview: preview(list),
      hasNote: !!(note && String(note).trim()),
    };
  }

  const api = { ordered, countLabel, truncate, latest, preview, answeredLabel, summary };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVComments = api;
})();
