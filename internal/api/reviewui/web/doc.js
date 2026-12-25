'use strict';
// State, the API helper, document rendering and highlights.
(function () {
  const RV = (window.RV = {
    anchor: window.RVAnchor,
    state: {
      review: null, blocks: [], texts: [], annotations: [], answers: [], diff: [], diffOn: false, ios: false, source: 'web',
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
      const body = RV.el('div', { class: 'blk-body' });
      body.innerHTML = b.html; // goldmark output with raw HTML disabled (internal/review/render.go)
      for (const a of body.querySelectorAll('a[href]')) {
        a.target = '_blank';
        a.rel = 'noopener noreferrer';
      }
      RV.wireQuestion(body, b); // web/questions.js: adds no text either
      RV.addCopyButtons(body); // web/copybtn.js: adds no text, so the offsets below hold
      RV.wireImages(body, b, i); // web/images.js: adds no text either
      const blk = RV.el('div', { class: 'blk blk-' + b.kind, 'data-block': b.id, 'data-index': String(i) }, body);
      doc.append(blk);
      RV.state.texts[i] = body.textContent;
    });
    RV.applyHighlights();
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

  RV.applyHighlights = function () {
    const { annotations, texts } = RV.state;
    const bodies = RV.$$('#doc .blk-body');
    for (const a of annotations) {
      const si = RV.anchor.blockNumber(a.start_block);
      const ei = RV.anchor.blockNumber(a.end_block);
      if (si < 0 || ei < si || ei >= bodies.length) continue;
      const cls = 'hl ' + (a.kind === 'deletion' ? 'hl-del' : 'hl-comment');
      for (let i = si; i <= ei; i++) {
        const len = texts[i].length;
        const s = i === si && a.start_offset >= 0 ? a.start_offset : 0;
        const e = i === ei && a.end_offset >= 0 ? a.end_offset : len;
        wrapRange(bodies[i], Math.min(s, len), Math.min(e, len), cls, a.id);
      }
    }
    RV.markImages(); // web/images.js
  };

  RV.refresh = function () {
    if (RV.state.diffOn) RV.renderDiff();
    else RV.renderDoc();
    RV.renderPanel();
    if (RV.syncViewer) RV.syncViewer(); // web/viewer.js
    if (RV.renderUnsent) RV.renderUnsent();
    if (RV.find) RV.find.refresh(); // web/findbar.js: search the new text nodes again
  };
})();
