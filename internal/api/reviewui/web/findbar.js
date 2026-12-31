'use strict';
// The find bar: Cmd+F (Ctrl+F off Apple) or the header's search button opens a row pinned to
// the top of the viewport. Matching is web/find.js; this file draws it.
//
// Matches are painted with the CSS Custom Highlight API (CSS.highlights, ::highlight rules in
// review.css): Range objects over the existing text nodes, so the document DOM is never
// touched and the annotation marks and text offsets of anchor.js stay as they are. Where the
// API is missing, the count and the scroll to each match still work, without paint.
(function () {
  const RV = window.RV;
  const F = window.RVFind;
  const { el, $ } = RV;
  const apple = /Mac|iPhone|iPad|iPod/.test(navigator.platform || navigator.userAgent || '');
  const paints = typeof CSS !== 'undefined' && CSS.highlights && typeof Highlight === 'function';
  const allHl = paints ? new Highlight() : null;
  const curHl = paints ? new Highlight() : null;
  if (paints) {
    curHl.priority = 1; // drawn over the other matches
    CSS.highlights.set('rv-find', allHl);
    CSS.highlights.set('rv-find-current', curHl);
  }

  let open = false;
  let query = '';
  let ranges = [];      // one Range per match, same order as matches
  let matches = [];
  let index = -1;
  let from = { unit: 0, offset: 0 }; // where the next search starts: the current match, or the screen

  // --- icons: inline SVG built with DOM calls, styled by .ico in review.css (no inline style) ---
  const NS = 'http://www.w3.org/2000/svg';
  const PATHS = {
    up: 'M6 15l6-6 6 6',
    down: 'M6 9l6 6 6-6',
    close: 'M6 6l12 12M18 6L6 18',
    search: 'M10.5 4a6.5 6.5 0 1 0 0 13a6.5 6.5 0 1 0 0-13M15.5 15.5L20 20',
  };
  function icon(name) {
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'ico');
    svg.setAttribute('aria-hidden', 'true');
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', PATHS[name]);
    svg.append(p);
    return svg;
  }

  const input = el('input', {
    type: 'text', class: 'find-input', placeholder: 'Find in document', 'aria-label': 'Find in document',
    autocomplete: 'off', autocapitalize: 'off', autocorrect: 'off', spellcheck: 'false', enterkeyhint: 'search',
  });
  const count = el('span', { class: 'find-count', 'aria-live': 'polite' });
  const btn = (name, label, onclick) => {
    const b = el('button', { type: 'button', class: 'find-btn find-' + name, title: label, 'aria-label': label, onclick }, icon(name));
    b.addEventListener('mousedown', (e) => e.preventDefault()); // keep focus (and the keyboard) in the input
    return b;
  };
  const prevBtn = btn('up', 'Previous match', () => go(-1));
  const nextBtn = btn('down', 'Next match', () => go(1));
  const bar = el('div', { id: 'find', role: 'search', hidden: true },
    el('div', { class: 'find-row' }, input, count, prevBtn, nextBtn, btn('close', 'Close find', () => RV.closeFind())));
  document.body.append(bar);

  // What can be searched: the document's blocks, or the lines of the diff view.
  const units = () => RV.$$(RV.state.diffOn ? '#doc .dl' : '#doc .blk-body');

  // Ranges for the matches in one unit (sorted, not overlapping), over its text nodes as they
  // are, marks included: the offsets are the unit's textContent offsets.
  function rangesIn(root, list) {
    const nodes = [];
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let pos = 0;
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      nodes.push({ n, from: pos, to: pos + n.nodeValue.length });
      pos += n.nodeValue.length;
    }
    let k = 0;
    return list.map((m) => {
      while (k < nodes.length - 1 && nodes[k].to <= m.start) k++;
      const r = document.createRange();
      r.setStart(nodes[k].n, m.start - nodes[k].from);
      let j = k;
      while (j < nodes.length - 1 && nodes[j].to < m.end) j++;
      r.setEnd(nodes[j].n, m.end - nodes[j].from);
      return r;
    });
  }

  function paint() {
    count.textContent = F.countText(index, matches.length, query);
    bar.classList.toggle('none', !!query && !matches.length);
    prevBtn.disabled = nextBtn.disabled = matches.length === 0;
    if (!paints) return;
    allHl.clear();
    curHl.clear();
    for (const r of ranges) allHl.add(r);
    if (index >= 0) curHl.add(ranges[index]);
  }

  function clearPaint() {
    ranges = [];
    matches = [];
    index = -1;
    if (paints) { allHl.clear(); curHl.clear(); }
  }

  // The part of the viewport the bar, the decision footer and the composer leave visible.
  function visibleBand() {
    const top = open ? bar.getBoundingClientRect().bottom : 0;
    let bottom = window.innerHeight;
    for (const sel of ['#decide', '#composer']) {
      const box = $(sel);
      if (box && !box.hidden) bottom = Math.min(bottom, box.getBoundingClientRect().top);
    }
    return { top, bottom: Math.max(bottom, top + 40) };
  }

  // The first unit on screen: a new search starts there, like Safari's.
  function firstVisible() {
    const { top } = visibleBand();
    const us = units();
    const i = us.findIndex((u) => u.getBoundingClientRect().bottom > top);
    return { unit: i < 0 ? 0 : i, offset: 0 };
  }

  // Scroll the current match into view: centered when it is off-screen, untouched when it shows.
  // Code blocks and tables scroll sideways, so bring it in there first.
  function reveal() {
    const r = ranges[index];
    if (!r) return;
    let rect = r.getBoundingClientRect();
    const node = r.startContainer.nodeType === 1 ? r.startContainer : r.startContainer.parentElement;
    const box = node && node.closest('pre, table');
    if (box) {
      const b = box.getBoundingClientRect();
      if (rect.left < b.left || rect.right > b.right) {
        box.scrollLeft += rect.left - b.left - (box.clientWidth - rect.width) / 2;
        rect = r.getBoundingClientRect();
      }
    }
    const band = visibleBand();
    if (rect.top < band.top || rect.bottom > band.bottom) {
      window.scrollBy(0, rect.top - (band.top + band.bottom) / 2 + rect.height / 2);
    }
  }

  // Search again: after the query changes (reveal) or the document re-renders (keep the place).
  function run(revealIt) {
    if (!open || !query) { clearPaint(); paint(); return; }
    const us = units();
    matches = F.findAll(us.map((u) => u.textContent), query);
    ranges = [];
    let at = 0;
    while (at < matches.length) {
      let end = at;
      while (end < matches.length && matches[end].unit === matches[at].unit) end++;
      ranges.push(...rangesIn(us[matches[at].unit], matches.slice(at, end)));
      at = end;
    }
    index = F.startIndex(matches, from.unit, from.offset);
    if (index >= 0) from = { unit: matches[index].unit, offset: matches[index].start };
    paint();
    if (revealIt) reveal();
  }

  function go(dir) {
    if (!matches.length) return;
    index = F.step(index, matches.length, dir);
    from = { unit: matches[index].unit, offset: matches[index].start };
    paint();
    reveal();
  }

  RV.openFind = function () {
    if (!open) {
      open = true;
      bar.hidden = false;
      document.documentElement.classList.add('finding');
      from = firstVisible();
      run(true);
    }
    input.focus();
    input.select();
  };

  RV.closeFind = function () {
    if (!open) return;
    open = false;
    bar.hidden = true;
    document.documentElement.classList.remove('finding');
    clearPaint();
    const doc = $('#doc');
    if (doc) doc.focus({ preventScroll: true });
  };

  // Called by RV.refresh after the document or the diff is drawn again: the old ranges point
  // at text nodes that are gone.
  RV.find = { refresh: () => { if (open) run(false); } };

  // The header's search button (panel.js): the way in on a phone, where there is no Cmd+F.
  RV.findButton = () => el('button', {
    type: 'button', class: 'linkish find-open', title: apple ? 'Find (⌘F)' : 'Find (Ctrl+F)',
    'aria-label': 'Find in document', onclick: RV.openFind,
  }, icon('search'));

  input.addEventListener('input', () => {
    query = input.value;
    if (!query) from = firstVisible();
    run(true);
  });
  input.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.isComposing) return;
    e.preventDefault();
    go(e.shiftKey ? -1 : 1);
  });

  // Capture phase, so these run before main.js's shortcuts (Escape there closes the composer).
  document.addEventListener('keydown', (e) => {
    const mod = apple ? e.metaKey : e.ctrlKey;
    const key = (e.key || '').toLowerCase();
    if (mod && !e.altKey && key === 'f' && document.body.contains(bar)) {
      e.preventDefault();
      e.stopPropagation();
      RV.openFind();
      return;
    }
    if (mod && !e.altKey && key === 'g' && query && document.body.contains(bar)) {
      e.preventDefault();
      e.stopPropagation();
      if (!open) RV.openFind();
      go(e.shiftKey ? -1 : 1);
      return;
    }
    if (!open || e.key !== 'Escape') return;
    const t = e.target;
    const inMenu = t && t.closest && t.closest('[role="menu"]');
    // In the bar, Escape closes it. Elsewhere it does when nothing else is open to close first.
    if (bar.contains(t) || (!inMenu && $('#composer').hidden && !(RV.editing && RV.editing()))) {
      e.preventDefault();
      e.stopPropagation();
      RV.closeFind();
    }
  }, true);
})();
