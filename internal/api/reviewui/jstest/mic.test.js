'use strict';
// Runs web/mic.js (the footer mic's controller) against a stub page and a stub app: presses go
// in as pointer events, the app's calls come back through window.RVMic, and these tests check
// the messages posted and the text of the field.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const dictateSrc = fs.readFileSync(path.join(__dirname, '../web/dictate.js'), 'utf8');
const micSrc = fs.readFileSync(path.join(__dirname, '../web/mic.js'), 'utf8');
const plain = (v) => JSON.parse(JSON.stringify(v));

function listeners() {
  const map = {};
  return {
    map,
    addEventListener(type, fn) { (map[type] = map[type] || []).push(fn); },
    removeEventListener(type, fn) { map[type] = (map[type] || []).filter((f) => f !== fn); },
    fire(type, e = {}) { for (const fn of map[type] || []) fn({ preventDefault() {}, target: this, ...e }); },
  };
}

function textarea(doc, id, value = '') {
  const l = listeners();
  const t = {
    tagName: 'TEXTAREA', id, value, isConnected: true, selectionStart: 0, selectionEnd: 0,
    ...l,
    focus() { doc.activeElement = t; },
    setSelectionRange(s, e) { t.selectionStart = s; t.selectionEnd = e; },
    closest: (sel) => (sel === '#composer' && t.inComposer ? {} : null),
    dispatchEvent(e) { for (const fn of l.map[e.type] || []) fn({ type: e.type, target: t }); },
  };
  t.fire = l.fire.bind(t);
  return t;
}

function page({ ios = true, app = true, note = '' } = {}) {
  let clock = 1000;
  const timers = [];
  const posted = [];
  const toasts = [];
  const docL = listeners();
  const doc = { ...docL, activeElement: null, hidden: false, createElementNS: () => ({ setAttribute() {}, append() {} }) };
  const noteTa = textarea(doc, 'note', note);
  const composer = { hidden: true, ta: null };
  let panelOpened = 0;
  const RV = {
    state: { ios },
    el: (tag, attrs) => {
      const l = listeners();
      const b = {
        tag, attrs: { ...attrs }, dataset: {}, children: [], ...l,
        setAttribute(k, v) { b.attrs[k] = v; },
        replaceChildren(...k) { b.children = k; },
        getBoundingClientRect: () => ({ left: 0, top: 0, right: 48, bottom: 48 }),
        setPointerCapture() {},
      };
      b.fire = l.fire.bind(b);
      return b;
    },
    $: (sel, root) => {
      if (root) return root === composer ? composer.ta : null;
      if (sel === '#note') return noteTa;
      if (sel === '#composer') return composer;
      return null;
    },
    focusNote: () => { panelOpened++; noteTa.focus(); },
    toast: (m) => toasts.push(m),
  };
  const window = { RV, addEventListener() {}, RVDictate: null };
  if (app) window.webkit = { messageHandlers: { claudio: { postMessage: (m) => posted.push(plain(m)) } } };
  const ctx = {
    window, document: doc,
    Event: class { constructor(type) { this.type = type; } },
    performance: { now: () => clock },
    setTimeout: (fn, ms) => { timers.push(fn); return timers.length; },
    clearTimeout() {},
  };
  vm.runInNewContext(dictateSrc, ctx);
  vm.runInNewContext(micSrc, ctx);
  const button = RV.micButton();
  const press = (ms, { inside = true } = {}) => {
    button.fire('pointerdown', { button: 0, pointerId: 1 });
    clock += ms;
    if (!inside) button.fire('pointermove', { pointerId: 1, clientX: 200, clientY: -40 });
    button.fire('pointerup', { pointerId: 1, clientX: inside ? 10 : 200, clientY: inside ? 10 : -40 });
    clock += 1000; // well past the click that follows a press
  };
  const openComposer = (value = '') => {
    composer.hidden = false;
    composer.ta = textarea(doc, '', value);
    composer.ta.inComposer = true;
    return composer.ta;
  };
  return { RV, window, doc, button, posted, toasts, note: noteTa, press, openComposer, panelOpened: () => panelOpened, tick: (ms) => { clock += ms; } };
}

test('no button outside the app', () => {
  assert.equal(page({ ios: false }).button, null);
  assert.equal(page({ app: false }).button, null);
});

test('the button starts idle with an accessible label', () => {
  const { button } = page();
  assert.equal(button.dataset.state, 'idle');
  assert.equal(button.attrs['aria-label'], 'Dictate');
  assert.equal(button.attrs.id, 'mic');
});

test('with nothing focused, a tap opens the panel and dictates into the note', () => {
  const p = page({ note: 'Draft' });
  p.press(80);
  assert.equal(p.panelOpened(), 1);
  assert.deepEqual(p.posted, [{ type: 'mic.start', session: 1, text: 'Draft' }]);
  assert.equal(p.button.dataset.state, 'starting');
  p.window.RVMic.started(1);
  assert.equal(p.button.dataset.state, 'recording');
  assert.equal(p.button.attrs['aria-pressed'], 'true');
});

test('the focused comment box is the target', () => {
  const p = page();
  const ta = p.openComposer('Nice');
  ta.focus();
  p.press(80);
  assert.equal(p.panelOpened(), 0);
  assert.deepEqual(p.posted[0], { type: 'mic.start', session: 1, text: 'Nice' });
  p.window.RVMic.started(1);
  p.window.RVMic.apply(1, 'Nice', 'Nice and clear');
  assert.equal(ta.value, 'Nice and clear');
  assert.equal(p.note.value, '');
});

test('an open comment box wins over the note when nothing has focus', () => {
  const p = page();
  const ta = p.openComposer('');
  p.press(80);
  assert.equal(p.doc.activeElement, ta);
  assert.equal(p.panelOpened(), 0);
});

