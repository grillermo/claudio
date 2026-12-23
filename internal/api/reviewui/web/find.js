'use strict';
// Find in page, the part without a DOM (the bar itself is web/findbar.js), so `node --test` runs
// it (jstest/find.test.js). Like Safari's find: a literal substring, case-insensitive, with any
// run of whitespace matching any other (a soft line break in a paragraph reads as a space).
// Matches never overlap: "aa" in "aaaa" is two matches, as browsers count them.
(function () {
  const WS = /\s/;

  // text folded for matching: lower case where that keeps the length, every whitespace run as
  // one space. at[i] is the UTF-16 offset in text of folded unit i, so a match maps back exactly.
  function fold(text) {
    let s = '';
    const at = [];
    let i = 0;
    let inSpace = false;
    for (const ch of String(text)) {
      if (WS.test(ch)) {
        if (!inSpace) { s += ' '; at.push(i); }
        inSpace = true;
      } else {
        inSpace = false;
        const lower = ch.toLowerCase();
        const c = lower.length === ch.length ? lower : ch; // 'İ' lowers to two units: keep it
        s += c;
        for (let k = 0; k < c.length; k++) at.push(i + k);
      }
      i += ch.length;
    }
    return { s, at };
  }

  // Every match of query in texts (one string per block): [{unit, start, end}] in document order,
  // offsets in UTF-16 units of texts[unit] (the units of anchor.js). An empty query finds nothing.
  function findAll(texts, query) {
    const q = fold(query).s;
    const out = [];
    if (!q) return out;
    texts.forEach((text, unit) => {
      const f = fold(text);
      for (let p = f.s.indexOf(q); p >= 0; p = f.s.indexOf(q, p + q.length)) {
        out.push({ unit, start: f.at[p], end: f.at[p + q.length - 1] + 1 });
      }
    });
    return out;
  }

  // The next (dir 1) or previous (dir -1) index among count matches, wrapping around. From -1
  // (no current match) it goes to the first or the last one. -1 when there are none.
  function step(index, count, dir) {
    if (!count) return -1;
    if (index < 0 || index >= count) return dir < 0 ? count - 1 : 0;
    return (index + (dir < 0 ? -1 : 1) + count) % count;
  }

  // The first match at or after (unit, offset), wrapping to the first one: where a new search
  // starts, so it begins at what is on screen or at the match the previous query was on.
  function startIndex(matches, unit, offset = 0) {
    if (!matches.length) return -1;
    const i = matches.findIndex((m) => m.unit > unit || (m.unit === unit && m.start >= offset));
    return i < 0 ? 0 : i;
  }

  // The bar's count: nothing while the query is empty, then 'No results' or '3 of 12'.
  function countText(index, count, query) {
    if (!query) return '';
    if (!count) return 'No results';
    return (index + 1) + ' of ' + count;
  }

  const api = { fold, findAll, step, startIndex, countText };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVFind = api;
})();
