'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const F = require('../web/find.js');

const spans = (texts, q) => F.findAll(texts, q).map((m) => texts[m.unit].slice(m.start, m.end));

test('empty query finds nothing and shows no count', () => {
  assert.deepEqual(F.findAll(['anything'], ''), []);
  assert.equal(F.countText(-1, 0, ''), '');
});

test('literal substring across blocks, in document order', () => {
  const texts = ['Heading one', 'a list item', 'code: one()'];
  assert.deepEqual(F.findAll(texts, 'one'), [
    { unit: 0, start: 8, end: 11 },
    { unit: 2, start: 6, end: 9 },
  ]);
});

test('no regex: special characters match themselves', () => {
  assert.deepEqual(spans(['a.b axb (x)* [y]'], 'a.b'), ['a.b']);
  assert.deepEqual(spans(['a.b axb (x)* [y]'], '(x)*'), ['(x)*']);
  assert.deepEqual(F.findAll(['abc'], '.'), []);
});

test('case-insensitive both ways', () => {
  assert.deepEqual(spans(['Review the API', 'api docs', 'ApI'], 'api'), ['API', 'api', 'ApI']);
  assert.deepEqual(spans(['straße STRASSE'], 'STRAßE'), ['straße']);
  assert.deepEqual(spans(['Ünïcode'], 'üNÏ'), ['Ünï']);
});

test('characters whose lower case is longer keep offsets exact', () => {
  // 'İ'.toLowerCase() is two UTF-16 units; folding must not shift later offsets.
  const texts = ['İstanbul and more'];
  assert.deepEqual(spans(texts, 'more'), ['more']);
  assert.deepEqual(spans(['😀 smile 😀 smile'], 'smile'), ['smile', 'smile']);
});

test('whitespace runs match any whitespace, like a rendered page', () => {
  assert.deepEqual(spans(['soft\nline  break'], 'soft line break'), ['soft\nline  break']);
  assert.deepEqual(spans(['a b'], 'a b'), ['a b']);
});

test('overlapping occurrences count once each, not overlapping', () => {
  assert.deepEqual(F.findAll(['aaaa'], 'aa'), [{ unit: 0, start: 0, end: 2 }, { unit: 0, start: 2, end: 4 }]);
  assert.equal(F.findAll(['aaa'], 'aa').length, 1);
  assert.equal(F.findAll(['abababa'], 'aba').length, 2);
});

test('no results', () => {
  assert.deepEqual(F.findAll(['nothing here'], 'zebra'), []);
  assert.equal(F.countText(-1, 0, 'zebra'), 'No results');
  assert.equal(F.step(-1, 0, 1), -1);
  assert.equal(F.startIndex([], 0, 0), -1);
});

test('next and previous wrap around', () => {
  assert.equal(F.step(0, 3, 1), 1);
  assert.equal(F.step(2, 3, 1), 0);
  assert.equal(F.step(0, 3, -1), 2);
  assert.equal(F.step(1, 3, -1), 0);
  assert.equal(F.step(-1, 3, 1), 0);
  assert.equal(F.step(-1, 3, -1), 2);
  assert.equal(F.step(0, 1, 1), 0);
});

test('count text', () => {
  assert.equal(F.countText(0, 12, 'x'), '1 of 12');
  assert.equal(F.countText(11, 12, 'x'), '12 of 12');
});

test('a search starts at or after a position, wrapping to the first match', () => {
  const m = F.findAll(['x one', 'two x', 'x x'], 'x');
  assert.equal(F.startIndex(m, 0, 0), 0);
  assert.equal(F.startIndex(m, 0, 1), 1);
  assert.equal(F.startIndex(m, 1, 4), 1);
  assert.equal(F.startIndex(m, 2, 1), 3);
  assert.equal(F.startIndex(m, 2, 3), 0);
  assert.equal(F.startIndex(m, 9), 0);
});
