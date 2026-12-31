'use strict';
// web/drafts.js: what the review page keeps in localStorage between visits.
const test = require('node:test');
const assert = require('node:assert/strict');
const D = require('../web/drafts.js');

const DAY = 24 * 3600 * 1000;

// A Storage-shaped map, like window.localStorage.
function memory(entries = {}) {
  const m = new Map(Object.entries(entries));
  return {
    map: m,
    get length() { return m.size; },
    key: (i) => [...m.keys()][i] ?? null,
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
  };
}

function clock(t = 1_000 * DAY) {
  const c = () => c.t;
  c.t = t;
  return c;
}

const blocks = [
  { id: 'b0', top: 100, height: 50 },
  { id: 'b1', top: 150, height: 200 },
  { id: 'b2', top: 350, height: 100 },
];

test('the scroll anchor is a block id plus a fraction of its height', () => {
  assert.deepEqual(D.scrollAnchor(blocks, 250), { block: 'b1', frac: 0.5 });
  assert.deepEqual(D.scrollAnchor(blocks, 350), { block: 'b2', frac: 0 });
  assert.deepEqual(D.scrollAnchor(blocks, 9999), { block: 'b2', frac: 1 });
  assert.deepEqual(D.scrollAnchor(blocks, 40), { y: 40 }, 'above the first block: pixels in the header');
  assert.equal(D.scrollAnchor(blocks, 0), null, 'the top needs nothing kept');
});

test('a scroll anchor survives a re-render where blocks move and grow', () => {
  const a = D.scrollAnchor(blocks, 250);
  const bigger = [{ id: 'b0', top: 120, height: 70 }, { id: 'b1', top: 190, height: 300 }, { id: 'b2', top: 490, height: 140 }];
  assert.equal(D.scrollTarget(a, bigger), 340); // halfway down b1 again
  assert.equal(D.scrollTarget({ y: 40 }, bigger), 40);
  assert.equal(D.scrollTarget({ block: 'b9', frac: 0.3 }, bigger), null, 'a block that is gone restores nothing');
  assert.equal(D.scrollTarget(null, bigger), null);
});

test('save and restore the scroll per review id and version', () => {
  const s = memory();
  const kept = D.create(s, clock());
  kept.saveScroll(7, 2, { block: 'b1', frac: 0.5 });
  assert.ok(s.getItem('rv:7:v2:scroll'));
  assert.deepEqual(kept.loadScroll(7, 2), { block: 'b1', frac: 0.5 });
  assert.equal(kept.loadScroll(7, 3), null, 'a new version starts at the top');
  assert.equal(kept.loadScroll(8, 2), null);
  kept.saveScroll(7, 2, null);
  assert.equal(s.getItem('rv:7:v2:scroll'), null, 'back at the top drops the entry');
});

test('the note keeps its text and whether it was open', () => {
  const s = memory();
  const kept = D.create(s, clock());
  assert.equal(kept.loadNote(7), null);
  kept.saveNote(7, { text: 'fix the intro', open: true });
  assert.deepEqual(kept.loadNote(7), { text: 'fix the intro', open: true });
  kept.saveNote(7, { text: 'fix the intro', open: false });
  assert.deepEqual(kept.loadNote(7), { text: 'fix the intro', open: false });
  kept.saveNote(7, { text: '', open: false });
  assert.equal(s.getItem('rv:7:note'), null);
});

test('a note kept under the old rv-note-<id> key is still found, then moved', () => {
  const s = memory({ 'rv-note-7': 'old text' });
  const kept = D.create(s, clock());
  assert.deepEqual(kept.loadNote(7), { text: 'old text', open: true });
  kept.saveNote(7, { text: 'old text!', open: true });
  assert.equal(s.getItem('rv-note-7'), null);
  assert.deepEqual(kept.loadNote(7), { text: 'old text!', open: true });
});

test('the composer draft keeps its text, its anchor and what it edits', () => {
  const s = memory();
  const kept = D.create(s, clock());
  const anchor = { start_block: 'b1', end_block: 'b1', start_offset: 3, end_offset: 9, quote: 'lorem' };
  kept.saveEditor(7, { kind: 'comment', anchor, text: 'too vague', edit: null, caret: 9 });
  assert.deepEqual(kept.loadEditor(7), { kind: 'comment', anchor, text: 'too vague', edit: null, caret: 9, base: null, key: null });
  kept.saveEditor(7, { kind: 'deletion', anchor, text: '', edit: 12, caret: 0 });
  assert.equal(kept.loadEditor(7).edit, 12);
  kept.saveEditor(7, null);
  assert.equal(kept.loadEditor(7), null);
  s.setItem('rv:7:editor', '{"kind":"bogus","anchor":{}}');
  assert.equal(kept.loadEditor(7), null, 'an unknown kind is ignored');
  s.setItem('rv:7:editor', 'not json');
  assert.equal(kept.loadEditor(7), null, 'garbage is ignored');
});

