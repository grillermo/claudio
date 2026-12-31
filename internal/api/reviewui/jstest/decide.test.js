'use strict';
// Runs web/panel.js's decision footer against a stub page: the Mantine menu is replaced by a
// fake window.RVReact.renderDecisionMenu that records the props panel.js gives it, so these
// tests drive the menu the way a tap does (props.onDecide(value)) and check what RV.decide does.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const panelSrc = fs.readFileSync(path.join(__dirname, '../web/panel.js'), 'utf8');
const questionsSrc = fs.readFileSync(path.join(__dirname, '../web/questions.js'), 'utf8');
const Drafts = require('../web/drafts.js');
const Comments = require('../web/comments.js');

// A Storage-shaped map, like window.localStorage.
function memory() {
  const m = new Map();
  return {
    map: m,
    get length() { return m.size; },
    key: (i) => [...m.keys()][i] ?? null,
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
  };
}

function page({ note = '', annotations = [], blocks = [], answers = [], api, response, storage = memory(), composer = null } = {}) {
  const calls = { api: [], toasts: [], posted: [], refreshed: 0, menus: [] };
  const classes = new Set();
  const attrs = {};
  const nodes = {
    '#composer': composer,
    '#decide': { hidden: false, offsetHeight: 64, replaceChildren() {} },
    '#drawer': {
      scrollTop: 40, replaceChildren() {},
      classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c), contains: (c) => classes.has(c) },
    },
    '#note': { value: note, focused: false, focus() { this.focused = true; } },
    '#decide-menu': {},
    '#comments-open': { setAttribute: (k, v) => { attrs[k] = v; } },
    '.cs-count': { textContent: '' },
    '.cs-preview': { textContent: '' },
    '.note-dot': { hidden: true },
  };
  const RV = {
    state: { review: { id: 9, version: 1, status: 'open' }, blocks, annotations, lost: new Set(), answers, source: 'ios', drafts: Drafts.create(storage) },
    el: (tag, attrs) => ({ tag, attrs, addEventListener() {} }),
    $: (sel) => nodes[sel] || null,
    $$: () => [],
    isOpen: () => RV.state.review.status === 'open',
    toast: (msg) => calls.toasts.push(msg),
    api: async (method, url, body) => {
      calls.api.push({ method, url, body });
      if (api) { const r = await api(method, url, body); if (r) return r; }
      return response || { ok: true, status: 200, data: { id: 9, status: 'decided', decision: body.decision } };
    },
    apiError: () => {},
    refresh: () => { calls.refreshed++; },
  };
  const window = {
    RV,
    RVReact: { renderDecisionMenu: (el, props) => calls.menus.push(props) },
    RVComments: Comments,
    matchMedia: () => ({ matches: true }), // a phone
    webkit: { messageHandlers: { claudio: { postMessage: (m) => calls.posted.push(m) } } },
  };
  const ctx = {
    window, location: { search: '' },
    document: {
      documentElement: { style: { setProperty() {} } },
      createElementNS: () => ({ setAttribute() {}, append() {} }),
      addEventListener() {},
    },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    requestAnimationFrame: (f) => f(),
    setTimeout: (...a) => setTimeout(...a),
    clearTimeout: (id) => clearTimeout(id),
  };
  vm.createContext(ctx);
  vm.runInContext(questionsSrc, ctx);
  vm.runInContext(panelSrc, ctx);
  RV.adoptAnswers(answers);
  RV.buildDecide();
  const menu = () => calls.menus[calls.menus.length - 1];
  return { RV, calls, nodes, storage, menu, attrs, panelOpen: () => classes.has('open'), tap: (value) => menu().onDecide(value) };
}

const flush = () => new Promise((r) => setImmediate(r));
// Values made inside the vm context have that context's prototypes; compare them as plain data.
const plain = (v) => JSON.parse(JSON.stringify(v));

