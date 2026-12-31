'use strict';
// Runs web/main.js against a stub page: a fake server (answers), manual timers and listeners.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.join(__dirname, '../web/main.js'), 'utf8');
const questionsSrc = fs.readFileSync(path.join(__dirname, '../web/questions.js'), 'utf8');
const Drafts = require('../web/drafts.js');
const flush = () => new Promise((r) => setImmediate(r));
const OFFLINE = { ok: false, status: 0, data: { error: 'Network error' } };
const review = (over = {}) => ({ ok: true, status: 200, data: { id: 9, version: 1, status: 'open', blocks: [], annotations: [], ...over } });

async function page(first) {
  const p = { answer: first, fatal: null, toasts: [], refreshed: 0, reloads: 0, selected: false, timers: [], on: {} };
  const composer = { hidden: true, replaceChildren() {} };
  const listen = (type, fn) => { (p.on[type] = p.on[type] || []).push(fn); };
  const RV = {
    $: (sel) => (sel === '#composer' ? composer : p.menuOpen && sel === '#decide-menu [aria-expanded="true"]' ? {} : null), $$: () => [],
    state: { drafts: Drafts.create(null), blocks: [], annotations: [], answers: [] },
    api: async () => p.answer,
    toast: (m) => p.toasts.push(m),
    refresh: () => { p.refreshed++; },
    buildDecide() {}, renderSummary() {}, apiError() {}, restoreEditor() {}, closeTransient() {}, closePanel() {},
  };
  const document = {
    hidden: false, documentElement: { classList: { add() {} } }, addEventListener: listen,
    createElement: () => ({}), body: { replaceChildren: (el) => { p.fatal = el.textContent; } },
  };
  const window = {
    RV, RVDrafts: Drafts, scrollY: 0, scrollTo() {}, addEventListener: listen,
    getSelection: () => ({ isCollapsed: !p.selected }),
  };
  const ctx = vm.createContext({
    window, document, URLSearchParams, history: {},
    location: { search: '', pathname: '/r/9', reload: () => { p.reloads++; } },
    setInterval: (fn) => { p.timers.push(fn); }, requestAnimationFrame: (f) => f(),
  });
  vm.runInContext(questionsSrc, ctx);
  vm.runInContext(src, ctx);
  await flush();
  return Object.assign(p, {
    RV, composer, document,
    fire: async (type) => { for (const fn of p.on[type] || []) fn({}); await flush(); },
    tick: async () => { for (const fn of p.timers) fn(); await flush(); },
  });
}

test('coming back offline keeps the page readable', async () => { // R7
  const p = await page(review());
  p.answer = OFFLINE;
  await p.fire('visibilitychange');
  assert.equal(p.fatal, null);
  assert.match(p.toasts[0], /Offline/);
  await p.tick();
  assert.equal(p.toasts.length, 1, 'the poll does not repeat the message');
});

test('a page that could not load opens once the server answers', async () => { // N5
  const p = await page(OFFLINE);
  assert.match(p.fatal, /Could not load/);
  await p.tick();
  assert.equal(p.reloads, 0);
  p.answer = review();
  await p.tick();
  assert.equal(p.reloads, 1);
});

test('a comment made elsewhere appears without leaving the page', async () => { // R4
  const p = await page(review());
  const drawn = p.refreshed;
  p.answer = review({ annotations: [{ id: 4 }] });
  p.composer.hidden = false;
  await p.tick();
  assert.equal(p.refreshed, drawn, 'not while a comment is typed');
  p.composer.hidden = true;
  p.selected = true;
  await p.tick();
  assert.equal(p.refreshed, drawn, 'not while text is selected');
  p.selected = false;
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
  assert.equal(p.RV.state.annotations.length, 1);
  await p.tick();
  assert.equal(p.refreshed, drawn + 1, 'nothing new, nothing redrawn');
});

test('a review decided elsewhere keeps what was typed here', async () => { // R1
  const p = await page(review());
  const cleared = [];
  p.RV.state.drafts.clear = (id) => cleared.push(id);
  p.answer = review({ status: 'decided', decision: 'approved' });
  await p.fire('visibilitychange');
  assert.equal(p.RV.state.review.status, 'decided');
  assert.deepEqual(cleared, []);
});

test('nothing is redrawn under a decision or a dictation', async () => {
  const p = await page(review());
  const drawn = p.refreshed;
  p.answer = review({ status: 'decided', decision: 'approved' });
  p.RV.deciding = () => true;
  await p.tick();
  p.RV.deciding = () => false;
  p.RV.mic = { active: () => true };
  await p.tick();
  assert.equal(p.refreshed, drawn);
  p.RV.mic = { active: () => false };
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
});

