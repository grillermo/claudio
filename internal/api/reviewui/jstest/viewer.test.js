'use strict';
// web/viewer.js (with web/questions.js, whose picks it makes) against a stub page.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const read = (name) => fs.readFileSync(path.join(__dirname, '../web', name), 'utf8');
const questionsSrc = read('questions.js');
const viewerSrc = read('viewer.js');
const flush = () => new Promise((r) => setImmediate(r));

function node(tag, attrs = {}, kids = []) {
  const classes = new Set();
  const on = {};
  const n = {
    tag, attrs: { ...attrs }, kids, id: attrs.id, hidden: !!attrs.hidden, disabled: false, inert: false,
    textContent: attrs.text || '', focused: 0,
    classList: {
      add: (c) => classes.add(c), remove: (c) => classes.delete(c), contains: (c) => classes.has(c),
      toggle: (c) => (classes.has(c) ? classes.delete(c) : classes.add(c)),
    },
    addEventListener: (k, f) => { on[k] = f; },
    click: () => (on.click || attrs.onclick)(),
    setAttribute: (k, v) => { n.attrs[k] = v; },
    getAttribute: (k) => n.attrs[k] ?? null,
    focus: () => { n.focused++; },
  };
  return n;
}

const picture = (n, option, extra = {}) => ({
  block: 'b1', index: 1, n, pos: 0, src: '/img/' + n, alt: 'alt ' + n, caption: 'Option ' + n, option, quote: 'Image ' + n, ...extra,
});

function page({ status = 'open', kind = 'question', type = 'radio', images = [picture(0, 0), picture(1, 1)], answers = [], api } = {}) {
  const calls = { keys: [], commented: [], saved: [] };
  const head = node('header');
  const toast = node('div', { id: 'toast' });
  const body = node('body');
  body.children = [head, toast];
  body.append = (e) => { body.children.push(e); };
  const html = node('html');
  const composer = node('div', { id: 'composer', hidden: true });
  const thumb = node('button');
  const inputs = [0, 1].map((v) => ({ name: 'q-b1', value: String(v), type, checked: false }));
  const list = { images };
  const RV = {
    state: { review: { id: 9, status }, blocks: [{ id: 'b1', kind }], answers: [] },
    el: (tag, attrs, ...kids) => node(tag, attrs || {}, kids),
    $: (sel) => (sel === '#composer' ? composer : sel.startsWith('#doc .img-btn') ? thumb : null),
    $$: () => inputs,
    isOpen: () => RV.state.review.status === 'open',
    imagesOf: (block) => (block === 'b1' ? list.images : []),
    commentImage: (it) => {
      calls.commented.push(it.quote);
      return composer.hidden && !RV.state.orphanEditor && !(RV.deciding && RV.deciding());
    },
    renderSummary() {}, apiError() {},
    api: async (method, url, sent) => { calls.saved.push(sent.selected); return api ? api() : { ok: true, status: 200 }; },
  };
  const document = {
    body, documentElement: html, activeElement: null,
    addEventListener: (type_, fn, capture) => { if (type_ === 'keydown') calls.keys.push({ fn, capture }); },
  };
  const ctx = vm.createContext({ window: { RV }, document });
  vm.runInContext(questionsSrc, ctx);
  vm.runInContext(viewerSrc, ctx);
  RV.adoptAnswers(answers);
  const box = () => body.children.find((e) => e.id === 'viewer');
  const ui = () => {
    const [top, stage, caption, actions] = box().kids;
    const [prev, choose, comment, next] = actions.kids;
    const scroll = stage.kids[0];
    return { close: top.kids[0], scroll, img: scroll.kids[0], caption, prev, choose, comment, next };
  };
  const press = (key, extra = {}) => {
    const e = { key, stopped: false, prevented: false, ...extra };
    e.stopImmediatePropagation = () => { e.stopped = true; };
    e.preventDefault = () => { e.prevented = true; };
    calls.keys[0].fn(e);
    return e;
  };
  return { RV, calls, box, ui, press, head, toast, html, composer, thumb, inputs, list, document };
}

const plain = (v) => JSON.parse(JSON.stringify(v));

test('opening shows the picture over an inert page, and closing gives it back', () => {
  const { RV, box, ui, head, toast, html, thumb } = page();
  assert.equal(RV.viewing(), false);
  RV.openViewer('b1', 0);
  assert.equal(RV.viewing(), true);
  assert.equal(box().hidden, false);
  assert.equal(ui().img.attrs.src, '/img/0');
  assert.equal(ui().caption.textContent, 'Option 0');
  assert.equal(ui().close.focused, 1);
  assert.equal(head.inert, true);
  assert.equal(toast.inert, false);
  assert.equal(html.classList.contains('viewing'), true);
  ui().close.click();
  assert.equal(RV.viewing(), false);
  assert.equal(box().hidden, true);
  assert.equal(head.inert, false);
  assert.equal(html.classList.contains('viewing'), false);
  assert.equal(thumb.focused, 1, 'focus returns to the picture');
});

test('Previous, Next and the arrow keys move between the pictures of a question', () => {
  const { RV, ui, press } = page();
  RV.openViewer('b1', 0);
  assert.equal(ui().prev.disabled, true);
  assert.equal(ui().next.disabled, false);
  ui().next.click();
  assert.equal(ui().img.attrs.src, '/img/1');
  assert.equal(ui().caption.textContent, 'Option 1');
  assert.equal(ui().next.disabled, true);
  press('ArrowRight'); // already the last one
  assert.equal(ui().img.attrs.src, '/img/1');
  assert.equal(press('ArrowLeft').prevented, true);
  assert.equal(ui().img.attrs.src, '/img/0');
});

