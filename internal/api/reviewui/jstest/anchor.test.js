'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const A = require('../web/anchor.js');

test('blockNumber', () => {
  assert.equal(A.blockNumber('b0'), 0);
  assert.equal(A.blockNumber('b12'), 12);
  assert.equal(A.blockNumber('x'), -1);
  assert.equal(A.blockNumber('b-1'), -1);
  assert.equal(A.blockNumber(undefined), -1);
});

test('single block anchor has context', () => {
  const a = A.buildAnchor(['Hello brave new world'], 0, 6, 0, 11);
  assert.deepEqual(a, { quote: 'brave', prefix: 'Hello ', suffix: ' new world' });
});

test('context is clipped to 32 UTF-16 units each side', () => {
  const text = 'x'.repeat(40) + 'WORD' + 'y'.repeat(40);
  const a = A.buildAnchor([text], 0, 40, 0, 44);
  assert.equal(a.quote, 'WORD');
  assert.equal(a.prefix, 'x'.repeat(32));
  assert.equal(a.suffix, 'y'.repeat(32));
});

test('multi-block quote joins block texts with newlines', () => {
  const a = A.buildAnchor(['alpha beta', 'gamma', 'delta epsilon'], 0, 6, 2, 5);
  assert.deepEqual(a, { quote: 'beta\ngamma\ndelta', prefix: 'alpha ', suffix: ' epsilon' });
});

test('-1 offsets mean the whole block', () => {
  assert.deepEqual(A.buildAnchor(['a', 'gamma', 'c'], 1, -1, 1, -1), { quote: 'gamma', prefix: '', suffix: '' });
  assert.deepEqual(A.buildAnchor(['one', 'two', 'three'], 0, -1, 2, -1),
    { quote: 'one\ntwo\nthree', prefix: '', suffix: '' });
});

test('a prefix never starts in the middle of a surrogate pair', () => {
  const text = '\u{1F600}' + 'b'.repeat(31) + 'WORD'; // emoji is 2 units: the 32-unit window would cut it
  const a = A.buildAnchor([text], 0, 33, 0, 37);
  assert.equal(a.quote, 'WORD');
  assert.equal(a.prefix, 'b'.repeat(31));
});

test('a suffix never ends in the middle of a surrogate pair', () => {
  const text = 'WORD' + 'b'.repeat(31) + '\u{1F600}';
  const a = A.buildAnchor([text], 0, 0, 0, 4);
  assert.equal(a.suffix, 'b'.repeat(31));
});

test('sectionRange', () => {
  const blocks = [
    { kind: 'heading', level: 2 }, // 0 ## A
    { kind: 'paragraph' },         // 1
    { kind: 'heading', level: 3 }, // 2 ### B
    { kind: 'paragraph' },         // 3
    { kind: 'heading', level: 2 }, // 4 ## C
  ];
  assert.deepEqual(A.sectionRange(blocks, 0), [0, 3]);
  assert.deepEqual(A.sectionRange(blocks, 2), [2, 3]);
  assert.deepEqual(A.sectionRange(blocks, 4), [4, 4]);
  assert.equal(A.sectionRange(blocks, 1), null);
  assert.equal(A.sectionRange(blocks, 9), null);
  assert.deepEqual(A.selectionSection(blocks, 2, 2), [2, 3]);
  assert.equal(A.selectionSection(blocks, 0, 1), null);
  assert.equal(A.selectionSection(blocks, 1, 1), null);
});

test('clip', () => {
  assert.equal(A.clip('short', 10), 'short');
  assert.equal(A.clip('a  b\nc', 10), 'a b c');
  assert.equal(A.clip('x'.repeat(20), 5), 'xxxxx…');
});

// --- locate: a comment after its text was edited ---
const made = (texts, si, so, ei, eo) => ({ start_block: 'b' + si, start_offset: so, end_block: 'b' + ei, end_offset: eo, ...A.buildAnchor(texts, si, so, ei, eo) });

test('locate keeps a quote that is still in its place', () => {
  const texts = ['Title', 'It retries five times.'];
  assert.deepEqual(A.locate(texts, made(texts, 1, 3, 1, 10)), { si: 1, so: 3, ei: 1, eo: 10 });
  assert.deepEqual(A.locate(texts, made(texts, 0, -1, 1, -1)), { si: 0, so: 0, ei: 1, eo: 22 });
});

test('locate follows a quote that moved, and gives up on one that is gone', () => {
  const a = made(['The upload retries five times and then stops.'], 0, 24, 0, 29); // 'times'
  assert.equal(a.quote, 'times');
  assert.deepEqual(A.locate(['The big upload retries three times and then stops.'], a), { si: 0, so: 29, ei: 0, eo: 34 });
  assert.equal(A.locate(['The upload retries forever and then stops.'], a), null);
  assert.equal(A.locate([''], a), null, 'the paragraph was deleted');
});

test('locate picks the copy with the saved words around it, not just any copy', () => {
  const a = made(['Save the file, then close the window.'], 0, 5, 0, 8); // the first 'the'
  assert.deepEqual(A.locate(['Now save the file. Save the file, then close the window.'], a), { si: 0, so: 24, ei: 0, eo: 27 });
  assert.equal(A.locate(['Save a file, then open the door.'], a), null, 'another "the" is not it');
});

test('locate follows a quote across blocks', () => {
  const a = made(['one two', 'three', 'four five'], 0, 4, 2, 4);
  assert.equal(a.quote, 'two\nthree\nfour');
  assert.deepEqual(A.locate(['zero one two', 'three', 'four five'], a), { si: 0, so: 9, ei: 2, eo: 4 });
  assert.equal(A.locate(['one two', '3', 'four five'], a), null);
});

test('locate does not stay at the old offset when another copy has moved onto it', () => {
  const a = made(['run A\nrun B\nrun C'], 0, 6, 0, 9); // 'run' on line B
  assert.deepEqual(A.locate(['run B\nrun C'], a), { si: 0, so: 0, ei: 0, eo: 3 });
});

test('locate keeps a quote in place when only its neighbours changed', () => {
  const a = made(['Save the file now.'], 0, 5, 0, 8); // 'the'
  assert.deepEqual(A.locate(['Keep the old one. Then stop.'], a), { si: 0, so: 5, ei: 0, eo: 8 });
});
