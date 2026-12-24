'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const Drafts = require('../web/drafts.js');
const { unsentTexts } = require('../web/unsent.js');

function drafts() {
  const m = new Map();
  return Drafts.create({
    get length() { return m.size; },
    key: (i) => [...m.keys()][i] ?? null,
    getItem: (k) => m.get(k) ?? null,
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
  });
}

const anchor = { start_block: 'b1', end_block: 'b1', quote: 'the table' };

test('text typed in a review decided elsewhere is offered back', () => { // R1, R2
  const d = drafts();
  d.saveNote(9, { text: 'my note', open: true });
  d.saveEditor(9, { kind: 'comment', anchor, text: 'rename it' });
  const got = unsentTexts(d, 9, { open: false, orphan: false });
  assert.deepEqual(got.map((x) => x.text), ['my note', 'rename it']);
  assert.match(got[1].label, /the table/);
});

test('an open review only lists a comment that lost its place', () => {
  const d = drafts();
  d.saveNote(9, { text: 'my note', open: true });
  d.saveEditor(9, { kind: 'comment', anchor, text: 'rename it' });
  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: false }), []);
  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: true }).map((x) => x.kind), ['editor']);
});

test('empty drafts are not offered', () => {
  const d = drafts();
  d.saveNote(9, { text: '  ', open: true });
  assert.deepEqual(unsentTexts(d, 9, { open: false, orphan: false }), []);
});

test('a comment draft keeps its key and the version it edits', () => { // R5, R3
  const d = drafts();
  d.saveEditor(9, { kind: 'comment', anchor, text: 'x', edit: 4, base: 't4', key: 'k' });
  const got = d.loadEditor(9);
  assert.equal(got.base, 't4');
  assert.equal(got.key, 'k');
});