test('an answer older than a change made here is dropped', async () => {
  const p = await page(review());
  const drawn = p.refreshed;
  let answer;
  p.RV.api = () => new Promise((r) => { answer = r; });
  await p.tick();
  p.RV.state.annotations = [{ id: 7 }]; // saved while the request was out
  answer(review());
  await flush();
  assert.equal(p.refreshed, drawn);
  assert.equal(p.RV.state.annotations.length, 1);
});

test('the same comments in another order are not news', async () => {
  const p = await page(review({ annotations: [{ id: 1 }, { id: 2 }] }));
  const drawn = p.refreshed;
  p.answer = review({ annotations: [{ id: 2 }, { id: 1 }] });
  await p.tick();
  assert.equal(p.refreshed, drawn);
});

test('a review deleted while on screen keeps the page, and says so once', async () => {
  const p = await page(review());
  p.answer = { ok: false, status: 404, data: {} };
  await p.tick();
  await p.tick();
  assert.equal(p.fatal, null);
  assert.equal(p.toasts.length, 1);
  assert.match(p.toasts[0], /deleted/);
});

test('nothing is redrawn under an open Decide menu, and news from elsewhere is announced', async () => {
  const p = await page(review());
  const drawn = p.refreshed;
  p.answer = review({ annotations: [{ id: 4 }] });
  p.menuOpen = true;
  await p.tick();
  assert.equal(p.refreshed, drawn);
  p.menuOpen = false;
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
  assert.deepEqual(p.toasts, ['Comments changed on another device.']);
});

test('an answer picked elsewhere appears, and is announced', async () => {
  const p = await page(review({ answers: [{ block: 'b1', selected: [0] }] }));
  const drawn = p.refreshed;
  await p.tick();
  assert.equal(p.refreshed, drawn, 'the same answer is not news');
  p.answer = review({ answers: [{ block: 'b1', selected: [1] }] });
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
  assert.deepEqual(p.toasts, ['Answers changed on another device.']);
});

test('the poll does not undo a pick still being saved', async () => {
  const p = await page(review());
  const drawn = p.refreshed;
  let save;
  p.RV.api = (method) => (method === 'PUT' ? new Promise((r) => { save = r; }) : Promise.resolve(review()));
  p.RV.pick('b1', [1]);
  await p.tick();
  assert.equal(p.refreshed, drawn);
  assert.equal(p.RV.state.answers.length, 1);
  save({ ok: true, status: 200, data: {} });
  await flush();
  assert.equal(p.RV.answersPending(), false);
});

test('the poll leaves a lost pick for the decision to notice', async () => {
  const p = await page(review());
  p.RV.api = async (method) => (method === 'PUT' ? OFFLINE : review());
  p.RV.pick('b1', [1]);
  await flush();
  await p.tick();
  assert.equal(await p.RV.answersSaved(), false);
});

test('nothing is redrawn while text is edited or its save is on the way', async () => {
  const p = await page(review());
  const drawn = p.refreshed;
  p.answer = review({ annotations: [{ id: 4, kind: 'edit' }] });
  p.RV.editsPending = () => true;
  await p.tick();
  assert.equal(p.refreshed, drawn);
  p.RV.editsPending = () => false;
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
  assert.deepEqual(p.toasts, ['Edits changed on another device.']);
});

test('keys typed in the text are not shortcuts', async () => {
  const p = await page(review());
  const did = [];
  p.RV.actOnSelection = (kind) => did.push(kind);
  p.RV.decide = (d) => did.push(d);
  const key = (over, target) => p.on.keydown.forEach((fn) => fn({ target, preventDefault() {}, ...over }));
  key({ key: 'c' }, { tagName: 'P', isContentEditable: true });
  key({ key: 'Enter', metaKey: true }, { tagName: 'P', isContentEditable: true });
  assert.deepEqual(did, []);
  key({ key: 'c' }, { tagName: 'BODY' });
  assert.deepEqual(did, ['comment']);
});

test('nothing is redrawn while a picture is open in the viewer', async () => {
  const p = await page(review());
  const drawn = p.refreshed;
  p.answer = review({ annotations: [{ id: 4 }] });
  p.RV.viewing = () => true;
  await p.tick();
  assert.equal(p.refreshed, drawn);
  p.RV.viewing = () => false;
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
});
