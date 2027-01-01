'use strict';
// What the review page keeps in localStorage between visits, per review: the scroll position,
// the general note (text and whether it was open) and a comment being typed in the composer.
// Annotations themselves are saved on the server as they are made; this is only what is not.
// No DOM, so `node --test` runs it (see jstest/drafts.test.js).
//
// Keys (values are JSON with t = last write, ms since epoch):
//   rv:<id>:v<version>:scroll  {block, frac} or {y}   where the viewport's top was
//   rv:<id>:note               {text, open}           the note textarea
//   rv:<id>:editor             {kind, anchor, text, edit, caret, base, key}  the open composer
//   rv:<id>:aside              {items: [{text, quote, edit}]}  comments a newer composer displaced,
//                              and (edit: true) edits whose text changed elsewhere
//   rv:<id>:edits              {items: [{block, cell, html, was, text, refused}]}  text edited in
//                              place that the server does not have yet (web/edit.js)
// All of a review's keys go once this page decides it (clear). When it was decided or replaced
// elsewhere, the texts stay and web/unsent.js offers them back. prune() drops
// reviews untouched for 90 days or beyond the 50 most recently touched.
(function () {
  const PREFIX = 'rv:';
  const MAX_AGE = 90 * 24 * 3600 * 1000;
  const MAX_REVIEWS = 50;
  const LEGACY_NOTE = 'rv-note-'; // the note's key before this module: plain text

  const scrollKey = (id, version) => `${PREFIX}${id}:v${version}:scroll`;
  const noteKey = (id) => `${PREFIX}${id}:note`;
  const editorKey = (id) => `${PREFIX}${id}:editor`;
  const asideKey = (id) => `${PREFIX}${id}:aside`;
  const editsKey = (id) => `${PREFIX}${id}:edits`;

  const NONE = { length: 0, key: () => null, getItem: () => null, setItem() {}, removeItem() {} };

  function create(storage, now = Date.now) {
    storage = storage || NONE;
    // Private mode or a full quota: nothing is kept, the page still works.
    function read(key) {
      try {
        const raw = storage.getItem(key);
        return raw ? JSON.parse(raw) : null;
      } catch (e) { return null; }
    }
    function write(key, value) {
      try { storage.setItem(key, JSON.stringify({ ...value, t: now() })); } catch (e) { /* not kept */ }
    }
    function remove(key) {
      try { storage.removeItem(key); } catch (e) { /* ignore */ }
    }
    function keys() {
      const out = [];
      try {
        for (let i = 0; i < storage.length; i++) out.push(storage.key(i));
      } catch (e) { /* ignore */ }
      return out;
    }

    function loadAside(id) {
      const v = read(asideKey(id));
      return v && Array.isArray(v.items) ? v.items : [];
    }
    function saveAside(id, items) {
      if (items.length) write(asideKey(id), { items });
      else remove(asideKey(id));
    }

    return {
      loadAside,
      addAside(id, item) { saveAside(id, [...loadAside(id), item]); },
      // By content, not position: another tab may have changed the list since it was drawn.
      dropAside(id, { text, quote }) {
        const items = loadAside(id);
        const i = items.findIndex((a) => a.text === text && a.quote === quote);
        if (i >= 0) saveAside(id, items.filter((_, j) => j !== i));
      },

      saveEdits(id, items) {
        if (items.length) write(editsKey(id), { items });
        else remove(editsKey(id));
      },
      loadEdits(id) {
        const v = read(editsKey(id));
        return (v && Array.isArray(v.items) ? v.items : []).filter((it) => it && typeof it.block === 'string'
          && typeof it.html === 'string' && typeof it.was === 'string' && typeof it.text === 'string'
          && (it.cell == null || Number.isInteger(it.cell)));
      },

      saveScroll(id, version, anchor) {
        if (anchor) write(scrollKey(id, version), anchor);
        else remove(scrollKey(id, version)); // at the top: nothing to restore
      },
      loadScroll(id, version) {
        const v = read(scrollKey(id, version));
        if (!v) return null;
        if (typeof v.block === 'string' && Number.isFinite(v.frac)) return { block: v.block, frac: v.frac };
        if (Number.isFinite(v.y)) return { y: v.y };
        return null;
      },

      saveNote(id, { text, open }) {
        remove(LEGACY_NOTE + id);
        if (!text && !open) remove(noteKey(id));
        else write(noteKey(id), { text: text || '', open: !!open });
      },
      loadNote(id) {
        const v = read(noteKey(id));
        if (v) return { text: typeof v.text === 'string' ? v.text : '', open: !!v.open };
        let legacy = null;
        try { legacy = storage.getItem(LEGACY_NOTE + id); } catch (e) { /* ignore */ }
        return legacy ? { text: legacy, open: true } : null;
      },

      saveEditor(id, draft) {
        if (draft) write(editorKey(id), draft);
        else remove(editorKey(id));
      },
      loadEditor(id) {
        const v = read(editorKey(id));
        if (!v || !v.anchor || (v.kind !== 'comment' && v.kind !== 'deletion')) return null;
        return {
          kind: v.kind, anchor: v.anchor, text: typeof v.text === 'string' ? v.text : '',
          edit: v.edit == null ? null : v.edit,
          caret: Number.isFinite(v.caret) ? v.caret : null,
          base: v.base || null, // edit: the annotation's updated_at when the edit began
          key: v.key || null, // new comment: its client_key, the same on every retry
        };
      },

      // Everything kept for review id, every version's scroll included. keepAside: a decision
      // was sent, but the set-aside comments were not part of it.
      clear(id, { keepAside = false } = {}) {
        const mine = PREFIX + id + ':';
        for (const k of keys()) if (k && k.startsWith(mine) && !(keepAside && k === asideKey(id))) remove(k);
        remove(LEGACY_NOTE + id);
      },

      // Drops reviews whose newest entry is older than 90 days, then all but the 50 newest.
      prune() {
        const newest = new Map(); // id -> latest t
        for (const k of keys()) {
          const m = k && /^rv:(\d+):/.exec(k);
          if (!m) continue;
          const v = read(k);
          const t = v && Number.isFinite(v.t) ? v.t : 0;
          newest.set(m[1], Math.max(newest.get(m[1]) || 0, t));
        }
        const cutoff = now() - MAX_AGE;
        const ranked = [...newest].sort((a, b) => b[1] - a[1]);
        ranked.forEach(([id, t], i) => {
          if (t < cutoff || i >= MAX_REVIEWS) this.clear(id);
        });
      },
    };
  }

  // blocks: [{id, top, height}] in page coordinates, in document order. Returns where the top
  // of the viewport (y) sits as a block id plus a fraction of that block's height, which
  // survives a re-render or a font change; {y} above the first block; null at the very top.
  function scrollAnchor(blocks, y) {
    if (!(y > 0)) return null;
    if (!blocks.length || y < blocks[0].top) return { y: Math.round(y) };
    let b = blocks[0];
    for (const c of blocks) {
      if (c.top <= y) b = c; else break;
    }
    const frac = b.height > 0 ? Math.min(1, (y - b.top) / b.height) : 0;
    return { block: b.id, frac: Math.round(frac * 10000) / 10000 };
  }

  // The scroll y for a saved anchor, or null when its block is gone.
  function scrollTarget(anchor, blocks) {
    if (!anchor) return null;
    if (anchor.block == null) return Number.isFinite(anchor.y) ? anchor.y : null;
    const b = blocks.find((c) => c.id === anchor.block);
    return b ? Math.round(b.top + anchor.frac * b.height) : null;
  }

  // At most one call per `ms`, the last one always delivered.
  function throttle(fn, ms) {
    let last = -Infinity;
    let timer = 0;
    const run = () => { timer = 0; last = Date.now(); fn(); };
    const call = () => {
      if (timer) return;
      const wait = ms - (Date.now() - last);
      if (wait <= 0) run(); else timer = setTimeout(run, wait);
    };
    call.flush = () => { if (timer) { clearTimeout(timer); run(); } };
    return call;
  }

  const api = { create, scrollAnchor, scrollTarget, throttle, scrollKey, noteKey, editorKey, MAX_AGE, MAX_REVIEWS };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVDrafts = api;
})();
