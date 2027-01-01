'use strict';
// web/edit.js with just enough of a page: a failed Revert, and redraws around a tap.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const SOURCE = fs.readFileSync(path.join(__dirname, '../web/edit.js'), 'utf8');
const flush = () => new Promise((r) => setImmediate(r));
const same = (a, b) => assert.deepEqual(JSON.parse(JSON.stringify(a)), b); // across realms
const OK = { ok: true, status: 200, data: {} };
const OFFLINE = { ok: false, status: 0, data: { error: 'Network error' } };

// The page after a reload that found `kept` in storage; api answers are given one by one.
function page(kept) {
  const p = { calls: [], drawn: 0, aside: [], errors: [], timers: [], listeners: {}, reloads: 0 };
  let stored = kept;
  const annotation = { id: 7, kind: 'edit', start_block: 'b1', updated_at: 't0' };
  const RV = {
    state: {
      review: { id: 'r1', editable: true },
      blocks: [{ id: 'b1', kind: 'heading', html: '<p>saved</p>' }],
      annotations: [annotation],
      texts: [],
      drafts: {
        loadEdits: () => stored,
        saveEdits: (id, items) => { stored = items; },
        addAside: (id, x) => p.aside.push(x),
      },
    },
    // The block on the page shows the saved text.
    $: () => ({ addEventListener() {}, hidden: true, firstElementChild: { cloneNode: () => '<p>saved</p>' } }),
    isOpen: () => true,
    api: (method, url, body) => new Promise((reply) => p.calls.push({ method, url, body, reply })),
    apiError: (res, message) => p.errors.push(message),
    redrawBlock: () => { p.drawn++; },
    renderDrawer() {},
    renderSummary() {},
    renderUnsent() {},
    reload: async () => { p.reloads++; },
    toast() {},
  };
  const document = {
    addEventListener: (type, fn) => { (p.listeners[type] ||= []).push(fn); },
    // Enough to read the block's HTML, and the words of a kept text.
    createElement: () => ({
      append(html) { this.firstElementChild = { innerHTML: html }; },
      querySelectorAll: () => [],
      normalize() {},
      set innerHTML(html) {
        this.content = { querySelectorAll: () => [], textContent: html.replace(/<[^>]*>/g, '') };
      },
    }),
  };
  const window = { RV, getSelection: () => null };
  vm.runInNewContext(SOURCE, { window, document, setTimeout: (fn, ms) => p.timers.push({ fn, ms }) });
  p.RV = RV;
  p.annotation = annotation;
  p.stored = () => stored;
  p.fire = (type, e = {}) => { for (const fn of p.listeners[type] || []) fn(e); };
  return p;
}

const unsent = () => ({ block: 'b1', cell: null, html: '<p>typed</p>', was: '<p>saved</p>', text: 'typed', base: 't0' });

// A text in the queue whose save failed for want of a network.
async function withUnsent() {
  const p = page([unsent()]);
  p.RV.restoreEdits();
  p.calls[0].reply(OFFLINE);
  await flush();
  return p;
}

test('a failed revert keeps the text that was not sent', async () => {
  const p = await withUnsent();
  const done = p.RV.revertEdit(p.annotation);
  await flush();
  assert.equal(p.calls.at(-1).method, 'DELETE');
  same(p.stored(), []);
  p.calls.at(-1).reply(OFFLINE);
  await done;
  same(p.stored().map((x) => x.html), ['<p>typed</p>']);
  assert.equal(p.RV.editedHTML(p.RV.state.blocks[0]), '<p>typed</p>');
  same(p.errors.slice(-1), ['Could not revert the edit.']);
});

test('a revert that works does not send the text afterwards', async () => {
  const p = await withUnsent();
  const done = p.RV.revertEdit(p.annotation);
  await flush();
  const before = p.calls.length;
  p.calls.at(-1).reply(OK);
  await done;
  await p.RV.saveEdits();
  assert.equal(p.calls.length, before);
  same(p.stored(), []);
  assert.equal(p.reloads, 1);
});

test('a failed revert sets aside a held text that was typed over', async () => {
  const p = await withUnsent();
  const done = p.RV.revertEdit(p.annotation);
  await flush();
  const revert = p.calls.at(-1);
  p.RV.state.drafts.saveEdits('r1', [{ ...unsent(), html: '<p>newer</p>' }]);
  p.RV.restoreEdits(); // stands in for typing: a newer text enters the queue
  await flush();
  revert.reply(OFFLINE);
  await done;
  same(p.aside.map((x) => x.text), ['typed']);
});

test('a held text is not sent over a newer one saved while the revert was on its way', async () => {
  const p = await withUnsent();
  const done = p.RV.revertEdit(p.annotation);
  await flush();
  const revert = p.calls.at(-1);
  p.RV.state.drafts.saveEdits('r1', [{ ...unsent(), html: '<p>newer</p>' }]);
  p.RV.restoreEdits(); // stands in for typing
  p.calls.at(-1).reply({ ok: true, status: 200, data: { annotation: { ...p.annotation, updated_at: 't1' } } });
  await flush();
  const before = p.calls.length;
  revert.reply(OFFLINE);
  await done;
  await p.RV.saveEdits();
  assert.equal(p.calls.length, before);
  same(p.aside.map((x) => x.text), ['typed']);
});

test('a held text typed on top of a save still on its way is put back', async () => {
  const p = page([unsent()]);
  p.RV.restoreEdits(); // "typed" leaves
  p.RV.state.drafts.saveEdits('r1', [{ ...unsent(), html: '<p>more</p>', sent: '<p>typed</p>' }]);
  p.RV.restoreEdits(); // and is typed on before the reply
  const done = p.RV.revertEdit(p.annotation);
  p.calls[0].reply({ ok: true, status: 200, data: { annotation: { ...p.annotation, updated_at: 't1' } } });
  await flush();
  p.calls.at(-1).reply(OFFLINE);
  await done;
  same(p.aside, []);
  same(p.stored().map((x) => [x.html, x.base]), [['<p>more</p>', 't1']]);
});

test('nothing is drawn between a lifted finger and its click', () => {
  const p = page([]);
  const at = { isPrimary: true, clientX: 1, clientY: 1, timeStamp: 0, target: {} }; // no closest(): the tap itself does nothing
  const tap = () => { p.fire('pointerdown', at); p.fire('pointerup', at); };
  const run = (ms) => { for (const t of p.timers.splice(0)) if (t.ms <= ms) t.fn(); else p.timers.push(t); };
  tap();
  p.RV.discardEdit(unsent());
  run(30);
  assert.equal(p.drawn, 0);
  p.fire('click');
  run(30);
  assert.equal(p.drawn, 1);
  tap(); // on empty space iOS sends no click
  p.RV.discardEdit(unsent());
  run(400);
  run(30);
  assert.equal(p.drawn, 2);
});
