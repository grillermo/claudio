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
    focus() {},
    setSelectionRange() {},
  };
}

test('saving again after the first copy was deleted elsewhere uses a new key', async () => {
  const m = new Map();
  const drafts = Drafts.create({
    getItem: (k) => m.get(k) ?? null, setItem: (k, v) => { m.set(k, v); }, removeItem: (k) => { m.delete(k); },
  });
  const box = node('div');
  const nodes = { '#composer': box, '#bar': node('div') };
  const posts = [];
  const RV = {
    state: { review: { id: 9 }, annotations: [], source: 'web', drafts },
    anchor: { clip: (s) => s },
    el: (tag, attrs, ...kids) => node(tag, attrs, kids),
    $: (sel) => nodes[sel],
    api: async (method, url, body) => {
      posts.push(body);
      return posts.length === 1 ? { ok: false, status: 404, data: {} } : { ok: true, status: 201, data: { id: 1 } };
    },
    apiError: () => {}, toast: () => {}, refresh: () => {},
  };
  const window = { RV, matchMedia: () => ({ matches: false }) };
  vm.runInNewContext(src, { window, document: { addEventListener() {} }, crypto: globalThis.crypto, setTimeout, clearTimeout });

  RV.compose({ kind: 'comment', anchor: { start_block: 'b1', end_block: 'b1', quote: 'q' }, key: 'old' });
  const ta = box.kids[2];
  ta.value = 'rename it';
  const save = box.kids[3].kids[1];
  await save.fire('click');
  assert.equal(box.hidden, false);
  assert.equal(drafts.loadEditor(9).text, 'rename it');
  assert.notEqual(drafts.loadEditor(9).key, 'old');
  await save.fire('click');
  assert.equal(posts[0].client_key, 'old');
  assert.match(posts[1].client_key, /^[0-9a-f]{32}$/);
  assert.equal(posts[1].body, 'rename it');
  assert.equal(box.hidden, true);
});
