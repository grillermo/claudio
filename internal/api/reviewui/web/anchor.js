'use strict';
// Pure helpers for the review page. No DOM, so `node --test` runs them (see jstest/).
(function () {
  const CTX = 32; // characters of context kept on each side of a quote (spec section 5, D5)

  function blockNumber(id) {
    const m = /^b(\d+)$/.exec(String(id));
    return m ? parseInt(m[1], 10) : -1;
  }

  // Cutting a window out of a string can split an emoji; drop the orphaned half.
  function dropBrokenPair(s, atStart) {
    if (!s) return s;
    if (atStart) {
      const c = s.charCodeAt(0);
      return c >= 0xdc00 && c <= 0xdfff ? s.slice(1) : s;
    }
    const c = s.charCodeAt(s.length - 1);
    return c >= 0xd800 && c <= 0xdbff ? s.slice(0, -1) : s;
  }

  // texts[i] is the text content of block i. Offsets are UTF-16 units; -1 means the whole block.
  function buildAnchor(texts, startBlock, startOffset, endBlock, endOffset) {
    const first = texts[startBlock];
    const last = texts[endBlock];
    const so = startOffset < 0 ? 0 : startOffset;
    const eo = endOffset < 0 ? last.length : endOffset;
    let quote;
    if (startBlock === endBlock) {
      quote = first.slice(so, eo);
    } else {
      const parts = [first.slice(so)];
      for (let i = startBlock + 1; i < endBlock; i++) parts.push(texts[i]);
      parts.push(last.slice(0, eo));
      quote = parts.join('\n');
    }
    return {
      quote,
      prefix: dropBrokenPair(first.slice(Math.max(0, so - CTX), so), true),
      suffix: dropBrokenPair(last.slice(eo, eo + CTX), false),
    };
  }

  // How many characters a and b share at their end (dir -1) or their start (dir 1).
  function shared(a, b, dir) {
    const n = Math.min(a.length, b.length);
    let k = 0;
    while (k < n && (dir > 0 ? a[k] === b[k] : a[a.length - 1 - k] === b[b.length - 1 - k])) k++;
    return k;
  }

  // Where annotation a's quote is now, as { si, so, ei, eo }, or null when the text was edited
  // and it is gone. First where it was made, if its surroundings are the same too; else in the
  // same blocks, at the place whose surroundings fit the saved words best. A short quote must
  // have some of those words next to it, or a comment on one "the" would move to another; the
  // place where it was made needs none.
  function locate(texts, a) {
    const si = blockNumber(a.start_block);
    const ei = blockNumber(a.end_block);
    if (si < 0 || ei < si || ei >= texts.length) return null;
    const len = texts[ei].length;
    const so = a.start_offset < 0 ? 0 : a.start_offset;
    const eo = a.end_offset < 0 ? len : a.end_offset;
    const prefix = a.prefix || '';
    const suffix = a.suffix || '';
    // In place with the same words around it: no need to search. With only the quote there,
    // another copy may have moved onto the old offsets.
    if (so <= texts[si].length && eo <= len) {
      const now = buildAnchor(texts, si, so, ei, eo);
      if (now.quote === a.quote && (!a.quote || (now.prefix === prefix && now.suffix === suffix))) return { si, so, ei, eo };
    }
    if (!a.quote) return null;
    const all = texts.slice(si, ei + 1).join('\n'); // so is also a position in this
    const need = a.quote.length >= CTX ? 0 : Math.min(8, prefix.length + suffix.length);
    let best = -1;
    let bestScore = -1;
    for (let at = all.indexOf(a.quote); at >= 0; at = all.indexOf(a.quote, at + 1)) {
      const end = at + a.quote.length;
      const score = shared(all.slice(Math.max(0, at - CTX), at), prefix, -1) + shared(all.slice(end, end + CTX), suffix, 1);
      const nearer = score === bestScore && Math.abs(at - so) < Math.abs(best - so);
      if ((score >= need || at === so) && (score > bestScore || nearer)) { best = at; bestScore = score; }
    }
    if (best < 0) return null;
    const place = (pos) => {
      let i = si;
      while (i < ei && pos > texts[i].length) { pos -= texts[i].length + 1; i++; }
      return [i, pos];
    };
    const [s, sOff] = place(best);
    const [e, eOff] = place(best + a.quote.length);
    return { si: s, so: sOff, ei: e, eo: eOff };
  }

  // The blocks of the section headed by blocks[i]: [first, last] indexes, or null if it is not a heading.
  function sectionRange(blocks, i) {
    const h = blocks[i];
    if (!h || h.kind !== 'heading') return null;
    let end = i;
    for (let k = i + 1; k < blocks.length; k++) {
      if (blocks[k].kind === 'heading' && blocks[k].level <= h.level) break;
      end = k;
    }
    return [i, end];
  }

  // The section a selection from block si to block ei can delete as a whole: the heading's
  // section when the selection stays inside one heading block, else null.
  function selectionSection(blocks, si, ei) {
    return si === ei ? sectionRange(blocks, si) : null;
  }

  // One line of at most n characters, for the drawer and the composer.
  function clip(s, n) {
    const one = String(s).replace(/\s+/g, ' ').trim();
    return one.length > n ? one.slice(0, n) + '…' : one;
  }

  const api = { blockNumber, buildAnchor, locate, sectionRange, selectionSection, clip };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVAnchor = api;
})();
