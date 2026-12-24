'use strict';
// Runs web/select.js's composer against a stub page.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.join(__dirname, '../web/select.js'), 'utf8');
const Drafts = require('../web/drafts.js');

function node(tag, attrs, kids = []) {
  const on = {};
  return {
    tag, attrs, kids, value: '', hidden: true,
    addEventListener: (k, f) => { on[k] = f; },
    fire: (k) => on[k]({}),
    replaceChildren(...c) { this.kids = c; },
    contains(n) { return this.kids.includes(n); },
    focus() {},
    setSelectionRange() {},
  };
}

// select.js on a stub page. reply(method, url, body) is the server.
function page(reply = () => ({ ok: true, status: 201, data: { id: 1 } })) {
  const m = new Map();
  const drafts = Drafts.create({
    getItem: (k) => m.get(k) ?? null, setItem: (k, v) => { m.set(k, v); }, removeItem: (k) => { m.delete(k); },
  });
  const box = node('div');
  const nodes = { '#composer': box, '#bar': node('div') };
  const calls = { api: [], toasts: [], unsent: 0 };
  const RV = {
    state: { review: { id: 9 }, blocks: [{ id: 'b1' }], annotations: [], source: 'web', drafts },
    anchor: { clip: (s) => s },
    el: (tag, attrs, ...kids) => node(tag, attrs, kids),
    $: (sel) => nodes[sel],
    isOpen: () => true,
    api: async (method, url, body) => { calls.api.push({ method, url, body }); return reply(method, url, body); },
    apiError: () => {}, toast: (t) => calls.toasts.push(t), refresh: () => {},
    renderUnsent: () => { calls.unsent++; },
  };
  const window = { RV, matchMedia: () => ({ matches: false }) };
  vm.runInNewContext(src, { window, document: { addEventListener() {} }, crypto: globalThis.crypto, setTimeout, clearTimeout });
  // The open composer's text box and Save button.
  return { RV, drafts, box, calls, ta: () => box.kids[2], save: () => box.kids[3].kids[1] };
}

const anchor = { start_block: 'b1', end_block: 'b1', quote: 'q' };
const gone = { start_block: 'b7', end_block: 'b7', quote: 'gone' };

test('saving again after the first copy was deleted elsewhere uses a new key', async () => {
  let n = 0;
  const { RV, drafts, box, calls, ta, save } = page(() => (n++ === 0
    ? { ok: false, status: 404, data: {} } : { ok: true, status: 201, data: { id: 1 } }));
  RV.compose({ kind: 'comment', anchor, key: 'old' });
  ta().value = 'rename it';
  await save().fire('click');
  assert.equal(box.hidden, false);
  assert.equal(drafts.loadEditor(9).text, 'rename it');
  assert.notEqual(drafts.loadEditor(9).key, 'old');
  assert.doesNotMatch(calls.toasts[0], /deleted/); // a deleted review answers 404 too
  await save().fire('click');
  assert.equal(calls.api[0].body.client_key, 'old');
  assert.match(calls.api[1].body.client_key, /^[0-9a-f]{32}$/);
  assert.equal(calls.api[1].body.body, 'rename it');
  assert.equal(box.hidden, true);
});

test('a new comment does not overwrite one waiting in the unsent box', () => {
  const { RV, drafts, box, calls } = page();
  drafts.saveEditor(9, { kind: 'comment', anchor: gone, text: 'keep me' });
  RV.restoreEditor();
  assert.equal(RV.state.orphanEditor, true);
  RV.compose({ kind: 'comment', anchor });
  assert.equal(box.hidden, true);
  assert.equal(drafts.loadEditor(9).text, 'keep me');
  assert.deepEqual(calls.toasts, ['Discard the unsaved comment at the top of the page first.']);
});

test('an orphaned draft with no text is dropped, so composing is not blocked', () => {
  for (const edit of [null, 5]) {
    const { RV, drafts, box } = page();
    drafts.saveEditor(9, { kind: 'deletion', anchor: gone, text: ' ', edit });
    RV.restoreEditor();
    assert.ok(!RV.state.orphanEditor);
    assert.equal(drafts.loadEditor(9), null);
    RV.compose({ kind: 'comment', anchor });
    assert.equal(box.hidden, false);
  }
});

test('editing a comment deleted elsewhere turns the text into a new comment', async () => {
  const a = { id: 4, review_id: 9, kind: 'deletion', ...anchor, start_offset: 1, end_offset: 2, body: 'old', updated_at: 't4' };
  const { RV, drafts, box, calls, ta, save } = page((method) => (method === 'PATCH'
    ? { ok: false, status: 404, data: {} } : { ok: true, status: 201, data: { id: 6 } }));
  RV.state.annotations = [a];
  RV.editAnnotation(a, a.body);
  ta().value = 'still needed';
  await save().fire('click');
  assert.equal(RV.state.annotations.length, 0);
  assert.equal(box.hidden, false);
  assert.equal(ta().value, 'still needed');
  assert.equal(drafts.loadEditor(9).edit, null);
  await save().fire('click');
  const sent = calls.api[1];
  assert.equal(sent.method, 'POST');
  assert.equal(sent.body.kind, 'deletion');
  assert.equal(sent.body.body, 'still needed');
  assert.equal(sent.body.start_offset, 1);
  assert.equal(sent.body.id, undefined);
  assert.match(sent.body.client_key, /^[0-9a-f]{32}$/);
  assert.equal(box.hidden, true);
});

