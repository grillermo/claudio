'use strict';
// The full-screen view of one picture, over the page. In a question it moves between the
// question's pictures and picks the option on screen. It holds a block id and a number, never
// an element of the document, so a redraw underneath cannot leave it pointing at nothing.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;
  let at = null;    // { block, n } while open
  let ui = null;    // built on the first open
  let behind = [];  // what was made inert

  const button = (text, onclick, cls = '') => el('button', { type: 'button', class: cls ? 'btn ' + cls : 'btn', text, onclick });

  function build() {
    const img = el('img', { class: 'viewer-img' });
    const scroll = el('div', { class: 'viewer-scroll' }, img);
    // Between fit and actual size; at actual size the picture scrolls.
    img.addEventListener('click', () => scroll.classList.toggle('actual'));
    const u = {
      img, scroll,
      close: button('Close', close, 'viewer-close'),
      caption: el('p', { class: 'viewer-caption' }),
      prev: button('Previous', () => step(-1)),
      choose: button('Choose', choose, 'viewer-choose'),
      comment: button('Comment', comment),
      next: button('Next', () => step(1)),
    };
    u.box = el('div', { id: 'viewer', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Image', hidden: true },
      el('div', { class: 'viewer-top' }, u.close),
      el('div', { class: 'viewer-stage' }, scroll),
      u.caption,
      el('div', { class: 'viewer-actions' }, u.prev, u.choose, u.comment, u.next));
    document.body.append(u.box);
    return u;
  }

  const item = () => RV.imagesOf(at.block)[at.n];
  // Only a question's pictures are stepped through.
  const siblings = () => (RV.state.blocks.some((b) => b.id === at.block && b.kind === 'question') ? RV.imagesOf(at.block) : []);

  function draw() {
    const it = item();
    if (!it) { close(); return; } // the document changed under it
    if (ui.img.getAttribute('src') !== it.src) {
      ui.img.setAttribute('src', it.src);
      ui.scroll.classList.remove('actual');
    }
    ui.img.setAttribute('alt', it.alt);
    ui.caption.textContent = it.caption;
    const many = siblings().length > 1;
    ui.prev.hidden = ui.next.hidden = !many;
    ui.prev.disabled = at.n === 0;
    ui.next.disabled = at.n >= siblings().length - 1;
    const open = RV.isOpen();
    ui.comment.hidden = !open;
    ui.choose.hidden = !open || it.option == null;
    if (!ui.choose.hidden) {
      const chosen = RV.chosen(it.block, it.option);
      ui.choose.textContent = chosen ? 'Chosen' : 'Choose';
      ui.choose.setAttribute('aria-pressed', String(chosen));
    }
    if (document.activeElement && document.activeElement.disabled) ui.close.focus();
  }

  function step(d) {
    const n = at.n + d;
    if (n < 0 || n >= siblings().length) return;
    at = { block: at.block, n };
    draw();
  }

  function choose() {
    const it = item();
    RV.choose(it.block, it.option);
    draw();
  }

  function comment() {
    const it = item();
    // With a comment already being written or a decision in flight the viewer stays, and a toast says why.
    if ($('#composer').hidden && !RV.state.orphanEditor && !(RV.deciding && RV.deciding())) close();
    RV.commentImage(it);
  }

  function close() {
    if (!at) return;
    const from = $(`#doc .img-btn[data-block="${at.block}"][data-n="${at.n}"]`);
    at = null;
    ui.scroll.classList.remove('actual');
    ui.box.hidden = true;
    for (const e of behind) e.inert = false;
    behind = [];
    document.documentElement.classList.remove('viewing');
    if (from) from.focus({ preventScroll: true });
  }

  RV.viewing = () => !!at; // web/main.js does not redraw meanwhile

  RV.openViewer = function (block, n) {
    if (at || !RV.imagesOf(block)[n]) return;
    if (!ui) ui = build();
    at = { block, n };
    // Keeps focus and screen readers in the viewer; the toast stays readable.
    behind = Array.from(document.body.children).filter((e) => e !== ui.box && e.id !== 'toast' && !e.inert);
    for (const e of behind) e.inert = true;
    document.documentElement.classList.add('viewing');
    ui.box.hidden = false;
    draw();
    ui.close.focus();
  };

  // Called after the document is drawn again (web/doc.js, web/questions.js).
  RV.syncViewer = () => { if (at) draw(); };

  // Capture phase and loaded before web/findbar.js: while open, no other shortcut of the page
  // runs. Escape closes only the viewer, so a comment being written under it is kept.
  document.addEventListener('keydown', (e) => {
    if (!at) return;
    e.stopImmediatePropagation();
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === 'Escape') { e.preventDefault(); close(); return; }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { e.preventDefault(); step(e.key === 'ArrowLeft' ? -1 : 1); }
  }, true);
})();
