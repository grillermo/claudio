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

  // What of an item's earlier texts may have reached the server: its own html once it left, else
  // what it carried over from the one it replaced.
  const sentOf = (prior) => prior && (prior.tried ? prior.html : prior.sent);

  // HTML as compared after a reload: the same thing as the browser and the server write it.
  // Formatting stays, and so does whitespace that can be seen; code keeps its own.
  const BLOCK_GAP = / ?(<\/?(?:p|ul|ol|li|table|thead|tbody|tr|td|th|blockquote|pre|h[1-6]|br)(?=[\s/>])[^>]*>) ?/g;
  function norm(html) {
    const s = String(html || '').replace(/&nbsp;|\u00a0/g, ' ')
      .replace(/<(\/?)b(?=[\s/>])/g, '<$1strong').replace(/<(\/?)i(?=[\s/>])/g, '<$1em');
    if (/<pre[\s>]/.test(s)) return s.replace(/\n+(?=<\/code>)/g, '').trim();
    return s.replace(/\s+/g, ' ').replace(BLOCK_GAP, '$1').trim();
  }

  // The texts not on the server yet, sent one at a time. An item is
  //   { block, cell, html, was, text }
  // cell: the cell's number, or null; html: what to send; was: the server's HTML when the edit
  // began, or the last one of ours it saved; text: the plain words, for the "not saved" box.
  // The queue adds tried (it left), sent (an earlier html that left) and refused.
  //   send(item)          resolves to RV.api's answer
  //   saved(item, data)   the server has it
  //   stale(item, data, dropped)   changed elsewhere: item (the newest text here) was not saved;
  //                                dropped: it was given up while on its way, so only redraw
  //   failed(item, res)   not saved; the item stays and is sent again by the next flush
  function createSaves({ send, saved, stale, failed, changed = () => {} }) {
    const items = new Map();
    let running = null;
    let lost = 0; // stale replies so far

    const next = (all, tried) => [...items.values()].find((x) => !(tried && tried.has(x)) && (all || !x.refused));

    // Only called with something to send, so it is still running when flush records it.
    async function run(all) {
      const tried = new Set();
      let ok = true;
      try {
        for (;;) {
          const it = next(all, tried);
          if (!it) break;
          tried.add(it);
          const key = keyOf(it.block, it.cell);
          it.tried = true;
          const res = await new Promise((r) => r(send(it))); // a throw becomes a rejection
          const now = items.get(key); // newer when the element was edited again meanwhile
          if (res.ok) {
            if (now === it) items.delete(key);
            else if (now) now.was = it.html; // the server has this one now
            changed();
            saved(it, res.data);
          } else if (res.status === 409 && res.data && res.data.code === 'stale') {
            items.delete(key);
            ok = false;
            lost++;
            changed();
            stale(now || it, res.data, !now);
          } else if (now === it) { // else the newer text is sent next
            // The server cannot use this text (422) or it is too long (413): sending it again
            // cannot help until it changes.
            it.refused = res.status === 422 || res.status === 413;
            ok = false;
            changed();
            failed(it, res);
            // Offline, or the review closed: the others would fail too.
            if (res.status === 0 || res.status === 409) break;
          }
        }
      } finally {
        running = null; // before the caller hears about it: a flush from now on starts a new run
      }
      return ok;
    }

    return {
      put(item) {
        const key = keyOf(item.block, item.cell);
        const sent = sentOf(items.get(key));
        if (sent != null) item.sent = sent;
        items.set(key, item);
        changed();
      },
      get: (block, cell) => items.get(keyOf(block, cell)) || null,
      drop(block, cell) { items.delete(keyOf(block, cell)); changed(); },
      list: () => [...items.values()],
      pending: () => items.size > 0 || !!running,
      // Sends what is waiting. Resolves to whether all of it was saved. all: also what the
      // server refused before (a decision asks once more); then false too when a text went
      // stale after this was called.
      async flush({ all = false } = {}) {
        if (!all) {
          if (running) return running;
          if (!next(false)) return true;
          running = run(false);
          return running;
        }
        const seen = lost;
        while (running) await running;
        if (items.size) {
          running = run(true);
          await running;
        }
        return lost === seen && items.size === 0;
      },
    };
  }

  // A kept text after a reload, against the element's HTML now (null: the element is gone).
  // 'saved': the reply was lost, the server has it. 'restore': put it back and send it.
  // 'lost': the element changed meanwhile, so it is only offered to copy.
  function keptFate(item, html) {
    if (html == null) return 'lost';
    if (html === item.html) return 'saved';
    const now = norm(html);
    // Before 'saved': an edit of whitespace alone looks like what it was made from.
    if (now === norm(item.was) || (item.sent != null && now === norm(item.sent))) return 'restore';
    return now === norm(item.html) ? 'saved' : 'lost';
  }

  if (typeof module !== 'undefined' && module.exports) module.exports = { createSaves, keptFate, keyOf };
})();
