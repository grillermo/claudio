'use strict';
// web/edit.js without a page: the save queue, and what becomes of kept text after a reload.
const test = require('node:test');
const assert = require('node:assert/strict');
const { createSaves, keptFate, mergeKept, sameKept, rebase } = require('../web/edit.js');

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

test('a callback or a send that throws does not jam the queue', async () => {
  for (const broken of ['send', 'saved']) {
    let fail = true;
    const sent = [];
    const boom = (where) => { if (fail && where === broken) { fail = false; throw new Error(where); } };
    const saves = createSaves({
      send: (it) => { boom('send'); sent.push(it.html); return Promise.resolve(OK); },
      saved: () => boom('saved'),
      stale: () => {},
      failed: () => {},
    });
    saves.put(item('b1', 'one'));
    await assert.rejects(saves.flush(), new RegExp(broken));
    saves.put(item('b2', 'two'));
    assert.equal(await saves.flush({ all: true }), true, broken);
    assert.equal(sent.at(-1), 'two', broken);
  }
});

test('a decision waiting on a run with a stale text does not go out, even if a retry then works', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.put(item('b2', 'two'));
  q.saves.flush();
  const decision = q.saves.flush({ all: true });
  await q.reply(STALE);
  await q.reply(OFFLINE);
  await q.reply(OK);
  assert.equal(await decision, false);
  assert.equal(q.saves.pending(), false);
});

test('a text that went stale before the decision was asked does not block it', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.put(item('b2', 'two'));
  q.saves.flush();
  await q.reply(STALE);
  const decision = q.saves.flush({ all: true }); // b2 is still on its way
  await q.reply(OK);
  assert.equal(await decision, true);
});

test('edited again after its save left, then reloaded: the newer text is restored', async () => {
  for (const first of [null, OK, OFFLINE]) {
    const q = queue();
    q.saves.put(item('b1', '<p>one</p>'));
    q.saves.flush();
    q.saves.put(item('b1', '<p>two</p>'));
    q.saves.put(item('b1', '<p>three</p>')); // what was sent is carried on
    if (first) await q.reply(first);
    const kept = JSON.parse(JSON.stringify(q.saves.get('b1', null)));
    assert.equal(keptFate(kept, '<p>one</p>'), 'restore', 'the server has the first one');
    assert.equal(keptFate(kept, '<p>theirs</p>'), 'lost');
  }
});

test('after a save, what is queued starts from the text the server now has', async () => {
  const q = queue();
  q.saves.put(item('b1', '<p>one</p>'));
  q.saves.flush();
  q.saves.put(item('b1', '<p>two</p>'));
  await q.reply(OK);
  assert.equal(q.saves.get('b1', null).was, '<p>one</p>');
  await q.reply(OFFLINE); // "two" left and did not arrive
  q.saves.put(item('b1', '<p>three</p>'));
  const kept = { ...q.saves.get('b1', null), was: '<p>one</p>' }; // Task 5 takes was from the queued one
  assert.equal(keptFate(kept, '<p>one</p>'), 'restore');
});

test('kept text is compared with its formatting', () => {
  const bold = { html: '<p><strong>old</strong> words</p>', was: '<p>old words</p>' };
  assert.equal(keptFate(bold, '<p>old <em>words</em></p>'), 'lost', 'changed elsewhere, same words');
  assert.equal(keptFate(bold, '<p><b>old</b>&nbsp;words</p>\n'), 'saved', 'the same, written another way');
  assert.equal(keptFate(bold, '<p>old\u00a0words</p>'), 'restore');
  const list = { html: '<ul><li><i>a</i></li></ul>', was: '<ul><li>a</li></ul>' };
  assert.equal(keptFate(list, '<ul>\n<li><em>a</em></li>\n</ul>\n'), 'saved');
  const spaced = { html: '<p><em>a</em> <em>b</em></p>', was: '<p>ab</p>' };
  assert.equal(keptFate(spaced, '<p><em>a</em><em>b</em></p>'), 'lost', 'a space between words counts');
  const code = { html: '<pre><code>a\n    b\n</code></pre>', was: '<pre><code>a\nb\n</code></pre>' };
  assert.equal(keptFate(code, '<pre><code>a\n  b\n</code></pre>'), 'lost', 'indentation counts in code');
  assert.equal(keptFate(code, '<pre><code>a\n    b</code></pre>\n'), 'saved');
});

test('one text the server fails on does not hold back the others', async () => {
  for (const status of [404, 500]) {
    const q = queue();
    q.saves.put(item('b1', 'one'));
    q.saves.put(item('b2', 'two'));
    const done = q.saves.flush();
    await q.reply({ ok: false, status, data: null });
    await q.reply(OK);
    assert.equal(await done, false);
    assert.deepEqual(q.sent, ['one', 'two'], String(status));
    assert.deepEqual(q.saves.list().map((x) => x.html), ['one']);
  }
});