test('edits not saved yet are kept, and garbage is ignored', () => {
  const s = memory();
  const kept = D.create(s, clock());
  const item = { block: 'b5', cell: 2, html: '<td>x</td>', was: '<td>y</td>', text: 'x' };
  assert.deepEqual(kept.loadEdits(7), []);
  kept.saveEdits(7, [item]);
  assert.deepEqual(kept.loadEdits(7), [item]);
  kept.saveEdits(7, []);
  assert.equal(s.getItem('rv:7:edits'), null);
  s.setItem('rv:7:edits', '{"items":[null,{"block":"b1"},{"block":"b1","cell":"x","html":"","was":"","text":""}]}');
  assert.deepEqual(kept.loadEdits(7), []);
  kept.saveEdits(7, [item]);
  kept.clear(7, { keepAside: true });
  assert.equal(s.getItem('rv:7:edits'), null);
});

test('clear drops everything kept for one review, and only that review', () => {
  const s = memory({ 'rv-note-7': 'old', 'rv:70:note': '{"text":"x","t":1}', other: 'keep me' });
  const kept = D.create(s, clock());
  kept.saveScroll(7, 1, { block: 'b0', frac: 0.1 });
  kept.saveScroll(7, 2, { block: 'b0', frac: 0.2 });
  kept.saveNote(7, { text: 'n', open: true });
  kept.saveEditor(7, { kind: 'comment', anchor: { start_block: 'b0', end_block: 'b0' }, text: 'c' });
  kept.clear(7);
  assert.deepEqual([...s.map.keys()].sort(), ['other', 'rv:70:note']);
});

test('prune drops reviews untouched for 90 days', () => {
  const s = memory();
  const now = clock();
  const kept = D.create(s, now);
  kept.saveNote(1, { text: 'old', open: true });
  now.t += 60 * DAY;
  kept.saveScroll(1, 1, { block: 'b0', frac: 0 }); // touched again: the review stays
  kept.saveNote(2, { text: 'older', open: true });
  now.t += 89 * DAY;
  kept.prune();
  assert.ok(kept.loadNote(1) && kept.loadNote(2));
  now.t += 2 * DAY;
  kept.prune();
  assert.equal(kept.loadNote(1), null);
  assert.equal(kept.loadScroll(1, 1), null);
  assert.equal(kept.loadNote(2), null);
});

test('prune keeps only the 50 most recently touched reviews', () => {
  const s = memory({ unrelated: 'x' });
  const now = clock();
  const kept = D.create(s, now);
  for (let id = 1; id <= 55; id++) {
    now.t += 1000;
    kept.saveNote(id, { text: 'n' + id, open: false });
  }
  now.t += 1000;
  kept.saveScroll(3, 1, { block: 'b2', frac: 0.5 }); // 3 is touched last
  kept.prune();
  const left = [...s.map.keys()].filter((k) => k.startsWith('rv:')).map((k) => Number(k.split(':')[1]));
  assert.equal(new Set(left).size, D.MAX_REVIEWS);
  assert.ok(left.includes(3));
  for (const gone of [1, 2, 4, 5, 6]) assert.ok(!left.includes(gone), `review ${gone} should be pruned`);
  assert.ok(left.includes(55));
  assert.equal(s.getItem('unrelated'), 'x');
});

test('no storage at all (private mode) keeps nothing and throws nothing', () => {
  const kept = D.create(null, clock());
  kept.saveNote(1, { text: 'x', open: true });
  assert.equal(kept.loadNote(1), null);
  const throwing = { get length() { throw new Error('denied'); }, key() { throw new Error('denied'); },
    getItem() { throw new Error('denied'); }, setItem() { throw new Error('quota'); }, removeItem() { throw new Error('denied'); } };
  const k2 = D.create(throwing, clock());
  k2.saveScroll(1, 1, { block: 'b0', frac: 0 });
  assert.equal(k2.loadScroll(1, 1), null);
  k2.clear(1);
  k2.prune();
});

test('throttle runs at most once per interval and delivers the last call', (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  let n = 0;
  const f = D.throttle(() => { n++; }, 250);
  f();
  assert.equal(n, 1);
  f(); f(); f();
  assert.equal(n, 1);
  t.mock.timers.tick(250);
  assert.equal(n, 2);
  t.mock.timers.tick(1000);
  assert.equal(n, 2);
  f(); // runs at once: the interval has passed
  f(); // pending
  f.flush(); // leaving the page: the pending call runs now
  assert.equal(n, 4);
  f.flush(); // nothing pending: nothing runs
  t.mock.timers.tick(1000);
  assert.equal(n, 4);
});