test('the menu lists the four decisions, Reject not armed', () => {
  const { menu } = page();
  assert.deepEqual(plain(menu().decisions.map(([v]) => v)), ['approved', 'approved_with_note', 'changes_requested', 'rejected']);
  assert.deepEqual(plain(menu().decisions.map(([, l]) => l)), ['Approve', 'Approve with note', 'Send feedback', 'Reject']);
  assert.equal(menu().armed, false);
  assert.equal(menu().busy, false);
});

test('tapping Approve sends it at once and tells the iOS app', async () => {
  const { calls, tap } = page();
  tap('approved');
  await flush();
  assert.equal(calls.api.length, 1);
  assert.deepEqual(plain(calls.api[0]), { method: 'POST', url: '/api/reviews/9/decision', body: { decision: 'approved', note: '', source: 'ios', seen: [] } });
  assert.equal(calls.posted.length, 1);
  assert.equal(calls.posted[0].type, 'decided');
  assert.equal(calls.posted[0].decision, 'approved');
  assert.equal(calls.refreshed, 1);
});

test('the menu is busy while the decision is in flight', async () => {
  const { calls, tap, RV } = page();
  tap('approved');
  assert.equal(calls.menus[calls.menus.length - 1].busy, true);
  assert.equal(RV.deciding(), true);
  tap('approved'); // a second tap while busy does nothing
  await flush();
  assert.equal(calls.api.length, 1);
  assert.equal(calls.menus[calls.menus.length - 1].busy, false);
  assert.equal(RV.deciding(), false);
});

for (const [decision, toast] of [
  ['changes_requested', 'Add a note, or select text to comment on, first.'],
  ['approved_with_note', 'Add a note first.'],
]) {
  test(`${decision} needs a note or an annotation`, async () => {
    const empty = page();
    empty.tap(decision);
    await flush();
    assert.equal(empty.calls.api.length, 0);
    assert.deepEqual(empty.calls.toasts, [toast]);
    assert.equal(empty.panelOpen(), true, 'the comments panel opens');
    assert.equal(empty.nodes['#drawer'].scrollTop, 0, 'scrolled to the note at its top');
    assert.equal(empty.nodes['#note'].focused, true);

    const noted = page({ note: '  fix the intro  ' });
    noted.tap(decision);
    await flush();
    assert.equal(noted.calls.api.length, 1);
    assert.equal(noted.calls.api[0].body.note, 'fix the intro');

    const annotated = page({ annotations: [{ id: 1 }] });
    annotated.tap(decision);
    await flush();
    assert.equal(annotated.calls.api.length, 1);
  });
}

test('Reject takes two taps on its item', async () => {
  const { calls, tap, menu } = page();
  tap('rejected');
  await flush();
  assert.equal(calls.api.length, 0);
  assert.equal(menu().armed, true);
  tap('rejected');
  await flush();
  assert.equal(calls.api.length, 1);
  assert.equal(calls.api[0].body.decision, 'rejected');
  assert.equal(calls.posted[0].decision, 'rejected');
});

test('an armed Reject disarms after 4 s', (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { calls, tap, menu } = page();
  tap('rejected');
  assert.equal(menu().armed, true);
  t.mock.timers.tick(3999);
  assert.equal(menu().armed, true);
  t.mock.timers.tick(1);
  assert.equal(menu().armed, false);
  tap('rejected'); // arms again instead of sending
  assert.equal(calls.api.length, 0);
  assert.equal(menu().armed, true);
});

test('closing the menu disarms Reject', () => {
  const { calls, tap, menu } = page();
  tap('rejected');
  menu().onClose();
  assert.equal(menu().armed, false);
  tap('rejected');
  assert.equal(calls.api.length, 0);
});

test('an already decided review is reported, not posted to the app', async () => {
  const { calls, tap } = page({ response: { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'rejected' } } });
  tap('approved');
  await flush();
  assert.deepEqual(calls.toasts, ['This review was already decided. Your decision was not sent.']);
  assert.equal(calls.posted.length, 0);
});