test('a tap on the picture switches between fit and actual size; another picture starts fitted', () => {
  const { RV, ui } = page();
  RV.openViewer('b1', 0);
  ui().img.click();
  assert.equal(ui().scroll.classList.contains('actual'), true);
  ui().next.click();
  assert.equal(ui().scroll.classList.contains('actual'), false);
});

test('a picture outside a question has only Comment and Close', () => {
  const { RV, ui } = page({ kind: 'paragraph', images: [picture(0, null), picture(1, null)] });
  RV.openViewer('b1', 0);
  assert.deepEqual([ui().prev.hidden, ui().next.hidden, ui().choose.hidden, ui().comment.hidden], [true, true, true, false]);
});

test('after a decision Choose and Comment are hidden', () => {
  const { RV, ui } = page({ status: 'decided' });
  RV.openViewer('b1', 0);
  assert.deepEqual([ui().choose.hidden, ui().comment.hidden, ui().next.hidden], [true, true, false]);
});

test('Choose picks the option on screen, reads Chosen, and clears it when tapped again', async () => {
  const { RV, ui, inputs, calls } = page({ answers: [{ block: 'b1', selected: [0] }] });
  RV.openViewer('b1', 1);
  assert.equal(ui().choose.textContent, 'Choose');
  ui().choose.click();
  assert.equal(ui().choose.textContent, 'Chosen');
  assert.equal(ui().choose.attrs['aria-pressed'], 'true');
  assert.deepEqual(inputs.map((i) => i.checked), [false, true]);
  ui().choose.click();
  assert.equal(ui().choose.textContent, 'Choose');
  assert.deepEqual(inputs.map((i) => i.checked), [false, false]);
  await flush();
  assert.deepEqual(plain(calls.saved), [[1], []]);
});

test('Choose adds to and removes from a checkbox question', async () => {
  const { RV, ui, calls } = page({ type: 'checkbox', answers: [{ block: 'b1', selected: [1] }] });
  RV.openViewer('b1', 0);
  ui().choose.click();
  ui().choose.click();
  await flush();
  assert.deepEqual(plain(calls.saved), [[0, 1], [1]]);
});

test('a pick the server refused is undone in the viewer too', async () => {
  const { RV, ui } = page({ api: () => ({ ok: false, status: 0 }) });
  RV.openViewer('b1', 0);
  ui().choose.click();
  await flush();
  assert.equal(ui().choose.textContent, 'Choose');
});

test('Escape closes only the viewer, and no other shortcut runs while it is open', () => {
  const { RV, press, composer, calls } = page();
  assert.equal(calls.keys[0].capture, true);
  assert.equal(press('Escape').stopped, false, 'closed: the key is the page\'s');
  composer.hidden = false;
  RV.openViewer('b1', 0);
  assert.equal(press('c').stopped, true);
  assert.equal(press('Enter', { metaKey: true }).stopped, true);
  assert.equal(press('Escape').stopped, true);
  assert.equal(RV.viewing(), false);
  assert.equal(composer.hidden, false, 'the comment being written is kept');
});

test('Comment closes the viewer and comments on the picture on screen', () => {
  const { RV, ui, calls } = page();
  RV.openViewer('b1', 1);
  ui().comment.click();
  assert.equal(RV.viewing(), false);
  assert.deepEqual(calls.commented, ['Image 1']);
});

test('with a comment half written the viewer stays open', () => {
  const { RV, ui, calls, composer } = page();
  composer.hidden = false;
  RV.openViewer('b1', 0);
  ui().comment.click();
  assert.equal(RV.viewing(), true);
  assert.deepEqual(calls.commented, ['Image 0']); // web/images.js says why not
});

test('a redraw that drops the picture closes the viewer', () => {
  const { RV, list } = page();
  RV.openViewer('b1', 1);
  list.images = [];
  RV.syncViewer();
  assert.equal(RV.viewing(), false);
});

test('reopening the same picture after actual-size zoom starts fitted', () => {
  const { RV, ui } = page();
  RV.openViewer('b1', 0);
  ui().img.click();
  assert.equal(ui().scroll.classList.contains('actual'), true);
  ui().close.click();
  RV.openViewer('b1', 0);
  assert.equal(ui().scroll.classList.contains('actual'), false);
});

test('with an orphan draft or a decision in flight the viewer stays open on Comment', () => {
  const first = page();
  first.RV.state.orphanEditor = true;
  first.RV.openViewer('b1', 0);
  first.ui().comment.click();
  assert.equal(first.RV.viewing(), true);
  assert.deepEqual(first.calls.commented, ['Image 0']);

  const second = page();
  second.RV.deciding = () => true;
  second.RV.openViewer('b1', 1);
  second.ui().comment.click();
  assert.equal(second.RV.viewing(), true);
  assert.deepEqual(second.calls.commented, ['Image 1']);
});

test('syncViewer hides Choose and Comment when a decision arrives', () => {
  const { RV, ui } = page();
  RV.openViewer('b1', 0);
  assert.deepEqual([ui().choose.hidden, ui().comment.hidden], [false, false]);
  RV.state.review.status = 'decided';
  RV.syncViewer();
  assert.deepEqual([ui().choose.hidden, ui().comment.hidden], [true, true]);
});

test('disabling the focused Next button moves focus to Close', () => {
  const { RV, ui, document } = page();
  RV.openViewer('b1', 0);
  assert.equal(ui().prev.attrs.class, 'btn');
  const before = ui().close.focused;
  document.activeElement = ui().next;
  ui().next.click();
  assert.equal(ui().next.disabled, true);
  assert.equal(ui().close.focused, before + 1);
});
