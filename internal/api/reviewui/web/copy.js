'use strict';
// Pure helpers behind the page's copy buttons (web/copybtn.js): what each one copies and how it
// reaches the clipboard. No DOM, so `node --test` runs them (see jstest/copy.test.js).
(function () {
  // A code block's content from its <pre>'s textContent: goldmark ends it with one line break
  // that is not part of what the author would paste.
  function blockText(text) {
    return String(text).replace(/\n$/, '');
  }

  // The URL a link's copy button copies: the link's own text when that is the same URL as
  // written (goldmark percent-encodes the href), else the href. '' for links that lead
  // nowhere outside the page.
  function linkText(href, text) {
    if (!/^(https?:\/\/|mailto:)./i.test(href || '')) return '';
    const shown = String(text || '').trim();
    try {
      if (/^https?:\/\/\S+$/i.test(shown) && new URL(shown).href === new URL(href).href) return shown;
    } catch (e) { /* not a URL */ }
    return href;
  }

  function annotationText(a) {
    return a.body || a.quote || '';
  }

  // Puts text on the clipboard; resolves to whether it worked. clipboard is navigator.clipboard,
  // missing on a plain http address; fallback(text) is then called before any await, because
  // execCommand only works inside the tap.
  async function write(text, { clipboard, fallback }) {
    if (clipboard) {
      try {
        await clipboard.writeText(text);
        return true;
      } catch (e) { /* refused: try the old way */ }
    }
    try { return !!fallback(text); } catch (e) { return false; }
  }

  const api = { blockText, linkText, annotationText, write };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVCopy = api;
})();
