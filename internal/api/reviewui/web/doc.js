'use strict';
// State, the API helper, document rendering and highlights.
(function () {
  const RV = (window.RV = {
    anchor: window.RVAnchor,
    state: {
      review: null, blocks: [], texts: [], annotations: [], lost: new Set(), answers: [], diff: [], diffOn: false, ios: false, source: 'web',
      // localStorage can throw (private mode, blocked storage): then nothing is kept.
      drafts: window.RVDrafts.create((() => { try { return window.localStorage; } catch (e) { return null; } })()),
    },
  });

  RV.$ = (sel, root = document) => root.querySelector(sel);
  RV.$$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  // el('div', { class: 'x', onclick: fn, text: 'hi' }, child, 'text', ...). Strings become text nodes.
  RV.el = function (tag, attrs, ...kids) {
    const e = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === false || v == null) continue;
      if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
      else if (k === 'text') e.textContent = v;
      else e.setAttribute(k, v === true ? '' : v);
    }
    for (const kid of kids.flat()) if (kid != null && kid !== false) e.append(kid);
    return e;
  };

  // Every non-GET carries Content-Type: application/json (the server's CSRF rule, spec section 12).
  const API_TIMEOUT_MS = 60000; // every call is a small JSON request
  RV.api = async function (method, path, body) {
    const init = { method, credentials: 'same-origin', headers: {} };
    if (method !== 'GET') init.headers['Content-Type'] = 'application/json';
    if (body !== undefined) init.body = JSON.stringify(body);
    // A stalled request must not keep the composer locked.
    if (typeof AbortSignal !== 'undefined' && AbortSignal.timeout) init.signal = AbortSignal.timeout(API_TIMEOUT_MS);
    const failed = { ok: false, status: 0, data: { error: 'Network error' } };
    let res;
    let raw;
    try {
      res = await fetch(path, init);
      raw = await res.text(); // a body can be cut off after the status line
    } catch (e) {
      return failed;
    }
    let data = null;
    if (raw) {
      try { data = JSON.parse(raw); } catch (e) { data = null; }
    }
    // A success other than 204 carries JSON. Anything else (a login page) is not the server's.
    if (res.ok && res.status !== 204 && data === null) return failed;
    return { ok: res.ok, status: res.status, data };
  };

  RV.apiError = function (res, fallback) {
    if (res.status === 409) {
      RV.toast('This review is no longer open.');
      if (RV.reload) RV.reload();
    } else {
      RV.toast((res.data && res.data.error) || fallback);
    }
  };

  let toastTimer = 0;
  // With the keyboard up, iOS pans the page: the top of what is on screen (where review.css puts
  // the toast then) is this far below the top that `position: fixed` counts from.
  const viewport = window.visualViewport;
  function placeToast() {
    if (viewport) RV.$('#toast').style.setProperty('--view-top', viewport.offsetTop + 'px');
  }
  if (viewport) {
    viewport.addEventListener('scroll', placeToast);
    viewport.addEventListener('resize', placeToast);
  }

  RV.toast = function (msg) {
    const t = RV.$('#toast');
    t.textContent = msg;
    placeToast();
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.hidden = true; }, 3500);
  };

  RV.isOpen = () => !!RV.state.review && RV.state.review.status === 'open';

  RV.renderDoc = function () {
    const doc = RV.$('#doc');
    doc.replaceChildren();
    RV.state.texts = [];
    RV.resetImages();
    RV.state.blocks.forEach((b, i) => {
      doc.append(RV.el('div', { class: 'blk blk-' + b.kind, 'data-block': b.id, 'data-index': String(i) }, blockBody(b, i)));
    });
    RV.applyHighlights();
  };

  // The element holding block i's text; sets the text its annotations count in.
  function blockBody(b, i) {
    const body = RV.el('div', { class: 'blk-body' });
    // goldmark output with raw HTML disabled (internal/review/render.go), or that same HTML as
    // edited on this page and not saved yet (web/edit.js)
    body.innerHTML = RV.editedHTML ? RV.editedHTML(b) : b.html;
    for (const a of body.querySelectorAll('a[href]')) {
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
    }
    RV.wireQuestion(body, b); // web/questions.js: adds no text either
    RV.addCopyButtons(body); // web/copybtn.js: adds no text, so the offsets below hold
    RV.wireImages(body, b, i); // web/images.js: adds no text either
    RV.state.texts[i] = body.textContent;
    return body;
  }

  // Draws one block again in its place, after an edit (web/edit.js). The rest does not move.
  RV.redrawBlock = function (i) {
    const blk = RV.$$('#doc .blk')[i];
    if (!blk) return; // the diff is showing
    RV.resetImages(blk.dataset.block);
    blk.replaceChildren(blockBody(RV.state.blocks[i], i));
    RV.applyHighlights();
    if (RV.syncViewer) RV.syncViewer(); // web/viewer.js: its picture may be gone
    if (RV.find) RV.find.refresh();
  };

  // Wrap [s, e) of body's text in <mark>. Text offsets do not change, so marks can overlap safely.
  function wrapRange(body, s, e, cls, aid) {
    if (s >= e) return;
    const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
    const nodes = [];
    let pos = 0;
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      nodes.push({ n, from: pos, to: pos + n.nodeValue.length });
      pos += n.nodeValue.length;
    }
    for (const { n, from, to } of nodes) {
      const a = Math.max(s, from);
      const b = Math.min(e, to);
      if (a >= b) continue;
      let target = n;
      if (a > from) target = target.splitText(a - from);
      if (b < to) target.splitText(b - a);
      const mark = document.createElement('mark');
      mark.className = cls;
      mark.dataset.aid = String(aid);
      target.parentNode.insertBefore(mark, target);
      mark.appendChild(target);
    }
  }

  // Draws every highlight again, where its quote is now. The element being edited is left alone:
  // changing its text nodes would move the caret. It gets its highlights when the edit ends.
  RV.applyHighlights = function () {
    const { annotations, texts } = RV.state;
    const bodies = RV.$$('#doc .blk-body');
    const open = bodies.map((b) => b.isContentEditable || !!b.querySelector('[contenteditable]'));
    bodies.forEach((body, i) => {
      if (open[i]) return;
      const marks = body.querySelectorAll('mark.hl');
      for (const m of marks) m.replaceWith(...m.childNodes);
      if (marks.length) body.normalize();
    });
    const lost = new Set(); // annotations whose text is gone (web/panel.js says so)
    for (const a of annotations) {
      if (a.kind === 'edit') continue; // an edit leaves no mark
      if (a.start_offset >= 0 && a.start_offset === a.end_offset) { // on a picture (web/images.js)
        if (!RV.imageOf(a)) lost.add(a.id);
        continue;
      }
      const at = RV.anchor.locate(texts, a);
      if (!at) { lost.add(a.id); continue; }
      const cls = 'hl ' + (a.kind === 'deletion' ? 'hl-del' : 'hl-comment');
      for (let i = at.si; i <= at.ei; i++) {
        if (!open[i]) wrapRange(bodies[i], i === at.si ? at.so : 0, i === at.ei ? at.eo : texts[i].length, cls, a.id);
      }
    }
    RV.state.lost = lost;
    RV.markImages(); // web/images.js
  };

  RV.refresh = function () {
    if (RV.editing && RV.editing()) { // redrawing would take the caret away: once the edit ends
      RV.refreshAfterEdit(); // web/edit.js
      RV.renderPanel();
      return;
    }
    if (RV.state.diffOn) RV.renderDiff();
    else RV.renderDoc();
    RV.renderPanel();
    if (RV.syncViewer) RV.syncViewer(); // web/viewer.js
    if (RV.renderUnsent) RV.renderUnsent();
    if (RV.find) RV.find.refresh(); // web/findbar.js: search the new text nodes again
  };
})();
