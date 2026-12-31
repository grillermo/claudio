'use strict';
// web/edit.js without a page: the save queue, and what becomes of kept text after a reload.
const test = require('node:test');
const assert = require('node:assert/strict');
const { createSaves, keptFate } = require('../web/edit.js');

const flush = () => new Promise((r) => setImmediate(r));
const OK = { ok: true, status: 200, data: { annotation: { id: 1 }, block: {} } };
const OFFLINE = { ok: false, status: 0, data: { error: 'Network error' } };
const REFUSED = { ok: false, status: 422, data: { error: 'no' } };
const STALE = { ok: false, status: 409, data: { code: 'stale' } };
const item = (block, html, cell = null) => ({ block, cell, html, was: 'was', text: html });

// A queue whose replies the test gives one by one: q.reply(OK).
function queue() {
  const q = { sent: [], log: [], open: null, changes: 0 };
  q.saves = createSaves({
    send: (it) => { q.sent.push(it.html); return new Promise((r) => { q.open = r; }); },
    saved: (it) => q.log.push('saved ' + it.html),
    stale: (it) => q.log.push('stale ' + it.html),
    failed: (it) => q.log.push('failed ' + it.html),
    changed: () => { q.changes++; },
  });
  q.reply = async (res) => { const r = q.open; q.open = null; r(res); await flush(); };
  return q;
}

test('saves go out one at a time, in order', async () => {
  const q = queue();
  q.saves.put(item('b5', 'one', 2));
  const done = q.saves.flush();
  q.saves.put(item('b5', 'two', 3)); // another cell of the same table, while the first is on its way
  q.saves.flush();
  await flush();
  assert.deepEqual(q.sent, ['one']);
  await q.reply(OK);
  assert.deepEqual(q.sent, ['one', 'two']);
  assert.equal(q.saves.pending(), true);
  await q.reply(OK);
  assert.equal(await done, true);
  assert.equal(q.saves.pending(), false);
  assert.deepEqual(q.log, ['saved one', 'saved two']);
});

test('text edited again while its save is on the way is sent after it', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.flush();
  q.saves.put(item('b1', 'two'));
  await q.reply(OK);
  assert.equal(q.saves.get('b1', null).html, 'two', 'the reply to the old text does not drop the new one');
  await q.reply(OK);
  assert.deepEqual(q.sent, ['one', 'two']);
  assert.equal(q.saves.pending(), false);
});

test('a failed save keeps the text and is sent again by the next flush', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.put(item('b2', 'two'));
  const first = q.saves.flush();
  await q.reply(OFFLINE);
  assert.equal(await first, false);
  assert.deepEqual(q.log, ['failed one'], 'one message, not one per text');
  assert.equal(q.saves.pending(), true);
  const second = q.saves.flush();
  await q.reply(OK);
  await q.reply(OK);
  assert.equal(await second, true);
  assert.deepEqual(q.sent, ['one', 'one', 'two']);
});

test('a refused text waits until it changes or a decision asks', async () => {
  const q = queue();
  q.saves.put(item('b1', 'bad'));
  q.saves.put(item('b2', 'good'));
  q.saves.flush();
  await q.reply(REFUSED);
  await q.reply(OK);
  assert.deepEqual(q.sent, ['bad', 'good']);
  await q.saves.flush();
  assert.deepEqual(q.sent, ['bad', 'good'], 'not sent again on every tap');
  const decision = q.saves.flush({ all: true });
  await q.reply(REFUSED);
  assert.equal(await decision, false);
  q.saves.put(item('b1', 'fixed'));
  const again = q.saves.flush({ all: true });
  await q.reply(OK);
  assert.equal(await again, true);
});

test('a text changed elsewhere is given up once, with the newest words typed here', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  const done = q.saves.flush();
  q.saves.put(item('b1', 'two'));
  await q.reply(STALE);
  assert.equal(await done, false, 'a decision does not go out over it');
  assert.deepEqual(q.log, ['stale two']);
  assert.deepEqual(q.sent, ['one'], 'the other device is not overwritten');
  assert.equal(await q.saves.flush({ all: true }), true, 'the next decision goes');
});

test('a decision during a save waits for it, and for what was queued meanwhile', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.flush();
  q.saves.put(item('b2', 'two'));
  let answer = null;
  q.saves.flush({ all: true }).then((ok) => { answer = ok; });
  await q.reply(OK);
  assert.equal(answer, null);
  await q.reply(OK);
  assert.equal(answer, true);
});

test('text added right after a run ends is sent', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  const chained = q.saves.flush().then(() => { q.saves.put(item('b2', 'two')); return q.saves.flush(); });
  await q.reply(OK);
  await q.reply(OK);
  assert.equal(await chained, true);
  assert.deepEqual(q.sent, ['one', 'two']);
});

test('every change is reported, so the browser storage follows', () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.drop('b1', null);
  assert.equal(q.changes, 2);
  assert.equal(q.saves.pending(), false);
});

test('kept text after a reload', () => {
  const kept = { html: '<p>new words</p>', was: '<p>old</p>', text: 'new words' };
  assert.equal(keptFate(kept, '<p>old</p>', 'old'), 'restore');
  assert.equal(keptFate(kept, '<p>new words</p>', 'new words'), 'saved', 'the reply was lost');
  assert.equal(keptFate(kept, '<p>new\nwords</p>', 'new\nwords'), 'saved', 'the server wrote it its own way');
  assert.equal(keptFate(kept, '<p>theirs</p>', 'theirs'), 'lost');
  assert.equal(keptFate(kept, null, ''), 'lost', 'the block is gone');
});