// Deciding ends the review: its note, scroll and composer draft are not needed again. When
// someone else decided first, what was typed here was never sent, so it must survive (R1).
for (const [name, response, left] of [
  ['this decision', undefined, ['rv:10:note']],
  ['a decision made elsewhere', { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'rejected' } },
    ['rv:9:note', 'rv:9:v1:scroll', 'rv:9:editor', 'rv:10:note']],
]) {
  test(`what is kept for the review after ${name}`, async () => {
    const storage = memory();
    const kept = Drafts.create(storage);
    kept.saveNote(9, { text: 'ship it', open: true });
    kept.saveScroll(9, 1, { block: 'b3', frac: 0.25 });
    kept.saveEditor(9, { kind: 'comment', anchor: { start_block: 'b1', end_block: 'b1' }, text: 'half a thought' });
    kept.saveNote(10, { text: 'another review', open: true });
    const { tap } = page({ storage, response });
    tap('approved');
    await flush();
    assert.deepEqual([...storage.map.keys()], left);
  });
}

test('the decision names the comments on screen', async () => { // R4
  const { calls, tap } = page({ annotations: [{ id: 4, updated_at: 't4', body: 'x' }] });
  tap('approved');
  await flush();
  assert.deepEqual(plain(calls.api[0].body.seen), [{ id: 4, updated_at: 't4' }]);
});

test('a decision that missed a comment shows it instead', async () => { // R4
  const storage = memory();
  Drafts.create(storage).saveNote(9, { text: 'my note', open: true });
  const review = { id: 9, status: 'open', annotations: [{ id: 4 }, { id: 5 }] };
  const { calls, tap, RV } = page({ storage, response: { ok: false, status: 409, data: { code: 'stale', review } } });
  RV.adopt = (r) => { RV.state.review = r; RV.state.annotations = r.annotations; };
  tap('approved');
  await flush();
  assert.equal(RV.state.annotations.length, 2);
  assert.equal(RV.isOpen(), true);
  assert.equal(calls.posted.length, 0);
  assert.match(calls.toasts[0], /changed on another device/);
  assert.ok(storage.getItem('rv:9:note'));
});

const openBox = () => ({ hidden: false, replaceChildren() {} });
const typed = { kind: 'comment', anchor: { start_block: 'b1', end_block: 'b1' }, text: 'half a thought' };

for (const [name, composer, orphanEditor, toast] of [
  ['an open composer', openBox(), false, 'Save or discard your comment first.'],
  ['a comment in the unsent box', { hidden: true }, true, 'Discard the unsaved comment at the top of the page first.'],
]) {
  test(`no decision is sent over ${name}`, async () => {
    const storage = memory();
    Drafts.create(storage).saveEditor(9, typed);
    const { RV, calls, tap, menu } = page({ storage, composer });
    RV.state.orphanEditor = orphanEditor;
    tap('rejected');
    tap('approved');
    await flush();
    assert.equal(menu().armed, false);
    assert.equal(calls.api.length, 0);
    assert.equal(calls.toasts[0], toast);
    assert.ok(storage.getItem('rv:9:editor'));
  });
}

test('a composer opened while an already made decision is on its way is hidden, its text kept', async () => {
  const storage = memory();
  const composer = { hidden: true, replaceChildren() {} };
  const { tap } = page({ storage, composer, response: { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'rejected' } } });
  tap('approved');
  composer.hidden = false;
  Drafts.create(storage).saveEditor(9, typed);
  await flush();
  assert.equal(composer.hidden, true);
  assert.ok(storage.getItem('rv:9:editor'));
});

test('a failed decision keeps the note', async () => {
  const storage = memory();
  Drafts.create(storage).saveNote(9, { text: 'ship it', open: true });
  const { tap } = page({ storage, response: { ok: false, status: 500, data: { error: 'boom' } } });
  tap('approved');
  await flush();
  assert.ok(storage.getItem('rv:9:note'));
});

test('the kept note is put back, once, when the footer first renders', () => {
  const storage = memory();
  Drafts.create(storage).saveNote(9, { text: 'kept text', open: true });
  const { RV, nodes, panelOpen } = page({ storage });
  RV.renderDecide();
  assert.equal(nodes['#note'].value, 'kept text');
  assert.equal(panelOpen(), false, 'the panel does not pop open on load');
  nodes['#note'].value = 'typed since';
  RV.renderDecide();
  assert.equal(nodes['#note'].value, 'typed since');
});

