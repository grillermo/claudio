'use strict';
// Runs RV.api (web/doc.js) against a stub fetch.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.join(__dirname, '../web/doc.js'), 'utf8');

function api(status, text) {
  const window = { RVDrafts: { create: () => ({}) } };
  const fetch = async () => ({ ok: status < 300, status, text });
  vm.runInNewContext(src, { window, document: {}, fetch });
  return window.RV.api('GET', '/x');
}

test('a reply cut off mid-body is a network error, not a throw', async () => {
  const res = await api(200, async () => { throw new TypeError('cut'); });
  assert.equal(res.ok, false);
  assert.equal(res.status, 0);
});

test('a 2xx reply that is not JSON is a failed load; an empty 204 is not', async () => {
  for (const body of ['<html>Sign in</html>', '']) {
    const res = await api(200, async () => body);
    assert.equal(res.ok, false);
    assert.equal(res.status, 0);
  }
  assert.equal((await api(204, async () => '')).ok, true);
});

test('a stalled request gives up as a network error', async () => {
  let asked;
  const window = { RVDrafts: { create: () => ({}) } };
  const AbortSignal = { timeout: (ms) => { asked = ms; return 'signal'; } };
  const fetch = async (path, init) => { assert.equal(init.signal, 'signal'); throw new Error('TimeoutError'); };
  vm.runInNewContext(src, { window, document: {}, fetch, AbortSignal });
  assert.equal((await window.RV.api('GET', '/x')).status, 0);
  assert.equal(asked, 60000);
});
