'use strict';
// Editing the document's text in place: tap a paragraph, title, list, quote, table cell or code
// block, type, tap outside. Follows edit() in ~/c/blogllermo/assets/blogllermo.js, but shows
// nothing except the caret. The page sends the edited HTML; the server turns it into markdown
// (internal/review/edit.go), keeps it as an annotation of kind "edit" (one per block) and
// answers with the redrawn block.
//
// The first half has no DOM, so `node --test` runs it (jstest/edit.test.js): the save queue and
// what becomes of kept text after a reload. The second half is the page.
(function () {
  const keyOf = (block, cell) => (cell == null ? block : block + ':' + cell);
  const words = (s) => String(s || '').replace(/\s+/g, ' ').trim();

  // The texts not on the server yet, sent one at a time. An item is
  //   { block, cell, html, was, text }
  // cell: the cell's number, or null; html: what to send; was: the server's HTML when the edit
  // began; text: the plain words, for the "not saved" box.
  //   send(item)          resolves to RV.api's answer
  //   saved(item, data)   the server has it
  //   stale(item, data)   changed elsewhere: item (the newest text here) was not saved
  //   failed(item, res)   not saved; the item stays and is sent again by the next flush
  function createSaves({ send, saved, stale, failed, changed = () => {} }) {
    const items = new Map();
    let running = null;

    const next = (all, tried) => [...items.values()].find((x) => !(tried && tried.has(x)) && (all || !x.refused));

    // Only called with something to send, so it is still running when flush records it.
    async function run(all) {
      const tried = new Set();
      let ok = true;
      for (;;) {
        const it = next(all, tried);
        if (!it) break;
        tried.add(it);
        const key = keyOf(it.block, it.cell);
        const res = await send(it);
        const now = items.get(key); // newer when the element was edited again meanwhile
        if (res.ok) {
          if (now === it) items.delete(key);
          changed();
          saved(it, res.data);
        } else if (res.status === 409 && res.data && res.data.code === 'stale') {
          items.delete(key);
          ok = false;
          changed();
          stale(now || it, res.data);
        } else if (now === it) { // else the newer text is sent next
          // The server cannot use this text (422) or it is too long (413): sending it again
          // cannot help until it changes.
          it.refused = res.status === 422 || res.status === 413;
          ok = false;
          changed();
          failed(it, res);
          if (!it.refused) break; // offline, or the review closed: the others would fail too
        }
      }
      running = null; // before the caller hears about it: a flush from now on starts a new run
      return ok && (all ? items.size === 0 : true);
    }

    return {
      put(item) { items.set(keyOf(item.block, item.cell), item); changed(); },
      get: (block, cell) => items.get(keyOf(block, cell)) || null,
      drop(block, cell) { items.delete(keyOf(block, cell)); changed(); },
      list: () => [...items.values()],
      pending: () => items.size > 0 || !!running,
      // Sends what is waiting. Resolves to whether all of it was saved. all: also what the
      // server refused before (a decision asks once more).
      async flush({ all = false } = {}) {
        if (running) {
          const ok = await running;
          if (!all || !items.size) return ok;
        }
        if (!running) {
          if (!next(all)) return !all || items.size === 0;
          running = run(all);
        }
        return running;
      },
    };
  }

  // A kept text after a reload, against the element's HTML now (null: the element is gone).
  // 'saved': the reply was lost, the server has it. 'restore': put it back and send it.
  // 'lost': the element changed meanwhile, so it is only offered to copy.
  function keptFate(item, html, text) {
    if (html == null) return 'lost';
    if (html === item.html) return 'saved';
    if (html === item.was) return 'restore';
    return words(text) === words(item.text) ? 'saved' : 'lost';
  }

  if (typeof module !== 'undefined' && module.exports) module.exports = { createSaves, keptFate, keyOf };
})();
