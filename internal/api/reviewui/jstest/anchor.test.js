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
