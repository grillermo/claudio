'use strict';
// web/images.js: the buttons around the document's pictures, and the comments made on them.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.join(__dirname, '../web/images.js'), 'utf8');
const { imageQuote } = require('../web/images.js');

// A rendered <img>. opt is the option holding it ({ value, text }), linked one inside a link.
function img(attrs, { opt = null, linked = false, before = '' } = {}) {
  const option = opt && {
    querySelector: (sel) => (sel === 'input' ? { value: String(opt.value) } : { textContent: opt.text }),
  };
  const node = {
    attrs, before, vars: {}, button: null,
    style: { setProperty: (k, v) => { node.vars[k] = v; } },
    getAttribute: (k) => attrs[k] ?? null,
    closest: (sel) => (sel === 'a' ? (linked ? {} : null) : option),
    replaceWith: (btn) => { node.button = btn; },
  };
  return node;
}

function page({ withViewer = true } = {}) {
  const opened = [];
  const RV = {
    el: (tag, attrs) => {
      const on = {};
      return { tag, attrs, on, kids: [], append(k) { this.kids.push(k); }, addEventListener: (k, f) => { on[k] = f; } };
    },
  };
  if (withViewer) RV.openViewer = (block, n) => opened.push([block, n]);
  const document = {
    createRange: () => {
      let text = '';
      return { setStart() {}, setEndBefore: (node) => { text = node.before; }, toString: () => text };
    },
  };
  vm.runInNewContext(src, { window: { RV }, document });
  const wire = (kind, imgs, { missing = false, id = 'b3' } = {}) => {
    const classes = [];
    const body = {
      querySelectorAll: () => imgs,
      querySelector: (sel) => {
        if (sel === '.question') return { classList: { add: (c) => classes.push(c) } };
        if (sel === '.q-label img, .q-label .img-missing') {
          return missing || imgs.some((i) => i.closest('.q-opt')) ? {} : null;
        }
        return null;
      },
    };
    RV.wireImages(body, { id, kind }, 3);
    return classes;
  };
  return { RV, opened, wire };
}

// Values made inside the vm context have that context's prototypes; compare them as plain data.
const plain = (v) => JSON.parse(JSON.stringify(v));

test('imageQuote names the reference and the alt text', () => {
  assert.equal(imageQuote('images/a.png', 'A: messages as\n chat bubbles'), 'Image images/a.png: A: messages as chat bubbles');
  assert.equal(imageQuote('images/a.png', ''), 'Image images/a.png');
  assert.equal(imageQuote(null, 'dot'), 'Image (inline): dot'); // a data: image has no reference
});

test('every picture becomes a button that opens the viewer and picks nothing', () => {
  const { RV, opened, wire } = page();
  const a = img({ src: '/api/review-images/aa', alt: 'A', 'data-ref': 'a.png', width: '780', height: '1688' },
    { opt: { value: 0, text: '  A. Bubbles\n  Same look.  ' }, before: 'Choose' });
  const linked = img({ src: 'x', alt: 'L' }, { linked: true });
  const inline = img({ src: 'data:image/png;base64,AAAA', alt: 'dot' });
  assert.deepEqual(wire('question', [a, linked, inline]), ['has-images']);

  assert.equal(linked.button, null, 'a linked picture stays a link');
  assert.equal(a.button.attrs.type, 'button');
  assert.equal(a.button.attrs['aria-label'], 'Enlarge image: A');
  assert.deepEqual(a.button.kids, [a]);
  assert.deepEqual(a.vars, { '--iw': '780', '--ih': '1688' });
  assert.deepEqual(inline.vars, {});
  let stopped = 0;
  a.button.on.click({ preventDefault: () => { stopped++; } });
  assert.equal(stopped, 1, 'the label must not get the click');
  assert.deepEqual(opened, [['b3', 0]]);

  assert.deepEqual(plain(RV.imagesOf('b3')), [{
    block: 'b3', index: 3, n: 0, pos: 6, src: '/api/review-images/aa', alt: 'A', width: 780, height: 1688,
    quote: 'Image a.png: A', option: 0, caption: 'A. Bubbles Same look.',
  }, {
    block: 'b3', index: 3, n: 1, pos: 0, src: 'data:image/png;base64,AAAA', alt: 'dot', width: 0, height: 0,
    quote: 'Image (inline): dot', option: null, caption: 'dot',
  }]);
  RV.resetImages();
  assert.deepEqual(plain(RV.imagesOf('b3')), []);
});

test('cards only for a question with a picture in an option, even a missing one', () => {
  const { wire } = page();
  assert.deepEqual(wire('question', []), []);
  assert.deepEqual(wire('question', [img({ src: 'x', alt: 'header' })]), []);
  assert.deepEqual(wire('question', [], { missing: true }), ['has-images']);
  assert.deepEqual(wire('paragraph', [img({ src: 'x', alt: '' })]), []);
});

test('empty alt, image-only option fallback, non-positive dimensions, and absent viewer', () => {
  const { RV, wire } = page({ withViewer: false });
  const noAlt = img({ src: 'a.png', width: '0', height: '100' });
  const imgOnlyOpt = img({ src: 'b.png', alt: 'Option B', width: '-10', height: '50' },
    { opt: { value: 1, text: '   ' } });
  wire('question', [noAlt, imgOnlyOpt]);

  assert.equal(noAlt.button.attrs['aria-label'], 'Enlarge image');
  assert.deepEqual(noAlt.vars, {});
  assert.deepEqual(imgOnlyOpt.vars, {});
  assert.deepEqual(plain(RV.imagesOf('b3')), [{
    block: 'b3', index: 3, n: 0, pos: 0, src: 'a.png', alt: '', width: 0, height: 100,
    quote: 'Image (inline)', option: null, caption: '',
  }, {
    block: 'b3', index: 3, n: 1, pos: 0, src: 'b.png', alt: 'Option B', width: -10, height: 50,
    quote: 'Image (inline): Option B', option: 1, caption: 'Option B',
  }]);

  let stopped = 0;
  noAlt.button.on.click({ preventDefault: () => { stopped++; } });
  assert.equal(stopped, 1);
});