test('writes append at the end, fire input, and keep typing made meanwhile', () => {
  const p = page({ note: 'Draft' });
  let inputs = 0;
  p.note.addEventListener('input', () => { inputs++; });
  p.press(80);
  p.window.RVMic.started(1);
  p.window.RVMic.apply(1, 'Draft', 'Draft ship');
  assert.equal(p.note.value, 'Draft ship');
  assert.equal(inputs, 1);
  assert.equal(p.posted.length, 1, 'our own write is not reported back as typing');
  // The user types; the app hears about it.
  p.note.value = 'Draft! ship';
  p.note.fire('input');
  assert.deepEqual(p.posted[1], { type: 'mic.text', session: 1, text: 'Draft! ship' });
  // A write based on the older text still keeps the typing.
  p.window.RVMic.apply(1, 'Draft ship', 'Draft ship it');
  assert.equal(p.note.value, 'Draft! ship it');
});

test('a second tap stops, then the last words land and it ends', () => {
  const p = page();
  p.press(80);
  p.window.RVMic.started(1);
  p.press(80);
  assert.deepEqual(p.posted[1], { type: 'mic.stop', session: 1 });
  assert.equal(p.button.dataset.state, 'finishing');
  p.window.RVMic.apply(1, '', 'all of it');
  assert.equal(p.note.value, 'all of it');
  p.window.RVMic.finished(1);
  assert.equal(p.button.dataset.state, 'idle');
  // Late calls for an ended recording are dropped.
  p.window.RVMic.apply(1, 'all of it', 'all of it again');
  assert.equal(p.note.value, 'all of it');
});

test('a hold cancels: the note goes back to what it was, the app is told', () => {
  const p = page({ note: 'Draft' });
  p.press(80);
  p.window.RVMic.started(1);
  p.window.RVMic.apply(1, 'Draft', 'Draft some words');
  p.press(700);
  assert.deepEqual(p.posted[1], { type: 'mic.cancel', session: 1 });
  assert.equal(p.note.value, 'Draft');
  assert.equal(p.button.dataset.state, 'idle');
  assert.ok(p.toasts.includes('Dictation discarded.'));
  // A write that was already on its way is ignored.
  p.window.RVMic.apply(1, 'Draft some words', 'Draft some words more');
  assert.equal(p.note.value, 'Draft');
});

test('a hold slid off the button before letting go keeps recording', () => {
  const p = page();
  p.press(80);
  p.window.RVMic.started(1);
  p.press(900, { inside: false });
  assert.equal(p.posted.length, 1, 'nothing sent');
  assert.equal(p.button.dataset.state, 'recording');
});

test('while held long enough the button shows it will discard', () => {
  const p = page();
  p.press(80);
  p.window.RVMic.started(1);
  p.button.fire('pointerdown', { button: 0, pointerId: 1 });
  p.tick(600);
  p.button.fire('pointermove', { pointerId: 1, clientX: 10, clientY: 10 });
  assert.equal(p.button.dataset.state, 'arming');
  assert.match(p.button.attrs['aria-label'], /Release to discard/);
  p.button.fire('pointermove', { pointerId: 1, clientX: 200, clientY: 10 });
  assert.equal(p.button.dataset.state, 'recording', 'slid off: no longer armed');
});

test('a keyboard or VoiceOver click is a tap; the click after a press is not', () => {
  const p = page();
  p.button.fire('click');
  assert.equal(p.posted.length, 1);
  assert.equal(p.posted[0].type, 'mic.start');
  p.window.RVMic.started(1);
  p.button.fire('pointerdown', { button: 0, pointerId: 1 });
  p.button.fire('pointerup', { pointerId: 1, clientX: 10, clientY: 10 });
  p.button.fire('click');
  assert.deepEqual(p.posted.map((m) => m.type), ['mic.start', 'mic.stop']);
});

test('a failure ends the recording and shows why', () => {
  const p = page();
  p.press(80);
  p.window.RVMic.failed(1, 'Microphone access is off.');
  assert.equal(p.button.dataset.state, 'idle');
  assert.ok(p.toasts.includes('Microphone access is off.'));
});

test('settle stops a recording and waits for its last words', async () => {
  const p = page();
  await p.RV.mic.settle(); // idle: at once
  p.press(80);
  p.window.RVMic.started(1);
  let done = false;
  const wait = p.RV.mic.settle().then(() => { done = true; });
  assert.deepEqual(p.posted[1], { type: 'mic.stop', session: 1 });
  await Promise.resolve();
  assert.equal(done, false);
  p.window.RVMic.finished(1);
  await wait;
  assert.equal(done, true);
  assert.equal(p.RV.mic.active(), false);
});

test('a closed comment box stops dictation into it', () => {
  const p = page();
  const ta = p.openComposer('');
  ta.focus();
  p.press(80);
  p.window.RVMic.started(1);
  ta.isConnected = false;
  p.window.RVMic.apply(1, '', 'words');
  assert.deepEqual(p.posted[1], { type: 'mic.cancel', session: 1 });
  assert.equal(p.button.dataset.state, 'idle');
});

test('the next recording has a new session', () => {
  const p = page();
  p.press(80);
  p.window.RVMic.started(1);
  p.press(80);
  p.window.RVMic.finished(1);
  p.press(80);
  assert.deepEqual(p.posted[2], { type: 'mic.start', session: 2, text: '' });
});

test('dictation does not start on a read-only box (a comment being sent)', () => {
  const p = page();
  const ta = p.openComposer('x');
  ta.readOnly = true;
  ta.focus();
  p.press(80);
  assert.equal(p.posted.length, 0);
  assert.equal(p.RV.mic.active(), false);
});