test('the summary button shows the count, the latest quote and a dot for a written note', () => {
  const annotations = [
    { id: 4, kind: 'comment', start_block: 'b2', start_offset: 0, quote: 'second para', body: 'x' },
    { id: 7, kind: 'deletion', start_block: 'b1', start_offset: 3, quote: 'drop   this' },
  ];
  const { RV, nodes, attrs } = page({ annotations });
  RV.renderDecide();
  assert.equal(nodes['.cs-count'].textContent, '2 comments');
  assert.equal(nodes['.cs-preview'].textContent, 'Delete “drop this”');
  assert.equal(nodes['.note-dot'].hidden, true);

  RV.state.annotations = [];
  nodes['#note'].value = 'please tighten';
  RV.renderDecide();
  assert.equal(nodes['.cs-count'].textContent, 'No comments yet');
  assert.equal(nodes['.note-dot'].hidden, false);
  assert.match(attrs['aria-label'], /note written/);
});

test('tapping the summary button opens and closes the sheet', () => {
  const { RV, panelOpen } = page();
  RV.togglePanel();
  assert.equal(panelOpen(), true);
  RV.togglePanel();
  assert.equal(panelOpen(), false);
  RV.focusNote();
  assert.equal(panelOpen(), true);
  RV.closePanel();
  assert.equal(panelOpen(), false);
});

for (const [sent, stored] of [['approved', 'approved_with_note'], ['approved_with_note', 'approved_with_note'], ['changes_requested', 'changes_requested']]) {
  test(`${sent}: finding it already stored after a lost reply is success`, async () => {
    const storage = memory();
    Drafts.create(storage).saveNote(9, { text: 'ship it', open: false });
    const { calls, tap } = page({ note: 'ship it', storage, response: { ok: false, status: 409, data: { id: 9, status: 'decided', decision: stored, note: 'ship it' } } });
    tap(sent);
    await flush();
    assert.deepEqual(calls.toasts, []);
    assert.equal(calls.posted.length, 1);
    assert.equal(storage.getItem('rv:9:note'), null);
  });
}

test('a note typed while the decision is on its way is kept', async () => {
  const storage = memory();
  const { calls, tap, nodes } = page({ note: 'ship it', storage });
  tap('approved');
  nodes['#note'].value = 'ship it, and one more thing';
  await flush();
  assert.equal(Drafts.create(storage).loadNote(9).text, 'ship it, and one more thing');
  assert.equal(calls.refreshed, 1, 'the unsent box is drawn');
});

// --- questions (web/questions.js) ---
const question = (id) => ({ id, kind: 'question' });

test('an answer alone is enough to send feedback, and blocks without one are not', async () => {
  const none = page({ blocks: [question('b1')] });
  none.tap('changes_requested');
  await flush();
  assert.equal(none.calls.api.length, 0);
  assert.deepEqual(none.calls.toasts, ['Answer a question, add a note or comment on some text first.']);

  const one = page({ blocks: [question('b1')], answers: [{ block: 'b1', selected: [0] }] });
  one.tap('changes_requested');
  await flush();
  assert.equal(one.calls.api.length, 1);
});

test('the decision waits for a pick that is still being saved', async () => {
  let release;
  const p = page({
    blocks: [question('b1')],
    api: (method) => (method === 'PUT' ? new Promise((r) => { release = () => r({ ok: true, status: 200, data: {} }); }) : null),
  });
  p.RV.pick('b1', [1]);
  p.tap('changes_requested');
  await flush();
  assert.deepEqual(p.calls.api.map((c) => c.method), ['PUT']);
  assert.deepEqual(plain(p.calls.api[0].body), { selected: [1], source: 'ios' });
  assert.equal(p.calls.api[0].url, '/api/reviews/9/answers/b1');
  release();
  await flush();
  assert.deepEqual(p.calls.api.map((c) => c.method), ['PUT', 'POST']);
});

