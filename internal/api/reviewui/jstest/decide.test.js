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

function page({ note = '', annotations = [], response } = {}) {
  const calls = { api: [], toasts: [], posted: [], refreshed: 0, menus: [] };
  const nodes = {
    '#decide': { hidden: false, offsetHeight: 64, replaceChildren() {} },
    '#note': { value: note, hidden: true, focused: false, focus() { this.focused = true; } },
    '#decide-menu': {},
  };
  const RV = {
    state: { review: { id: 9, status: 'open' }, annotations, source: 'ios' },
    el: (tag, attrs) => ({ tag, attrs, addEventListener() {} }),
    $: (sel) => nodes[sel] || null,
    $$: () => [],
    isOpen: () => RV.state.review.status === 'open',
    toast: (msg) => calls.toasts.push(msg),
    api: async (method, url, body) => {
      calls.api.push({ method, url, body });
      return response || { ok: true, status: 200, data: { id: 9, status: 'decided', decision: body.decision } };
    },
    apiError: () => {},
    refresh: () => { calls.refreshed++; },
  };
  const window = {
    RV,
    RVReact: { renderDecisionMenu: (el, props) => calls.menus.push(props) },
    webkit: { messageHandlers: { claudio: { postMessage: (m) => calls.posted.push(m) } } },
  };
  const ctx = {
    window, location: { search: '' },
    document: { documentElement: { style: { setProperty() {} } } },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    requestAnimationFrame: (f) => f(),
    setTimeout: (...a) => setTimeout(...a),
    clearTimeout: (id) => clearTimeout(id),
  };
  vm.runInNewContext(panelSrc, ctx);
  RV.buildDecide();
  const menu = () => calls.menus[calls.menus.length - 1];
  return { RV, calls, nodes, menu, tap: (value) => menu().onDecide(value) };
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
  assert.deepEqual(plain(calls.api[0]), { method: 'POST', url: '/api/reviews/9/decision', body: { decision: 'approved', note: '', source: 'ios' } });
  assert.equal(calls.posted.length, 1);
  assert.equal(calls.posted[0].type, 'decided');
  assert.equal(calls.posted[0].decision, 'approved');
  assert.equal(calls.refreshed, 1);
});

test('the menu is busy while the decision is in flight', async () => {
  const { calls, tap } = page();
  tap('approved');
  assert.equal(calls.menus[calls.menus.length - 1].busy, true);
  tap('approved'); // a second tap while busy does nothing
  await flush();
  assert.equal(calls.api.length, 1);
  assert.equal(calls.menus[calls.menus.length - 1].busy, false);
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
    assert.equal(empty.nodes['#note'].hidden, false);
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
  const { calls, tap } = page({ response: { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'approved' } } });
  tap('approved');
  await flush();
  assert.deepEqual(calls.toasts, ['This review was already decided.']);
  assert.equal(calls.posted.length, 0);
});
