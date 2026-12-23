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

  const api = { blockNumber, buildAnchor, sectionRange, selectionSection, clip };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVAnchor = api;
})();