test('a pick that fails to save is undone and holds the decision back once', async () => {
  const p = page({
    blocks: [question('b1')], answers: [{ block: 'b1', selected: [0] }],
    api: (method) => (method === 'PUT' ? { ok: false, status: 0, data: {} } : null),
  });
  p.RV.pick('b1', [1]);
  p.tap('approved');
  await flush();
  assert.deepEqual(p.calls.api.map((c) => c.method), ['PUT'], 'no decision without the pick');
  assert.deepEqual(plain(p.RV.state.answers), [{ block: 'b1', selected: [0] }]);
  p.tap('approved');
  await flush();
  assert.equal(p.calls.api.length, 2, 'the next tap decides');
});

test('an old failed save does not undo a newer pick', async () => {
  let n = 0;
  const p = page({ blocks: [question('b1')], api: (method) => (method === 'PUT' && ++n === 1 ? { ok: false, status: 0 } : null) });
  p.RV.pick('b1', [0]);
  p.RV.pick('b1', [2]);
  assert.equal(await p.RV.answersSaved(), true);
  assert.deepEqual(plain(p.RV.state.answers), [{ block: 'b1', selected: [2] }]);
});

test('tapping a comment on a picture scrolls to the picture', () => {
  const { RV } = page();
  const seen = [];
  const button = (aids) => ({
    dataset: { aids }, scrollIntoView: () => seen.push(aids), classList: { add: () => seen.push('pulse'), remove() {} },
  });
  RV.$$ = (sel) => (sel === '#doc .img-btn' ? [button('3'), button('4 12')] : []);
  RV.focusAnnotation(12);
  RV.focusAnnotation(1); // part of 12, not the same comment: nothing
  assert.deepEqual(seen, ['4 12', 'pulse']);
});

// --- text edited in place (web/edit.js) ---
test('the decision waits for the edit, then names it among what was seen', async () => {
  const p = page();
  let release;
  let waiting = true;
  p.RV.editsPending = () => waiting;
  p.RV.saveEdits = () => new Promise((r) => {
    release = () => { waiting = false; p.RV.state.annotations = [{ id: 7, kind: 'edit', updated_at: 't7' }]; r(true); };
  });
  p.tap('changes_requested');
  await flush();
  assert.equal(p.RV.deciding(), true, 'the menu is busy and no edit can start');
  assert.equal(p.calls.api.length, 0);
  release();
  await flush();
  assert.equal(p.calls.api.length, 1, 'an edit alone is enough to send feedback');
  assert.deepEqual(plain(p.calls.api[0].body.seen), [{ id: 7, updated_at: 't7' }]);
});

test('no decision is sent when the edit could not be saved', async () => {
  const p = page({ note: 'ship it' });
  p.RV.editsPending = () => true;
  p.RV.saveEdits = async () => false;
  p.tap('approved');
  await flush();
  assert.equal(p.calls.api.length, 0);
  assert.equal(p.RV.deciding(), false);
});

test('a decision waits for text not saved yet, and is not sent without it', async () => {
  for (const saved of [false, true]) {
    const { RV, calls, tap, menu } = page();
    let answer;
    RV.editsPending = () => true;
    RV.saveEdits = () => new Promise((r) => { answer = r; });
    tap('approved');
    await flush();
    assert.equal(menu().busy, true);
    assert.equal(calls.api.length, 0);
    answer(saved);
    await flush();
    assert.equal(calls.api.length, saved ? 1 : 0);
    assert.equal(menu().busy, false);
  }
});

test('saving the text throwing sends no decision and leaves the menu usable', async () => {
  const { RV, calls, tap, menu } = page();
  RV.editsPending = () => true;
  RV.saveEdits = async () => { throw new Error('boom'); };
  tap('approved');
  await flush();
  assert.equal(calls.api.length, 0);
  assert.equal(menu().busy, false);
  assert.equal(calls.toasts.length, 1);
});
