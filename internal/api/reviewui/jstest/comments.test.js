'use strict';
// web/comments.js: the footer's comments summary and the panel's ordering.
const test = require('node:test');
const assert = require('node:assert/strict');
const C = require('../web/comments.js');

const ann = (id, block, offset, extra = {}) => ({ id, kind: 'comment', start_block: block, start_offset: offset, quote: 'q' + id, ...extra });

test('ordered puts annotations in document order without touching the input', () => {
  const input = [ann(1, 'b10', 0), ann(2, 'b2', 5), ann(3, 'b2', -1), ann(4, 'b2', 5), ann(5, 'b9', 40)];
  const out = C.ordered(input);
  // b2 before b10 (numeric, not string order); a whole block (-1) first; ties by id.
  assert.deepEqual(out.map((a) => a.id), [3, 2, 4, 5, 1]);
  assert.deepEqual(input.map((a) => a.id), [1, 2, 3, 4, 5]);
  assert.deepEqual(C.ordered(null), []);
});

test('countLabel', () => {
  assert.equal(C.countLabel(0), 'No comments yet');
  assert.equal(C.countLabel(1), '1 comment');
  assert.equal(C.countLabel(3), '3 comments');
  assert.equal(C.countLabel(undefined), 'No comments yet');
});

test('truncate folds whitespace and ends a cut line with an ellipsis', () => {
  assert.equal(C.truncate('  a\n\n b  ', 10), 'a b');
  assert.equal(C.truncate('abcdef', 6), 'abcdef');
  assert.equal(C.truncate('abcdefg', 6), 'abcdef…');
  assert.equal(C.truncate('abc   defg', 4), 'abc…', 'no space before the ellipsis');
  assert.equal(C.truncate('ab😀cd', 3), 'ab…', 'an emoji is never split');
  assert.equal(C.truncate(null, 4), '');
});

test('preview quotes the most recently made annotation, marking a deletion', () => {
  assert.equal(C.preview([]), '');
  assert.equal(C.preview([ann(9, 'b1', 0, { quote: 'later' }), ann(2, 'b5', 0, { quote: 'earlier' })]), '“later”');
  assert.equal(C.preview([ann(3, 'b1', 0, { kind: 'deletion', quote: 'cut me' })]), 'Delete “cut me”');
  const long = C.preview([ann(1, 'b1', 0, { quote: 'x'.repeat(200) })], 10);
  assert.equal(long, '“' + 'x'.repeat(10) + '…”');
});

test('summary', () => {
  assert.deepEqual(C.summary([], ''), { count: 0, label: 'No comments yet', preview: '', hasNote: false });
  assert.deepEqual(C.summary([ann(1, 'b1', 0)], '  '), { count: 1, label: '1 comment', preview: '“q1”', hasNote: false });
  assert.equal(C.summary(undefined, 'hi').hasNote, true);
  assert.equal(C.summary([], '', { total: 0, answered: 0 }).label, 'No comments yet');
  assert.equal(C.summary([], '', { total: 3, answered: 1 }).label, '1 of 3 answered');
  assert.equal(C.summary([ann(1, 'b1', 0)], '', { total: 3, answered: 1 }).label, '1 comment · 1 of 3 answered');
});

test('the summary counts edits apart from comments', () => {
  const edit = ann(9, 'b1', -1, { kind: 'edit', quote: 'It retries five times.', body: 'It retries three times.' });
  assert.equal(C.summary([ann(1, 'b1', 0), ann(2, 'b2', 0), edit]).label, '2 comments · 1 edit');
  assert.equal(C.summary([edit]).label, '1 edit');
  assert.equal(C.summary([edit, { ...edit, id: 10 }], '', { total: 3, answered: 1 }).label, '2 edits · 1 of 3 answered');
  assert.equal(C.summary([edit]).preview, 'Edited “It retries three times.”');
  assert.equal(C.summary([{ ...edit, body: '' }]).preview, 'Deleted “It retries five times.”');
});

test('changedText shows the words that differ, with a few around them', () => {
  assert.deepEqual(C.changedText('It retries five times.', 'It retries fine times.'), { before: 'It retries five times.', after: 'It retries fine times.' });
  const long = (w) => 'The upload of a very large file retries ' + w + ' times and then shows an error to the user.';
  assert.deepEqual(C.changedText(long('five'), long('three')), {
    before: '…very large file retries five times and then shows an…', after: '…very large file retries three times and then shows an…',
  });
  assert.deepEqual(C.changedText('Gone.', ''), { before: 'Gone.', after: '' });
  assert.equal(C.changedText('a 😀 b', 'a 😁 b').after, 'a 😁 b', 'an emoji is never split');
});
