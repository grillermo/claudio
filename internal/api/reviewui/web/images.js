'use strict';
// Images of the document: cards in a question, a button around every picture (a tap opens
// web/viewer.js and never picks the option), and the comments made on them. The buttons hold
// no text node: annotations and find count offsets in the body's textContent.
(function () {
  // The quote of a comment on an image: the reference as written, then the alt text.
  function imageQuote(ref, alt) {
    const name = 'Image ' + (ref || '(inline)');
    const words = String(alt || '').replace(/\s+/g, ' ').trim();
    return words ? name + ': ' + words : name;
  }

  // The comments made on a picture: its block and quote, and an empty range, so none of the
  // text is marked. A text selection has a length, or covers the whole block (-1).
  // here(a) decides between two copies of the same picture.
  function commentsOn(annotations, block, quote, here = () => true) {
    return annotations.filter((a) => a.start_block === block && a.end_block === block
      && a.start_offset >= 0 && a.start_offset === a.end_offset && a.quote === quote
      && here(a)).map((a) => a.id);
  }

  if (typeof module !== 'undefined' && module.exports) module.exports = { imageQuote, commentsOn };
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { el } = RV;

  let byBlock = new Map(); // block id -> its images, in document order

  RV.imagesOf = (block) => byBlock.get(block) || [];
  // Forgets the pictures of one block, or of all of them.
  RV.resetImages = (block) => { if (block) byBlock.delete(block); else byBlock = new Map(); };

  // The comment's picture. An edit moves a picture in its text, so the place only decides
  // between two copies of the same one.
  RV.imageOf = function (a) {
    const same = RV.imagesOf(a.start_block).filter((x) => x.quote === a.quote);
    return same.find((x) => x.pos === a.start_offset) || same[0] || null;
  };

  // UTF-16 offset of the image in the body's text, the units annotations count in.
  function textBefore(body, node) {
    const r = document.createRange();
    r.setStart(body, 0);
    r.setEndBefore(node);
    return r.toString().length;
  }

  // The option's words, or nothing for an image that is not in an option.
  const words = (opt) => (opt ? opt.querySelector('.q-label').textContent.replace(/\s+/g, ' ').trim() : '');

  // Called for each block body as it is rendered (web/doc.js), block index i.
  RV.wireImages = function (body, b, i) {
    if (b.kind === 'question' && body.querySelector('.q-label img, .q-label .img-missing')) {
      body.querySelector('.question').classList.add('has-images');
    }
    const list = [];
    for (const img of body.querySelectorAll('img')) {
      if (img.closest('a')) continue; // a linked picture stays a link
      // A card sizes its picture from these (review.css): the room is kept while it loads.
      const w = Number(img.getAttribute('width'));
      const h = Number(img.getAttribute('height'));
      if (w > 0 && h > 0) {
        img.style.setProperty('--iw', String(w));
        img.style.setProperty('--ih', String(h));
      }
      const alt = img.getAttribute('alt') || '';
      const opt = img.closest('.q-opt');
      const btn = el('button', {
        type: 'button', class: 'img-btn', 'aria-label': alt ? 'Enlarge image: ' + alt : 'Enlarge image',
        'data-block': b.id, 'data-n': String(list.length),
      });
      const item = {
        block: b.id, index: i, n: list.length, pos: textBefore(body, img),
        src: img.getAttribute('src'), alt, width: w, height: h,
        quote: imageQuote(img.getAttribute('data-ref'), alt),
        option: opt ? Number(opt.querySelector('input').value) : null,
      };
      item.caption = words(opt) || alt;
      btn.addEventListener('click', (e) => {
        e.preventDefault(); // inside a label, a click would otherwise pick the option
        if (RV.openViewer) RV.openViewer(item.block, item.n);
      });
      img.replaceWith(btn);
      btn.append(img);
      list.push(item);
    }
    if (list.length) byBlock.set(b.id, list);
  };

  // Outlines the pictures that have comments; data-aids lets the panel find them (web/panel.js).
  RV.markImages = function () {
    for (const btn of RV.$$('#doc .img-btn')) {
      const item = RV.imagesOf(btn.dataset.block)[Number(btn.dataset.n)];
      const ids = item ? commentsOn(RV.state.annotations, item.block, item.quote, (a) => RV.imageOf(a) === item) : [];
      btn.classList.toggle('img-commented', ids.length > 0);
      btn.dataset.aids = ids.join(' ');
    }
  };

  // Opens the comment box for a picture. False when another comment is still being written.
  RV.commentImage = function (item) {
    if (!RV.$('#composer').hidden) { RV.toast('Save or discard your comment first.'); return false; }
    const anchor = RV.makeAnchor(item.index, item.pos, item.index, item.pos);
    return RV.compose({ kind: 'comment', anchor: { ...anchor, quote: item.quote } }) !== false;
  };
})();
