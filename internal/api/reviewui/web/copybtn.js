'use strict';
// Copy buttons: one on every code block and web link of the document, and on the texts around it
// (web/panel.js). In a closed review a tap on inline code copies it; in an open one it places the
// caret (web/edit.js). What is copied is decided in web/copy.js.
//
// Buttons inside a .blk-body hold an icon and no text node: annotations and find count offsets
// in the body's textContent (web/anchor.js), which must stay what the document says.
(function () {
  const RV = window.RV;
  const C = window.RVCopy;
  const { el } = RV;

  const NS = 'http://www.w3.org/2000/svg';
  const PATHS = { copy: 'M9 9h11v11H9zM5 15H4V4h11v1', done: 'M5 12l5 5L20 7' };
  function icon(name) {
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'ico ico-' + name);
    svg.setAttribute('aria-hidden', 'true');
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', PATHS[name]);
    svg.append(p);
    return svg;
  }

  // For a page on plain http: copies from a throwaway textarea. The selection is put back, so
  // text being annotated stays selected.
  function oldCopy(text) {
    const sel = window.getSelection();
    const kept = sel && sel.rangeCount ? sel.getRangeAt(0) : null;
    const focused = document.activeElement;
    const ta = el('textarea', { class: 'copy-src', readonly: true, 'aria-hidden': 'true', tabindex: '-1' });
    ta.value = text;
    document.body.append(ta);
    try {
      ta.focus({ preventScroll: true });
      ta.setSelectionRange(0, text.length); // select() alone does nothing on iOS
      return document.execCommand('copy');
    } finally {
      ta.remove();
      if (focused && focused.focus) focused.focus({ preventScroll: true });
      if (kept) { sel.removeAllRanges(); sel.addRange(kept); }
    }
  }

  RV.copy = async function (text) {
    const ok = await C.write(text, { clipboard: navigator.clipboard, fallback: oldCopy });
    RV.toast(ok ? 'Copied' : 'Could not copy. Select the text instead.');
    return ok;
  };

  // A copy button. getText runs at the tap. `label` shows as text; without one it is the icon
  // alone, and `what` ("code") names it.
  RV.copyButton = function (getText, { label = null, what = 'text', cls = '' } = {}) {
    let timer = 0;
    const b = el('button', {
      type: 'button', class: 'copy-btn ' + cls, title: 'Copy ' + what, 'aria-label': 'Copy ' + what,
    }, icon('copy'), icon('done'), label ? el('span', { text: label }) : null);
    b.addEventListener('mousedown', (e) => e.preventDefault()); // keep the selection
    b.addEventListener('click', async (e) => {
      e.preventDefault();
      e.stopPropagation(); // not the comment card or whatever is under it
      if (!await RV.copy(getText())) return;
      b.classList.add('copied');
      clearTimeout(timer);
      timer = setTimeout(() => b.classList.remove('copied'), 1500);
    });
    return b;
  };

  // Called for each block body as it is rendered (web/doc.js).
  RV.addCopyButtons = function (body) {
    for (const pre of body.querySelectorAll('pre')) {
      if (!C.blockText(pre.textContent).trim()) continue;
      const box = el('div', { class: 'code-box' });
      pre.replaceWith(box);
      box.append(pre, RV.copyButton(() => C.blockText(pre.textContent), { what: 'code', cls: 'copy-code' }));
    }
    for (const a of body.querySelectorAll('a[href]')) {
      const url = C.linkText(a.getAttribute('href'), a.textContent);
      if (url) a.after(RV.copyButton(() => url, { what: 'link', cls: 'copy-link' }));
    }
    // Not inside an option: tapping one picks it (web/questions.js).
    for (const code of body.querySelectorAll('code')) {
      if (code.closest('pre, a, .q-opt') || !code.textContent.trim()) continue;
      code.classList.add('inline-code');
      if (RV.textEditable && RV.textEditable()) continue;
      code.classList.add('copy-inline');
      code.title = 'Copy';
    }
  };

  // Inline code of a closed review: a plain tap copies it; the end of a selection does not.
  RV.$('#doc').addEventListener('click', (e) => {
    const code = e.target.closest && e.target.closest('code.copy-inline');
    const sel = window.getSelection();
    if (!code || (sel && !sel.isCollapsed)) return;
    RV.copy(code.textContent);
  });
})();
