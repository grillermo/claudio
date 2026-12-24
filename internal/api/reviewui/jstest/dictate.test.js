'use strict';
// web/dictate.js: the footer mic's gesture rules and how the app's writes land on the field.
const test = require('node:test');
const assert = require('node:assert/strict');
const D = require('../web/dictate.js');

const H = D.HOLD_MS;

test('a tap starts when idle and stops when recording', () => {
  assert.equal(D.decide('idle', 80, true), 'start');
  assert.equal(D.decide('recording', 80, true), 'stop');
  assert.equal(D.decide('recording', H - 1, true), 'stop');
});

test('a hold while recording cancels; sliding off before letting go keeps recording', () => {
  assert.equal(D.decide('recording', H, true), 'cancel');
  assert.equal(D.decide('recording', H + 3000, true), 'cancel');
  assert.equal(D.decide('recording', H + 3000, false), 'none');
  assert.equal(D.decide('recording', 80, false), 'none');
});

test('a slow tap when idle still starts; off the button it does nothing', () => {
  assert.equal(D.decide('idle', H + 1000, true), 'start');
  assert.equal(D.decide('idle', 80, false), 'none');
});

test('presses while starting or finishing do nothing', () => {
  for (const phase of ['starting', 'finishing']) {
    assert.equal(D.decide(phase, 80, true), 'none');
    assert.equal(D.decide(phase, H + 1, true), 'none');
  }
});

test('the hold threshold matches the app (ClaudioCore MicGesture.holdThreshold = 0.5 s)', () => {
  assert.equal(H, 500);
  assert.equal(D.cancelArmed('recording', H, true), true);
  assert.equal(D.cancelArmed('recording', H, false), false);
  assert.equal(D.cancelArmed('recording', H - 1, true), false);
  assert.equal(D.cancelArmed('idle', H, true), false);
});

test('splice: an untouched field takes the new text', () => {
  assert.equal(D.splice('Draft', 'Draft', 'Draft ship it'), 'Draft ship it');
  assert.equal(D.splice('', '', 'hello'), 'hello');
});

test('splice: typing in the middle is kept, the partial at the end is replaced', () => {
  // The app wrote "Draft ship" (open partial " ship"); the user typed "!" after "Draft".
  assert.equal(D.splice('Draft! ship', 'Draft ship', 'Draft ship it'), 'Draft! ship it');
  // A revised partial that shares nothing with the old one past the draft.
  assert.equal(D.splice('Xa Draft rename', 'Draft rename', 'Draft Rename the flag.'), 'Xa Draft Rename the flag.');
});

test('splice: typing after the partial is never overwritten; the new words go at the end', () => {
  assert.equal(D.splice('Draft ship typed', 'Draft ship', 'Draft ship it'), 'Draft ship typed it');
  assert.equal(D.splice('mine', 'Draft ', 'Draft words'), 'minewords');
});

test('splice: an emoji is never split', () => {
  // base ends in 😀 (😀), next in 😃 (😃): the whole pair is replaced.
  assert.equal(D.splice('X a😀', 'a😀', 'a😃'), 'X a😃');
});

test('splice: null and undefined are empty text', () => {
  assert.equal(D.splice(null, undefined, 'x'), 'x');
});