test('no composer opens while a decision is on its way: its success would clear the text', () => {
  const { RV, drafts, box, calls } = page();
  RV.deciding = () => true;
  RV.compose({ kind: 'comment', anchor });
  assert.equal(box.hidden, true);
  assert.equal(drafts.loadEditor(9), null);
  assert.deepEqual(calls.toasts, ['Sending your decision. Try again in a moment.']);
});

test('a retried save of a comment already on the page does not show it twice', async () => {
  const { RV, ta, save } = page();
  RV.state.annotations = [{ id: 1, body: 'x' }];
  RV.compose({ kind: 'comment', anchor, key: 'k' });
  ta().value = 'x';
  await save().fire('click');
  assert.equal(RV.state.annotations.length, 1);
});

// A save whose reply is held back, after which Escape and a new composer replace the first one.
function late() {
  let answer;
  const p = page(() => new Promise((r) => { answer = r; }));
  const newer = () => {
    p.RV.closeTransient();
    p.RV.compose({ kind: 'comment', anchor });
    p.ta().value = 'newer';
    p.ta().fire('input');
  };
  return Object.assign(p, { newer, answer: (r) => answer(r) });
}

test('a late reply leaves a newer composer and its draft alone', async () => {
  const p = late();
  p.RV.compose({ kind: 'comment', anchor });
  const first = p.ta();
  const cancel = p.box.kids[3].kids[0];
  first.value = 'older';
  const sent = p.save().fire('click');
  assert.equal(first.readOnly, true);
  assert.equal(cancel.disabled, true);
  p.newer();
  p.answer({ ok: true, status: 201, data: { id: 1 } });
  await sent;
  assert.equal(p.box.hidden, false);
  assert.equal(p.drafts.loadEditor(9).text, 'newer');
});

test('a failed save gives the text box and Cancel back', async () => {
  const { RV, ta, save, box } = page(() => ({ ok: false, status: 0, data: {} }));
  RV.compose({ kind: 'comment', anchor });
  ta().value = 'x';
  await save().fire('click');
  assert.equal(ta().readOnly, false);
  assert.equal(box.kids[3].kids[0].disabled, false);
});

for (const [name, reply] of [
  ['stale', { ok: false, status: 409, data: { code: 'stale', annotation: { id: 4, kind: 'comment', ...anchor, body: 'theirs' } } }],
  ['deleted', { ok: false, status: 404, data: {} }],
]) {
  test(`a late ${name} edit does not replace a newer composer, and its text is set aside`, async () => {
    const a = { id: 4, kind: 'comment', ...anchor, body: 'old', updated_at: 't4' };
    const p = late();
    p.RV.state.annotations = [a];
    p.RV.editAnnotation(a, a.body);
    p.ta().value = 'older';
    const sent = p.save().fire('click');
    p.newer();
    p.answer(reply);
    await sent;
    assert.equal(p.ta().value, 'newer');
    assert.equal(p.drafts.loadEditor(9).text, 'newer');
    assert.deepEqual(p.drafts.loadAside(9).map((x) => x.text), ['older']);
  });
}

test('Escape during a send that then fails keeps the text', async () => {
  let answer;
  const { RV, drafts, ta, save, calls } = page(() => new Promise((r) => { answer = r; }));
  RV.compose({ kind: 'comment', anchor });
  ta().value = 'typed';
  const sent = save().fire('click');
  RV.closeTransient();
  answer({ ok: false, status: 0, data: {} });
  await sent;
  assert.deepEqual(drafts.loadAside(9).map((x) => x.text), ['typed']);
  assert.equal(calls.unsent, 1);
});

test('a save that succeeds after the composer was hidden redraws the unsent box', async () => {
  let answer;
  const { RV, drafts, box, ta, save, calls } = page(() => new Promise((r) => { answer = r; }));
  RV.compose({ kind: 'comment', anchor });
  ta().value = 'typed';
  ta().fire('input');
  const sent = save().fire('click');
  box.hidden = true; box.replaceChildren(); // decided elsewhere (main.js adopt): the draft stays
  answer({ ok: true, status: 201, data: { id: 1 } });
  await sent;
  assert.equal(drafts.loadEditor(9), null);
  assert.equal(calls.unsent, 1);
});

test('Save during dictation waits for the last words and sends them', async () => {
  const { RV, ta, save, calls } = page();
  RV.compose({ kind: 'comment', anchor });
  ta().value = 'first';
  RV.mic = { active: () => true, settle: async () => { assert.ok(!ta().readOnly); ta().value = 'first and last'; } };
  await save().fire('click');
  assert.equal(calls.api[0].body.body, 'first and last');
});
