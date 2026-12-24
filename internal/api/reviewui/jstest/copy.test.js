'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const C = require('../web/copy.js');

test('a code block copies its content without the line break goldmark adds', () => {
  assert.equal(C.blockText('sudo ufw allow 4610\n'), 'sudo ufw allow 4610');
  assert.equal(C.blockText('a\n\n  b\n'), 'a\n\n  b');
  assert.equal(C.blockText('a\n\n'), 'a\n'); // a blank last line is the block's own
  assert.equal(C.blockText('  indented'), '  indented');
  assert.equal(C.blockText('\n'), '');
});

test('a link copies its URL as written, else its target', () => {
  assert.equal(C.linkText('https://a.io/%C3%B1', 'https://a.io/ñ'), 'https://a.io/ñ');
  assert.equal(C.linkText('https://a.io/x', 'the docs'), 'https://a.io/x');
  assert.equal(C.linkText('http://www.a.io', 'www.a.io'), 'http://www.a.io');
  assert.equal(C.linkText('https://real.io', 'https://other.io'), 'https://real.io');
  assert.equal(C.linkText('mailto:me@a.io', 'me@a.io'), 'mailto:me@a.io');
});

test('links to a place in the page or with other schemes have nothing to copy', () => {
  for (const href of ['#top', '/r/3', '', null, 'javascript:x']) assert.equal(C.linkText(href, 'x'), '', String(href));
});

test('a comment copies its text, or the quoted text when it has none', () => {
  assert.equal(C.annotationText({ body: 'use this', quote: 'q' }), 'use this');
  assert.equal(C.annotationText({ body: '', quote: 'the whole\nquote' }), 'the whole\nquote');
  assert.equal(C.annotationText({}), '');
});

test('write uses the clipboard API when the page may, else the fallback', async () => {
  const seen = [];
  const clip = { writeText: async (t) => { seen.push(['api', t]); } };
  const old = (t) => { seen.push(['old', t]); return true; };
  assert.equal(await C.write('a', { clipboard: clip, fallback: old }), true);
  // http://192.168.x.x is not a secure context: no navigator.clipboard at all.
  assert.equal(await C.write('b', { clipboard: undefined, fallback: old }), true);
  const denied = { writeText: async () => { throw new Error('NotAllowedError'); } };
  assert.equal(await C.write('c', { clipboard: denied, fallback: old }), true);
  assert.equal(await C.write('d', { clipboard: denied, fallback: () => false }), false);
  assert.equal(await C.write('e', { clipboard: undefined, fallback: () => { throw new Error('x'); } }), false);
  assert.deepEqual(seen, [['api', 'a'], ['old', 'b'], ['old', 'c']]);
});

test('without the clipboard API the fallback runs at once, inside the tap', () => {
  let ran = false;
  C.write('x', { clipboard: undefined, fallback: () => { ran = true; return true; } });
  assert.equal(ran, true);
});
