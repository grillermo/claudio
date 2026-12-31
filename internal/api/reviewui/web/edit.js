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

  const sameKept = (a, b) => keyOf(a.block, a.cell) === keyOf(b.block, b.cell) && a.html === b.html;

  // The server saved `sent`: what of its block started from the same version (the edit
  // annotation's updated_at, or null) now starts from ours. Anything older stays and goes stale.
  function rebase(held, sent, annotation) {
    const next = annotation ? annotation.updated_at : null;
    for (const x of held) if (x && x.block === sent.block && x.base === sent.base) x.base = next;
  }

  // What to store: the items this tab holds, and those another tab stored. written is what this
  // tab stored before: gone from items, it was saved or dropped here.
  const mergeKept = (stored, written, items) => [
    ...stored.filter((x) => !written.some((w) => sameKept(w, x))
      && !items.some((it) => keyOf(it.block, it.cell) === keyOf(x.block, x.cell))),
    ...items,
  ];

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
  //   { block, cell, html, was, text, base }
  // cell: the cell's number, or null; html: what to send; was: the server's HTML when the edit
  // began, or the last one of ours it saved; base: the version it started from (see rebase); text: the plain words, for the "not saved" box.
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
            if (now) { ok = false; lost++; } // a dropped text was not to be saved anyway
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

  if (typeof module !== 'undefined' && module.exports) module.exports = { createSaves, keptFate, keyOf, mergeKept, sameKept, rebase };
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { $ } = RV;

  const FIXED = '.copy-btn, .img-btn, img, .code-box, table'; // not editable inside a text
  const BLOCKS = 'P, DIV, UL, OL, PRE, TABLE, BLOCKQUOTE, H1, H2, H3, H4, H5, H6';
  const later = new Set();  // blocks to draw again once no edit is open in them
  let active = null;        // the open edit
  let refreshLater = false; // RV.refresh was asked for while an edit was open
  let press = null;         // the finger or mouse button that is down, or whose click is still to come
  const reverting = new Set(); // unsent texts held back while their block is reverted

  const indexOf = (block) => RV.state.blocks.findIndex((b) => b.id === block);
  const bodyOf = (block) => { const b = $(`#doc .blk[data-block="${block}"]`); return b && b.firstElementChild; };
  const cellsOf = (body) => Array.from(body.querySelectorAll('th, td'));

  // The edit annotation of a block, as the page knows it, and its version.
  const editOf = (block) => RV.state.annotations.find((a) => a.kind === 'edit' && a.start_block === block) || null;
  const stamp = (block) => { const a = editOf(block); return a ? a.updated_at : null; };

  RV.editing = () => !!active;
  // The page may not redraw or poll: an edit is open or not saved yet (web/main.js).
  RV.editsPending = () => RV.isOpen() && (!!active || saves.pending());

  // --- the HTML of an element, without what this page added to it ---

  // Enter and Backspace leave bare text, <div>s or paragraphs inside paragraphs: make them
  // paragraphs next to each other.
  function flattenParagraphs(root) {
    const out = [];
    let cur = null;
    const flush = () => { if (cur && (cur.textContent.trim() || cur.querySelector('img'))) out.push(cur); cur = null; };
    const walk = (node) => {
      for (const kid of [...node.childNodes]) {
        const tag = kid.nodeType === 1 ? kid.tagName : '';
        if (tag === 'P' || tag === 'DIV') { flush(); walk(kid); flush(); continue; }
        if (tag && kid.matches(BLOCKS)) { flush(); out.push(kid); continue; }
        if (!cur) cur = document.createElement('p');
        cur.append(kid);
      }
    };
    walk(root);
    flush();
    root.replaceChildren(...out);
  }

  // body's HTML, or its cell's.
  function htmlOf(kind, body, cell) {
    const box = document.createElement('div');
    box.append((cell == null ? body : cellsOf(body)[cell]).cloneNode(true));
    for (const b of box.querySelectorAll('.copy-btn')) b.remove();
    for (const b of box.querySelectorAll('.img-btn')) b.replaceWith(...b.childNodes);
    for (const b of box.querySelectorAll('.code-box')) b.replaceWith(...b.childNodes);
    for (const m of box.querySelectorAll('mark.hl')) m.replaceWith(...m.childNodes);
    for (const e of box.querySelectorAll('*')) {
      for (const name of ['contenteditable', 'spellcheck', 'autocorrect', 'autocapitalize', 'style', 'target', 'rel', 'title']) e.removeAttribute(name);
      e.classList.remove('copy-inline', 'inline-code');
      if (!e.getAttribute('class')) e.removeAttribute('class');
    }
    box.normalize();
    if (cell != null) return box.innerHTML;
    const top = box.firstElementChild; // the .blk-body
    if (kind === 'paragraph') flattenParagraphs(top);
    return top.innerHTML.trim();
  }

  // web/doc.js draws block b with this HTML: the server's, or the text not saved yet.
  RV.editedHTML = function (b) {
    if (!RV.textEditable()) return b.html;
    const mine = saves.list().filter((it) => it.block === b.id);
    if (!mine.length) return b.html;
    const whole = mine.find((it) => it.cell == null);
    if (whole) return whole.html;
    const box = document.createElement('div');
    box.innerHTML = b.html;
    const cells = cellsOf(box);
    for (const it of mine) {
      const tpl = document.createElement('template');
      tpl.innerHTML = it.html;
      if (cells[it.cell] && tpl.content.firstElementChild) cells[it.cell].replaceChildren(...tpl.content.firstElementChild.childNodes);
    }
    return box.innerHTML;
  };

  // --- which element a tap edits ---

  // Not in a closed review, nor in that of a project revision, whose text is generated: the server
  // says so (`editable`). Not in the diff either.
  RV.textEditable = () => RV.isOpen() && !!RV.state.review.editable && !RV.state.diffOn;

  const canStart = () => RV.textEditable() && !(RV.deciding && RV.deciding())
    && $('#composer').hidden && !(RV.sheetOpen && RV.sheetOpen());

  // { block, kind, body, cell, host } for the element at a tapped node; null when it has no
  // editable text. host is what becomes editable.
  function spotAt(node) {
    const body = node && node.closest && node.closest('#doc .blk-body');
    if (!body) return null;
    const block = body.parentElement.dataset.block;
    const b = RV.state.blocks[indexOf(block)];
    if (!b) return null;
    const spot = { block, kind: b.kind, body, cell: null, host: null };
    switch (b.kind) {
      case 'heading': spot.host = body.querySelector('h1, h2, h3, h4, h5, h6'); break;
      case 'list': spot.host = body.querySelector('ul, ol'); break;
      case 'quote': spot.host = body.querySelector('blockquote'); break;
      case 'code': spot.host = body.querySelector('pre code') || body.querySelector('pre'); break;
      // The block's body, not one <p>: an edited paragraph can be two (Enter), sent together.
      case 'paragraph': spot.host = body.querySelector('p') && body.textContent.trim() ? body : null; break;
      case 'table': {
        spot.host = node.closest('th, td');
        spot.cell = spot.host ? cellsOf(body).indexOf(spot.host) : null;
        break;
      }
      default: // question, rule
    }
    return spot.host ? spot : null;
  }

  // Where the finger is. Read before anything on the page changes.
  function caretAt(x, y) {
    if (document.caretPositionFromPoint) {
      const pos = document.caretPositionFromPoint(x, y);
      if (!pos) return null;
      const r = document.createRange();
      r.setStart(pos.offsetNode, pos.offset);
      r.collapse(true);
      return r;
    }
    return document.caretRangeFromPoint ? document.caretRangeFromPoint(x, y) : null;
  }

  function placeCaret(host, range) {
    if (!range || !host.contains(range.startContainer)) {
      range = document.createRange();
      range.selectNodeContents(host);
      range.collapse(false);
    }
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }

  // --- an edit, from the tap to the tap outside ---

  function start(spot, range) {
    const prev = active;
    const { host, kind } = spot;
    const edit = active = { ...spot, done: false, before: htmlOf(spot.kind, spot.body, spot.cell), base: stamp(spot.block) };
    for (const e of host.querySelectorAll(FIXED)) e.contentEditable = 'false';
    try { host.contentEditable = kind === 'code' ? 'plaintext-only' : 'true'; } catch (e) { /* Firefox < 136 throws */ }
    if (!host.isContentEditable) host.contentEditable = 'true';
    host.spellcheck = false; // no red underlines: only the caret shows
    if (kind === 'code') { host.setAttribute('autocorrect', 'off'); host.setAttribute('autocapitalize', 'off'); }
    document.execCommand('defaultParagraphSeparator', false, 'p');
    edit.on = { blur: () => onBlur(edit), keydown: (e) => onKey(edit, e), beforeinput: (e) => onBeforeInput(e), paste: (e) => onPaste(edit, e), input: persist };
    for (const [type, fn] of Object.entries(edit.on)) host.addEventListener(type, fn);
    // Focus goes straight from the last element to this one, so the keyboard stays up.
    host.focus({ preventScroll: true });
    placeCaret(host, range);
    if (prev) finish(prev, true);
    revealCaret();
  }

  // The text here that the server does not have, or null when nothing was changed.
  function changeOf(edit) {
    let html = htmlOf(edit.kind, edit.body, edit.cell);
    if (html === edit.before) return null;
    // Browsers type a space next to formatting as &nbsp;. Keep only what the document had.
    if (!edit.before.includes('&nbsp;')) html = html.replaceAll('&nbsp;', ' ');
    const earlier = saves.get(edit.block, edit.cell);
    const sent = sentOf(earlier); // persist() stores the open edit without going through put
    return {
      block: edit.block, cell: edit.cell, html, was: earlier ? earlier.was : edit.before, text: plain(html),
      base: earlier ? earlier.base : edit.base, ...(sent != null && { sent }),
    };
  }

  // byBlur: a tap may be under way, so nothing is drawn again before its click.
  function finish(edit, save, byBlur = false) {
    if (edit.done) return;
    edit.done = true;
    if (active === edit) active = null;
    const change = save ? changeOf(edit) : null;
    const { host, body, block } = edit;
    for (const [type, fn] of Object.entries(edit.on)) host.removeEventListener(type, fn);
    for (const e of [host, ...host.querySelectorAll('[contenteditable]')]) e.removeAttribute('contenteditable');
    for (const name of ['spellcheck', 'autocorrect', 'autocapitalize']) host.removeAttribute(name);
    host.blur();
    const sel = window.getSelection();
    if (!active && sel.isCollapsed && host.contains(sel.anchorNode)) sel.removeAllRanges();
    if (change) {
      saves.put(change);
      RV.state.texts[indexOf(block)] = body.textContent; // new comments quote the new words
    } else {
      persist();
      if (!save) later.add(block); // Escape: draw the text as it was
    }
    if (byBlur) repaintAfterTap(); else repaint();
    flush();
  }

  function repaint() {
    if (refreshLater && !active) { refreshLater = false; later.clear(); RV.refresh(); }
    else for (const b of [...later]) redraw(b);
  }

  // A mouse blurs while its button is down; a finger after it lifted, with the click behind.
  function repaintAfterTap() {
    setTimeout(() => { if (press) repaintAfterTap(); else repaint(); }, press ? 30 : 0);
  }

  // Draws a block again, or later when an edit is open in it. Not while the finger or button is
  // down either: a save can answer by then, and replacing what is under it loses the click.
  function redraw(block) {
    if (press) { later.add(block); repaintAfterTap(); return; }
    if (active && active.block === block) { later.add(block); return; }
    later.delete(block);
    RV.redrawBlock(indexOf(block)); // web/doc.js
    RV.renderDrawer(); // which comments lost their text is only known now
  }

  RV.refreshAfterEdit = () => { refreshLater = true; };

  // Another app or tab: keep editing. The keyboard's own Done button lands here too: save.
  function onBlur(edit) {
    if (document.hidden || !document.hasFocus()) return;
    finish(edit, true, true);
  }

  const emptyItem = (li) => !!li && !li.textContent.trim() && !li.querySelector('img, input, ul, ol, table, pre');

  function onKey(edit, e) {
    if (e.isComposing) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation(); // main.js: Escape also closes the panel
      finish(edit, false);
    } else if (e.key === 'Enter' && (e.metaKey || e.ctrlKey || edit.kind === 'heading' || edit.kind === 'table')) {
      e.preventDefault();
      e.stopPropagation(); // main.js: Cmd+Enter sends the decision
      finish(edit, true);
    } else if (e.key === 'Enter' && edit.kind === 'code') {
      e.preventDefault();
      document.execCommand('insertText', false, '\n');
    } else if (e.key === 'Enter' && edit.kind === 'list') {
      // In an empty top-level bullet the browser would leave the list, which is all that is edited.
      const at = window.getSelection().anchorNode;
      const li = at && (at.nodeType === 1 ? at : at.parentElement).closest('li');
      if (emptyItem(li) && li.parentElement === edit.host) e.preventDefault();
    }
  }

  // Bold and italic are the only formatting an edit can add.
  function onBeforeInput(e) {
    if (/^format/.test(e.inputType) && e.inputType !== 'formatBold' && e.inputType !== 'formatItalic') e.preventDefault();
    if (e.inputType === 'insertFromDrop') e.preventDefault();
  }

  function onPaste(edit, e) {
    e.preventDefault();
    let text = e.clipboardData.getData('text/plain').replace(/\r\n?/g, '\n');
    if (edit.kind === 'heading' || edit.kind === 'table') text = text.replace(/\s+/g, ' ');
    document.execCommand('insertText', false, text);
  }

  // Scrolls only when the keyboard (or the footer) covers the caret.
  function revealCaret() {
    if (!active) return;
    const sel = window.getSelection();
    if (!sel.rangeCount) return;
    const rect = sel.getRangeAt(0).getClientRects()[0];
    if (!rect) return;
    const v = window.visualViewport;
    const bottom = Math.min(v ? v.offsetTop + v.height : window.innerHeight, $('#decide').getBoundingClientRect().top);
    if (rect.bottom > bottom - 8) window.scrollBy(0, rect.bottom - bottom + 24);
  }
  if (window.visualViewport) window.visualViewport.addEventListener('resize', revealCaret);

  // --- saving ---

  function adoptBlock(data, block) {
    RV.state.annotations = RV.state.annotations.filter((a) => a.kind !== 'edit' || a.start_block !== block);
    if (data.annotation) RV.state.annotations.push(data.annotation);
    if (data.block) RV.state.blocks[indexOf(block)] = data.block;
    redraw(block);
    RV.renderDrawer();
    RV.renderSummary();
  }

  const setAside = (item) => RV.state.drafts.addAside(RV.state.review.id, { text: item.text, quote: words(plain(item.was)), edit: true });

  // The words of some HTML, a line for each paragraph, bullet and cell.
  function plain(html) {
    const tpl = document.createElement('template');
    tpl.innerHTML = html;
    for (const e of tpl.content.querySelectorAll('p, li, br, td, th')) e.after('\n');
    return tpl.content.textContent.replace(/\n\s*\n/g, '\n').trim();
  }

  const saves = createSaves({
    send(it) {
      return RV.api('PUT', `/api/reviews/${RV.state.review.id}/edits/${it.block}`, {
        cell: it.cell, html: it.html, expected_updated_at: it.base ?? null, source: RV.state.source,
      });
    },
    saved(it, data) {
      reverting.delete(it); // on its way when Revert was pressed: the server has it
      // Saved over a held text, which must not be sent after it. Not when it is the one the held
      // text was typed on top of.
      for (const x of reverting) if (keyOf(x.block, x.cell) === keyOf(it.block, it.cell) && x.sent !== it.html) x.typedOver = true;
      rebase([...saves.list(), ...reverting, active], it, data.annotation);
      persist();
      adoptBlock(data, it.block);
      RV.renderUnsent(); // a text the server refused before is no longer to be listed
    },
    // dropped: reverted or discarded while on its way, so it is not set aside.
    stale(it, data, dropped) {
      const aside = [];
      // Text being typed in that block started from the old one too: it goes to the box as well.
      if (active && active.block === it.block) {
        const typed = changeOf(active);
        finish(active, false);
        if (typed) aside.push(typed);
        if (!dropped && (!typed || typed.cell !== it.cell)) aside.push(it);
      } else if (!dropped) aside.push(it);
      for (const x of aside) setAside(x);
      adoptBlock(data, it.block);
      RV.renderUnsent();
      if (aside.length) RV.toast('This text changed on another device. Yours is at the top of the page.');
    },
    failed(it, res) {
      RV.renderUnsent();
      RV.apiError(res, 'Could not save the edit.');
    },
    changed: persist,
  });

  function flush() { if (RV.isOpen() && saves.list().length) saves.flush(); }

  // Everything the server does not have goes to the browser's storage, the open edit included,
  // also when the review closed under it: web/unsent.js offers it back then.
  let written = []; // what this tab last stored, or took over after a reload
  function persist() {
    const r = RV.state.review;
    if (!r) return;
    const items = saves.list();
    const typed = active && changeOf(active);
    const held = typed ? [...items.filter((it) => keyOf(it.block, it.cell) !== keyOf(typed.block, typed.cell)), typed] : items;
    const { drafts } = RV.state;
    drafts.saveEdits(r.id, mergeKept(drafts.loadEdits(r.id), written, held));
    written = held;
  }

  // A decision waits for this (web/panel.js). False: something was not saved, and a toast said so.
  RV.saveEdits = async function () {
    if (active) finish(active, true);
    return saves.flush({ all: true });
  };

  // Once, when the page has drawn the review: text typed before iOS reloaded the page.
  RV.restoreEdits = function () {
    const r = RV.state.review;
    if (!RV.textEditable()) return; // web/unsent.js offers it back
    const kept = RV.state.drafts.loadEdits(r.id);
    if (!kept.length) return;
    written = kept; // all of it is this tab's now
    const drawn = new Set();
    for (const it of kept) {
      const body = bodyOf(it.block);
      const there = body && (it.cell == null || cellsOf(body)[it.cell]);
      const b = there && RV.state.blocks[indexOf(it.block)];
      const html = there ? htmlOf(b.kind, body, it.cell) : null;
      const fate = keptFate(it, html);
      if (fate === 'lost') setAside(it);
      if (fate === 'restore') { it.base = stamp(it.block); drawn.add(it); } // the element is as it was
    }
    for (const it of drawn) saves.put(it);
    persist();
    for (const it of drawn) redraw(it.block);
    RV.renderUnsent();
    flush();
  };

  // The Discard button of an edit in the "not saved" box.
  // Only the text shown there: a newer one for the same element stays.
  RV.discardEdit = function (it) {
    const held = saves.get(it.block, it.cell);
    if (held && sameKept(held, it)) saves.drop(it.block, it.cell);
    const { drafts, review } = RV.state;
    drafts.saveEdits(review.id, drafts.loadEdits(review.id).filter((x) => !sameKept(x, it)));
    if (RV.isOpen()) redraw(it.block);
  };

  // The panel's Revert button. The original text comes with the review: DELETE answers nothing.
  RV.revertEdit = async function (a) {
    // Held back, not thrown away: the revert may fail.
    const held = saves.list().filter((it) => it.block === a.start_block);
    for (const it of held) { reverting.add(it); saves.drop(it.block, it.cell); }
    await saves.flush();
    redraw(a.start_block); // without the dropped text, also when the DELETE below fails
    const now = editOf(a.start_block);
    if (!now) { for (const it of held) reverting.delete(it); return; }
    const res = await RV.api('DELETE', `/api/reviews/${RV.state.review.id}/annotations/${now.id}`);
    const failed = !res.ok && res.status !== 404;
    const kept = held.filter((it) => reverting.delete(it)); // not those the server got meanwhile
    if (failed) { putBack(kept); RV.apiError(res, 'Could not revert the edit.'); return; }
    await RV.reload();
  };

  // The texts a failed Revert held back. Where something newer was typed meanwhile, without seeing
  // the held text, it goes to the "not saved" box instead.
  function putBack(items) {
    if (!items.length) return;
    for (const it of items) {
      const typedOver = it.typedOver || saves.get(it.block, it.cell)
        || (active && keyOf(active.block, active.cell) === keyOf(it.block, it.cell));
      if (typedOver) setAside(it);
      else saves.put(it);
    }
    redraw(items[0].block);
    RV.renderUnsent();
  }

  // --- taps ---
  // A click starts an edit: iOS shows the keyboard only inside one. pointerup ends it, because a
  // tap on empty space gives iOS no click and no blur.
  const TAP_PX = 10;
  const TAP_MS = 500;
  const CLICK_MS = 400; // how long a lifted finger's click is waited for
  const OWN = 'a, button, input, textarea, select, summary, label, img'; // taps that do something else
  let hadSelection = false; // the tap that clears a selection does not start an edit

  document.addEventListener('pointerdown', (e) => {
    press = e.isPrimary ? { x: e.clientX, y: e.clientY, t: e.timeStamp } : null;
    const sel = window.getSelection();
    hadSelection = !active && !!sel && !sel.isCollapsed;
  }, true);
  document.addEventListener('pointercancel', () => { press = null; }, true);
  document.addEventListener('pointerup', (e) => {
    const p = press;
    press = null;
    if (!p || Math.hypot(e.clientX - p.x, e.clientY - p.y) > TAP_PX || e.timeStamp - p.t > TAP_MS) return;
    // Nothing is drawn again before the click, which can be a task of its own. Empty space gives
    // iOS none, hence the timeout.
    const up = press = { ...p };
    setTimeout(() => { if (press === up) press = null; }, CLICK_MS);
    const t = e.target;
    if (!t.closest) return;
    if (active) {
      const own = t.closest(OWN);
      if (active.host.contains(t) && !(own && own.tagName === 'BUTTON')) return;
      if (!own && spotAt(t)) return; // the click moves the caret there
      finish(active, true, true);
    } else if (!t.closest('#unsent, #decide')) flush();
  }, true);

  document.addEventListener('click', () => { press = null; }, true);

  $('#doc').addEventListener('click', (e) => {
    const t = e.target;
    if (e.defaultPrevented || e.button || !t.closest) return;
    if (active && active.host.contains(t)) {
      if (t.closest('a')) e.preventDefault(); // the caret goes into the link's text
      return;
    }
    const sel = window.getSelection();
    const selected = hadSelection || (!active && !!sel && !sel.isCollapsed);
    const spot = !selected && canStart() && !t.closest(OWN) ? spotAt(t) : null;
    // Outside the text but on its element (a pre's padding): the edit goes on.
    if (active && spot && spot.host === active.host) return;
    if (spot) start(spot, caretAt(e.clientX, e.clientY));
    else if (active) finish(active, true);
  });
})();
