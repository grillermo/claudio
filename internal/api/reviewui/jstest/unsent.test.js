'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const Drafts = require('../web/drafts.js');
const { unsentTexts } = require('../web/unsent.js');
const src = fs.readFileSync(path.join(__dirname, '../web/unsent.js'), 'utf8');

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

test('a draft removed by another tab no longer blocks composing and deciding', () => {
  const d = drafts();
  const box = { replaceChildren() {} };
  const RV = { state: { review: { id: 9 }, drafts: d, orphanEditor: true }, $: () => box, isOpen: () => true };
  const el = () => ({ append() {} });
  vm.runInNewContext(src, { window: { RV: Object.assign(RV, { el, copyButton: el }) } });
  d.saveEditor(9, { kind: 'comment', anchor, text: 'rename it' });
  RV.renderUnsent();
  assert.equal(RV.state.orphanEditor, true, 'still waiting');
  d.saveEditor(9, null);
  RV.renderUnsent();
  assert.equal(RV.state.orphanEditor, false);
});

test('a note that the decision already carries is not called unsent', () => {
  const d = drafts();
  d.saveNote(9, { text: 'ship it\n', open: false });
  assert.deepEqual(unsentTexts(d, 9, { open: false, orphan: false, sentNote: 'ship it' }), []);
  assert.equal(unsentTexts(d, 9, { open: false, orphan: false, sentNote: 'other' }).length, 1);
});

test('text set aside is listed until discarded, and outlives a decision but not pruning', () => {
  const d = drafts();
  d.addAside(9, { text: 'older', quote: 'the table' });
  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: false }).map((x) => x.text), ['older']);
  d.clear(9, { keepAside: true });
  assert.equal(d.loadAside(9).length, 1);
  d.dropAside(9, { text: 'older', quote: 'the table' });
  assert.equal(d.loadAside(9).length, 0);
  d.addAside(9, { text: 'x', quote: '' });
  d.clear(9);
  assert.equal(d.loadAside(9).length, 0);
});

test('discarding set-aside text removes that one, even after another tab changed the list', () => {
  const d = drafts();
  d.addAside(9, { text: 'one', quote: 'q' });
  d.addAside(9, { text: 'two', quote: 'q' });
  const shown = unsentTexts(d, 9, { open: true, orphan: false })[1]; // 'two', drawn second
  d.dropAside(9, { text: 'one', quote: 'q' }); // the other tab
  d.addAside(9, { text: 'three', quote: 'q' });
  d.dropAside(9, shown.item);
  assert.deepEqual(d.loadAside(9).map((x) => x.text), ['three']);
});

test('an edit not saved is offered back once the review is closed, or when the server refused it', () => {
  const d = drafts();
  const item = { block: 'b1', cell: null, html: '<p>new</p>', was: '<p>old</p>', text: 'new' };
  d.saveEdits(9, [item]);
  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: false }), [], 'it shows in the document');
  assert.deepEqual(unsentTexts(d, 9, { open: false, orphan: false }).map((x) => [x.kind, x.text]), [['edit', 'new']]);
  d.saveEdits(9, [{ ...item, refused: true }]);
  assert.equal(unsentTexts(d, 9, { open: true, orphan: false }).length, 1);
});

test('an edit of a text that changed elsewhere is called an edit', () => {
  const d = drafts();
  d.addAside(9, { text: 'new', quote: 'old', edit: true });
  assert.equal(unsentTexts(d, 9, { open: true, orphan: false })[0].label, 'Your edit on \u201cold\u201d was not saved');
});