test('a closed review stops the run', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.put(item('b2', 'two'));
  const done = q.saves.flush();
  await q.reply({ ok: false, status: 409, data: { error: 'closed' } });
  assert.equal(await done, false);
  assert.deepEqual(q.sent, ['one']);
});

test('a stale reply for a text dropped meanwhile says so', async () => {
  for (const dropped of [true, false]) {
    let reply;
    const seen = [];
    const saves = createSaves({
      send: () => new Promise((r) => { reply = r; }),
      saved: () => {},
      stale: (it, data, gone) => seen.push(gone),
      failed: () => {},
    });
    saves.put(item('b1', 'one'));
    const done = saves.flush();
    if (dropped) saves.drop('b1', null);
    reply(STALE);
    await done;
    assert.deepEqual(seen, [dropped]);
  }
});

test('a stale reply for a dropped text does not hold back the waiting decision', async () => {
  const q = queue();
  q.saves.put(item('b1', 'one'));
  q.saves.flush();
  const decision = q.saves.flush({ all: true });
  q.saves.drop('b1', null); // reverted or discarded while on its way
  await q.reply(STALE);
  assert.equal(await decision, true);
});

test('storing what this tab holds leaves the texts of another tab alone', () => {
  const theirs = item('b1', 'theirs');
  const other = item('b2', 'theirs too', 1);
  assert.deepEqual(mergeKept([theirs, other], [], []), [theirs, other], 'a tap in and out changes nothing');
  const mine = item('b3', 'mine');
  assert.deepEqual(mergeKept([theirs, mine], [mine], []), [theirs], 'saved or dropped here: gone');
  const newer = item('b3', 'mine, newer');
  assert.deepEqual(mergeKept([theirs, mine], [mine], [newer]), [theirs, newer]);
  assert.deepEqual(mergeKept([theirs], [], [item('b1', 'typed here')]), [item('b1', 'typed here')], 'one text per element');
  const rewritten = item('b3', 'the other tab typed over mine');
  assert.deepEqual(mergeKept([rewritten], [mine], []), [rewritten]);
});

test('a kept text is the same one by its place and its HTML', () => {
  assert.equal(sameKept(item('b1', 'a'), { ...item('b1', 'a'), tried: true }), true);
  assert.equal(sameKept(item('b1', 'a'), item('b1', 'b')), false);
  assert.equal(sameKept(item('b1', 'a', 0), item('b1', 'a', 1)), false);
});

// A server with one edit annotation per block: a save must name the version it started from.
function stamped() {
  const s = { stamp: 't0', n: 0, saved: [], stale: [], held: [] };
  s.saves = createSaves({
    send: async (it) => {
      if ((it.base ?? null) !== s.stamp) return STALE;
      s.stamp = 'own' + (++s.n);
      return { ok: true, status: 200, data: { annotation: { updated_at: s.stamp }, block: {} } };
    },
    saved: (it, data) => { s.saved.push(it.html); rebase([...s.saves.list(), ...s.held], it, data.annotation); },
    stale: (it) => s.stale.push(it.html),
    failed: () => {},
  });
  s.put = (html, cell, base) => s.saves.put({ ...item('b1', html, cell), base });
  return s;
}

test('a second cell does not overwrite what another device changed, once the first went stale', async () => {
  const s = stamped();
  s.put('one', 1, 't0');
  s.put('two', 2, 't0');
  s.stamp = 'theirs'; // the other device
  await s.saves.flush();
  assert.deepEqual(s.stale, ['one', 'two']);
  assert.deepEqual(s.saved, []);
});

test('our own saves move the version the others started from', async () => {
  const s = stamped();
  const open = { block: 'b1', base: 't0' };
  const elsewhere = { block: 'b2', base: 't0' };
  const older = { block: 'b1', base: 'before' };
  s.held.push(open, elsewhere, older, null);
  s.put('one', 1, 't0');
  s.put('two', 2, 't0');
  await s.saves.flush();
  assert.deepEqual(s.saved, ['one', 'two']);
  assert.deepEqual([open.base, elsewhere.base, older.base], ['own2', 't0', 'before']);
});

test('text edited again while its save is on the way follows that save', async () => {
  const s = stamped();
  s.put('one', null, 't0');
  const done = s.saves.flush();
  s.put('two', null, 't0');
  await done;
  await s.saves.flush();
  assert.deepEqual(s.saved, ['one', 'two']);
  assert.deepEqual(s.stale, []);
});
