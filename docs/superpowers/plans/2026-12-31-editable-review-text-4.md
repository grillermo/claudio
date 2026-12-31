# Editable Review Text, Plan 4 of 4: The Review Page

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In an open document review, tap a paragraph, title, list, quote, table cell or code block, type in the formatted text, and tap outside to save it, with only the caret showing.

**Architecture:** A new `web/edit.js` makes the tapped element `contenteditable`, as blogllermo's `edit()` does, and sends its HTML to `PUT /api/reviews/{id}/edits/{block}`. A small queue with no DOM sends saves one at a time and keeps what was not saved; a decision waits for it. `doc.js` learns to redraw one block in place, and highlights follow their quote when the text around them changed.

**Tech Stack:** Plain JavaScript (deferred scripts, no build step), `node --test`, Go (`embed`, `net/http`) for the asset server and the dev server.

**Spec:** `docs/superpowers/specs/2026-12-31-editable-review-text-design.md`, sections 4, 5 ("In the page", "Comments on edited text"), 6 ("Deciding while editing or saving"), 7 (the `internal/api/reviewui/web` row) and 8. Picture: `docs/superpowers/specs/images/editable-review-text/in-place.png`.

---

## Before you start

**Plans 1, 2 and 3 must be merged.** Check:

```bash
go doc ./internal/review ConvertEdit; go doc ./internal/review RenderEditedBlock; go doc ./internal/review Source; go doc ./internal/review KindEdit; go doc ./internal/review ErrUnconvertible
grep -n 'edits/{block}' internal/api/reviews.go
grep -n 'json:"editable' internal/model/review.go
ls internal/reviewfile
```

Expected: the five names exist, the route is there, `Review` has `editable`, and `internal/reviewfile` exists. If something is missing, stop. The page must come last: no edit may be made before it can reach the file.

The expected signatures, used only by the dev server (Task 6):

```go
func ConvertEdit(content, blockMarkdown, html string, cell *int) (string, error)
func RenderEditedBlock(content, id, markdown string, stored map[string]ImageSource) (Block, error)
func Source(src string, first, last int) string
```

If plan 1 or 2 was merged with other names, adapt `devserver/edits.go`, not their code.

**All the code below has been run.** It was built on commit `11a2a22` with simple stand-ins for those functions: every task's tests pass at its own commit, and the page was driven in Chromium with a mouse and with emulated touch. If another change moved the context of a diff, apply it by hand.

## What the page relies on (plan 2)

| Request | Answer |
|---|---|
| `GET /api/reviews/{id}` | `editable: true` only when the text may be edited (open, and not a project revision). `blocks[].html` already has the edits |
| `PUT /api/reviews/{id}/edits/{block}` with `{"cell", "html", "expected_updated_at", "source"}` | 200 `{"annotation": {…} or null, "block": {…}}` |
| same, changed elsewhere | 409 `{"code": "stale", "annotation": {…} or null, "block": {…}}` |
| same, review not open | 409 without `code` |
| same, cannot be used | 422 or 413 `{"error": "…"}` |
| `DELETE /api/reviews/{id}/annotations/{aid}` | 204, no body: the page reads the review again to get the original text |

- `cell` counts the table's `th` and `td` from 0 in reading order, the header first. It is null for any other block.
- `html` is the block's HTML (`<p>…</p>`, `<ul>…</ul>`, `<pre><code>…</code></pre>`), or one cell's (`<td>…</td>`). It is `""` when a paragraph was emptied; other emptied elements arrive as an empty element.
- An edit has `kind: "edit"`, `quote` (markdown before) and `body` (markdown after; empty means deleted).
- `seen` in a decision lists edits too. It already sends every annotation the page holds.

## How the assets are served

- `reviewui.go` embeds `web/` and serves each `.js` and `.css` under a content-hashed name. A new script needs only a `<script>` tag in `review.html`; no list in Go has to change except the count in `reviewui_test.go`.
- `web/dist/` is the React bundle of the Decide menu, built from `frontend/` by `scripts/build-reviewui`. **This plan does not touch `frontend/`, so do not rebuild or edit `web/dist/`.**
- The files are embedded when Go compiles: restart `./dev-review` after every change to a file in `web/`.
- The CSP allows no inline script or style. Set state with attributes and classes.

## Decisions made here

- **A paragraph's editable element is its block's body**, not the `<p>`. After Enter an edited paragraph is two `<p>` in one block, and they must be edited and sent together.
- **Spell checking is off while editing.** Red underlines would be a mark on the text. Autocorrect stays on, except in code.
- **Browsers type `&nbsp;` for a space next to bold text.** The page turns it back into a space unless the element already had one.
- **A save the server refuses (422, 413) is also listed in the "not saved" box** with Copy and Discard, beside the error message. Without it, a phone would have no way to give up a text that also blocks the decision. It is not resent on every tap, only when it changes or before a decision.
- **A short quote moves only to a place with some of its saved words around it.** Otherwise a comment on one "the" would jump to another.
- **The page redraws only the edited block**, and never one with an open edit in it: that waits until the edit ends.

## Files

| File, in `internal/api/reviewui/` | Change |
|---|---|
| `web/edit.js` (new) | The save queue, kept text, taps, the edit itself, revert |
| `web/anchor.js` | `locate`: where a comment's quote is now |
| `web/doc.js` | Redraws one block; highlights follow their quote; no redraw under an open edit |
| `web/images.js` | A comment on a picture follows the picture |
| `web/comments.js`, `web/panel.js`, `web/review.css` | Edits in the panel and the footer count; the decision waits |
| `web/copybtn.js` | Inline code copies only where the text cannot be edited |
| `web/drafts.js`, `web/unsent.js` | Text typed and not saved yet |
| `web/select.js`, `web/findbar.js`, `web/main.js`, `web/review.html` | No Comment bar, shortcuts or refresh while editing; load `edit.js` |
| `devserver/edits.go` (new), `devserver/main.go` | The new endpoint, in memory |
| `jstest/*.test.js`, `reviewui_test.go`, `devserver/main_test.go` | Tests |

Until Task 5 adds the `<script>` tag, nothing changes for the user: the earlier tasks guard every call into `edit.js`.

---

### Task 1: Highlights follow their text

**Files:**
- Modify: `internal/api/reviewui/web/anchor.js`, `web/doc.js`, `web/images.js`
- Test: `internal/api/reviewui/jstest/anchor.test.js`

- [ ] **Step 1: Write the failing tests**

Change `internal/api/reviewui/jstest/anchor.test.js`:

`````diff
@@ -71,3 +71,33 @@ test('clip', () => {
   assert.equal(A.clip('a  b\nc', 10), 'a b c');
   assert.equal(A.clip('x'.repeat(20), 5), 'xxxxx…');
 });
+
+// --- locate: a comment after its text was edited ---
+const made = (texts, si, so, ei, eo) => ({ start_block: 'b' + si, start_offset: so, end_block: 'b' + ei, end_offset: eo, ...A.buildAnchor(texts, si, so, ei, eo) });
+
+test('locate keeps a quote that is still in its place', () => {
+  const texts = ['Title', 'It retries five times.'];
+  assert.deepEqual(A.locate(texts, made(texts, 1, 3, 1, 10)), { si: 1, so: 3, ei: 1, eo: 10 });
+  assert.deepEqual(A.locate(texts, made(texts, 0, -1, 1, -1)), { si: 0, so: 0, ei: 1, eo: 22 });
+});
+
+test('locate follows a quote that moved, and gives up on one that is gone', () => {
+  const a = made(['The upload retries five times and then stops.'], 0, 24, 0, 29); // 'times'
+  assert.equal(a.quote, 'times');
+  assert.deepEqual(A.locate(['The big upload retries three times and then stops.'], a), { si: 0, so: 29, ei: 0, eo: 34 });
+  assert.equal(A.locate(['The upload retries forever and then stops.'], a), null);
+  assert.equal(A.locate([''], a), null, 'the paragraph was deleted');
+});
+
+test('locate picks the copy with the saved words around it, not just any copy', () => {
+  const a = made(['Save the file, then close the window.'], 0, 5, 0, 8); // the first 'the'
+  assert.deepEqual(A.locate(['Now save the file. Save the file, then close the window.'], a), { si: 0, so: 24, ei: 0, eo: 27 });
+  assert.equal(A.locate(['Save a file, then open the door.'], a), null, 'another "the" is not it');
+});
+
+test('locate follows a quote across blocks', () => {
+  const a = made(['one two', 'three', 'four five'], 0, 4, 2, 4);
+  assert.equal(a.quote, 'two\nthree\nfour');
+  assert.deepEqual(A.locate(['zero one two', 'three', 'four five'], a), { si: 0, so: 9, ei: 2, eo: 4 });
+  assert.equal(A.locate(['one two', '3', 'four five'], a), null);
+});
`````

- [ ] **Step 2: Run them to see them fail**

```bash
cd internal/api/reviewui && node --test jstest/anchor.test.js
```

Expected: the four `locate` tests fail with `A.locate is not a function`.

- [ ] **Step 3: Implement**

Change `internal/api/reviewui/web/anchor.js`:

`````diff
@@ -41,6 +41,50 @@
     };
   }
 
+  // How many characters a and b share at their end (dir -1) or their start (dir 1).
+  function shared(a, b, dir) {
+    const n = Math.min(a.length, b.length);
+    let k = 0;
+    while (k < n && (dir > 0 ? a[k] === b[k] : a[a.length - 1 - k] === b[b.length - 1 - k])) k++;
+    return k;
+  }
+
+  // Where annotation a's quote is now, as { si, so, ei, eo }, or null when the text was edited
+  // and it is gone. First where it was made; else in the same blocks, at the place whose
+  // surroundings fit the saved words best. A short quote must have some of those words next to
+  // it, or a comment on one "the" would move to another.
+  function locate(texts, a) {
+    const si = blockNumber(a.start_block);
+    const ei = blockNumber(a.end_block);
+    if (si < 0 || ei < si || ei >= texts.length) return null;
+    const len = texts[ei].length;
+    const so = a.start_offset < 0 ? 0 : a.start_offset;
+    const eo = a.end_offset < 0 ? len : a.end_offset;
+    if (so <= texts[si].length && eo <= len && buildAnchor(texts, si, so, ei, eo).quote === a.quote) return { si, so, ei, eo };
+    if (!a.quote) return null;
+    const all = texts.slice(si, ei + 1).join('\n');
+    const prefix = a.prefix || '';
+    const suffix = a.suffix || '';
+    const need = a.quote.length >= CTX ? 0 : Math.min(8, prefix.length + suffix.length);
+    let best = -1;
+    let bestScore = -1;
+    for (let at = all.indexOf(a.quote); at >= 0; at = all.indexOf(a.quote, at + 1)) {
+      const end = at + a.quote.length;
+      const score = shared(all.slice(Math.max(0, at - CTX), at), prefix, -1) + shared(all.slice(end, end + CTX), suffix, 1);
+      const nearer = score === bestScore && Math.abs(at - so) < Math.abs(best - so);
+      if (score >= need && (score > bestScore || nearer)) { best = at; bestScore = score; }
+    }
+    if (best < 0) return null;
+    const place = (pos) => {
+      let i = si;
+      while (i < ei && pos > texts[i].length) { pos -= texts[i].length + 1; i++; }
+      return [i, pos];
+    };
+    const [s, sOff] = place(best);
+    const [e, eOff] = place(best + a.quote.length);
+    return { si: s, so: sOff, ei: e, eo: eOff };
+  }
+
   // The blocks of the section headed by blocks[i]: [first, last] indexes, or null if it is not a heading.
   function sectionRange(blocks, i) {
     const h = blocks[i];
@@ -65,7 +109,7 @@
     return one.length > n ? one.slice(0, n) + '…' : one;
   }
 
-  const api = { blockNumber, buildAnchor, sectionRange, selectionSection, clip };
+  const api = { blockNumber, buildAnchor, locate, sectionRange, selectionSection, clip };
   if (typeof module !== 'undefined' && module.exports) module.exports = api;
   else window.RVAnchor = api;
 })();
`````

A comment on a picture has an empty range, so `locate` cannot find it. `imageOf` does:

Change `internal/api/reviewui/web/images.js`:

`````diff
@@ -12,10 +12,11 @@
 
   // The comments made on a picture: its block and quote, and an empty range, so none of the
   // text is marked. A text selection has a length, or covers the whole block (-1).
-  function commentsOn(annotations, block, quote, pos = null) {
+  // here(a) decides between two copies of the same picture.
+  function commentsOn(annotations, block, quote, here = () => true) {
     return annotations.filter((a) => a.start_block === block && a.end_block === block
       && a.start_offset >= 0 && a.start_offset === a.end_offset && a.quote === quote
-      && (pos == null || a.start_offset === pos)).map((a) => a.id);
+      && here(a)).map((a) => a.id);
   }
 
   if (typeof module !== 'undefined' && module.exports) module.exports = { imageQuote, commentsOn };
@@ -26,7 +27,15 @@
   let byBlock = new Map(); // block id -> its images, in document order
 
   RV.imagesOf = (block) => byBlock.get(block) || [];
-  RV.resetImages = () => { byBlock = new Map(); };
+  // Forgets the pictures of one block, or of all of them.
+  RV.resetImages = (block) => { if (block) byBlock.delete(block); else byBlock = new Map(); };
+
+  // The comment's picture. An edit moves a picture in its text, so the place only decides
+  // between two copies of the same one.
+  RV.imageOf = function (a) {
+    const same = RV.imagesOf(a.start_block).filter((x) => x.quote === a.quote);
+    return same.find((x) => x.pos === a.start_offset) || same[0] || null;
+  };
 
   // UTF-16 offset of the image in the body's text, the units annotations count in.
   function textBefore(body, node) {
@@ -82,7 +91,7 @@
   RV.markImages = function () {
     for (const btn of RV.$$('#doc .img-btn')) {
       const item = RV.imagesOf(btn.dataset.block)[Number(btn.dataset.n)];
-      const ids = item ? commentsOn(RV.state.annotations, item.block, item.quote, item.pos) : [];
+      const ids = item ? commentsOn(RV.state.annotations, item.block, item.quote, (a) => RV.imageOf(a) === item) : [];
       btn.classList.toggle('img-commented', ids.length > 0);
       btn.dataset.aids = ids.join(' ');
     }
`````

`doc.js` gets one function that draws a block's body, used for the whole document and for one block. `applyHighlights` can now run again over marks already drawn. `RV.state.lost` holds the ids of comments whose text is gone.

Change `internal/api/reviewui/web/doc.js`:

`````diff
@@ -4,7 +4,7 @@
   const RV = (window.RV = {
     anchor: window.RVAnchor,
     state: {
-      review: null, blocks: [], texts: [], annotations: [], answers: [], diff: [], diffOn: false, ios: false, source: 'web',
+      review: null, blocks: [], texts: [], annotations: [], lost: new Set(), answers: [], diff: [], diffOn: false, ios: false, source: 'web',
       // localStorage can throw (private mode, blocked storage): then nothing is kept.
       drafts: window.RVDrafts.create((() => { try { return window.localStorage; } catch (e) { return null; } })()),
     },
@@ -90,22 +90,38 @@
     RV.state.texts = [];
     RV.resetImages();
     RV.state.blocks.forEach((b, i) => {
-      const body = RV.el('div', { class: 'blk-body' });
-      body.innerHTML = b.html; // goldmark output with raw HTML disabled (internal/review/render.go)
-      for (const a of body.querySelectorAll('a[href]')) {
-        a.target = '_blank';
-        a.rel = 'noopener noreferrer';
-      }
-      RV.wireQuestion(body, b); // web/questions.js: adds no text either
-      RV.addCopyButtons(body); // web/copybtn.js: adds no text, so the offsets below hold
-      RV.wireImages(body, b, i); // web/images.js: adds no text either
-      const blk = RV.el('div', { class: 'blk blk-' + b.kind, 'data-block': b.id, 'data-index': String(i) }, body);
-      doc.append(blk);
-      RV.state.texts[i] = body.textContent;
+      doc.append(RV.el('div', { class: 'blk blk-' + b.kind, 'data-block': b.id, 'data-index': String(i) }, blockBody(b, i)));
     });
     RV.applyHighlights();
   };
 
+  // The element holding block i's text; sets the text its annotations count in.
+  function blockBody(b, i) {
+    const body = RV.el('div', { class: 'blk-body' });
+    // goldmark output with raw HTML disabled (internal/review/render.go), or that same HTML as
+    // edited on this page and not saved yet (web/edit.js)
+    body.innerHTML = RV.editedHTML ? RV.editedHTML(b) : b.html;
+    for (const a of body.querySelectorAll('a[href]')) {
+      a.target = '_blank';
+      a.rel = 'noopener noreferrer';
+    }
+    RV.wireQuestion(body, b); // web/questions.js: adds no text either
+    RV.addCopyButtons(body); // web/copybtn.js: adds no text, so the offsets below hold
+    RV.wireImages(body, b, i); // web/images.js: adds no text either
+    RV.state.texts[i] = body.textContent;
+    return body;
+  }
+
+  // Draws one block again in its place, after an edit (web/edit.js). The rest does not move.
+  RV.redrawBlock = function (i) {
+    const blk = RV.$$('#doc .blk')[i];
+    if (!blk) return; // the diff is showing
+    RV.resetImages(blk.dataset.block);
+    blk.replaceChildren(blockBody(RV.state.blocks[i], i));
+    RV.applyHighlights();
+    if (RV.find) RV.find.refresh();
+  };
+
   // Wrap [s, e) of body's text in <mark>. Text offsets do not change, so marks can overlap safely.
   function wrapRange(body, s, e, cls, aid) {
     if (s >= e) return;
@@ -131,25 +147,42 @@
     }
   }
 
+  // Draws every highlight again, where its quote is now. The element being edited is left alone:
+  // changing its text nodes would move the caret. It gets its highlights when the edit ends.
   RV.applyHighlights = function () {
     const { annotations, texts } = RV.state;
     const bodies = RV.$$('#doc .blk-body');
+    const open = bodies.map((b) => b.isContentEditable || !!b.querySelector('[contenteditable]'));
+    bodies.forEach((body, i) => {
+      if (open[i]) return;
+      const marks = body.querySelectorAll('mark.hl');
+      for (const m of marks) m.replaceWith(...m.childNodes);
+      if (marks.length) body.normalize();
+    });
+    const lost = new Set(); // annotations whose text is gone (web/panel.js says so)
     for (const a of annotations) {
-      const si = RV.anchor.blockNumber(a.start_block);
-      const ei = RV.anchor.blockNumber(a.end_block);
-      if (si < 0 || ei < si || ei >= bodies.length) continue;
+      if (a.kind === 'edit') continue; // an edit leaves no mark
+      if (a.start_offset >= 0 && a.start_offset === a.end_offset) { // on a picture (web/images.js)
+        if (!RV.imageOf(a)) lost.add(a.id);
+        continue;
+      }
+      const at = RV.anchor.locate(texts, a);
+      if (!at) { lost.add(a.id); continue; }
       const cls = 'hl ' + (a.kind === 'deletion' ? 'hl-del' : 'hl-comment');
-      for (let i = si; i <= ei; i++) {
-        const len = texts[i].length;
-        const s = i === si && a.start_offset >= 0 ? a.start_offset : 0;
-        const e = i === ei && a.end_offset >= 0 ? a.end_offset : len;
-        wrapRange(bodies[i], Math.min(s, len), Math.min(e, len), cls, a.id);
+      for (let i = at.si; i <= at.ei; i++) {
+        if (!open[i]) wrapRange(bodies[i], i === at.si ? at.so : 0, i === at.ei ? at.eo : texts[i].length, cls, a.id);
       }
     }
+    RV.state.lost = lost;
     RV.markImages(); // web/images.js
   };
 
   RV.refresh = function () {
+    if (RV.editing && RV.editing()) { // redrawing would take the caret away: once the edit ends
+      RV.refreshAfterEdit(); // web/edit.js
+      RV.renderPanel();
+      return;
+    }
     if (RV.state.diffOn) RV.renderDiff();
     else RV.renderDoc();
     RV.renderPanel();
`````

- [ ] **Step 4: Run every page test**

```bash
cd internal/api/reviewui && node --test jstest/*.test.js
```

Expected: `fail 0`.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui
git commit -m "Review page: highlights follow their text when it changes" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 2: Edits in the panel and the footer, and the decision wait

**Files:**
- Modify: `internal/api/reviewui/web/comments.js`, `web/panel.js`, `web/copybtn.js`, `web/review.css`
- Test: `internal/api/reviewui/jstest/comments.test.js`, `jstest/decide.test.js`

`panel.js` calls `RV.editsPending`, `RV.saveEdits`, `RV.revertEdit` and `RV.textEditable`, which come with `edit.js` in Task 5. Until then no annotation has the kind `edit`, and the other calls are guarded.

- [ ] **Step 1: Write the failing tests**

Change `internal/api/reviewui/jstest/comments.test.js`:

`````diff
@@ -47,3 +47,22 @@ test('summary', () => {
   assert.equal(C.summary([], '', { total: 3, answered: 1 }).label, '1 of 3 answered');
   assert.equal(C.summary([ann(1, 'b1', 0)], '', { total: 3, answered: 1 }).label, '1 comment · 1 of 3 answered');
 });
+
+test('the summary counts edits apart from comments', () => {
+  const edit = ann(9, 'b1', -1, { kind: 'edit', quote: 'It retries five times.', body: 'It retries three times.' });
+  assert.equal(C.summary([ann(1, 'b1', 0), ann(2, 'b2', 0), edit]).label, '2 comments · 1 edit');
+  assert.equal(C.summary([edit]).label, '1 edit');
+  assert.equal(C.summary([edit, { ...edit, id: 10 }], '', { total: 3, answered: 1 }).label, '2 edits · 1 of 3 answered');
+  assert.equal(C.summary([edit]).preview, 'Edited “It retries three times.”');
+  assert.equal(C.summary([{ ...edit, body: '' }]).preview, 'Deleted “It retries five times.”');
+});
+
+test('changedText shows the words that differ, with a few around them', () => {
+  assert.deepEqual(C.changedText('It retries five times.', 'It retries fine times.'), { before: 'It retries five times.', after: 'It retries fine times.' });
+  const long = (w) => 'The upload of a very large file retries ' + w + ' times and then shows an error to the user.';
+  assert.deepEqual(C.changedText(long('five'), long('three')), {
+    before: '…very large file retries five times and then shows an…', after: '…very large file retries three times and then shows an…',
+  });
+  assert.deepEqual(C.changedText('Gone.', ''), { before: 'Gone.', after: '' });
+  assert.equal(C.changedText('a 😀 b', 'a 😁 b').after, 'a 😁 b', 'an emoji is never split');
+});
`````

Change `internal/api/reviewui/jstest/decide.test.js`:

`````diff
@@ -45,7 +45,7 @@ function page({ note = '', annotations = [], blocks = [], answers = [], api, res
     '.note-dot': { hidden: true },
   };
   const RV = {
-    state: { review: { id: 9, version: 1, status: 'open' }, blocks, annotations, answers, source: 'ios', drafts: Drafts.create(storage) },
+    state: { review: { id: 9, version: 1, status: 'open' }, blocks, annotations, lost: new Set(), answers, source: 'ios', drafts: Drafts.create(storage) },
     el: (tag, attrs) => ({ tag, attrs, addEventListener() {} }),
     $: (sel) => nodes[sel] || null,
     $$: () => [],
@@ -414,3 +414,32 @@ test('tapping a comment on a picture scrolls to the picture', () => {
   RV.focusAnnotation(1); // part of 12, not the same comment: nothing
   assert.deepEqual(seen, ['4 12', 'pulse']);
 });
+
+// --- text edited in place (web/edit.js) ---
+test('the decision waits for the edit, then names it among what was seen', async () => {
+  const p = page();
+  let release;
+  let waiting = true;
+  p.RV.editsPending = () => waiting;
+  p.RV.saveEdits = () => new Promise((r) => {
+    release = () => { waiting = false; p.RV.state.annotations = [{ id: 7, kind: 'edit', updated_at: 't7' }]; r(true); };
+  });
+  p.tap('changes_requested');
+  await flush();
+  assert.equal(p.RV.deciding(), true, 'the menu is busy and no edit can start');
+  assert.equal(p.calls.api.length, 0);
+  release();
+  await flush();
+  assert.equal(p.calls.api.length, 1, 'an edit alone is enough to send feedback');
+  assert.deepEqual(plain(p.calls.api[0].body.seen), [{ id: 7, updated_at: 't7' }]);
+});
+
+test('no decision is sent when the edit could not be saved', async () => {
+  const p = page({ note: 'ship it' });
+  p.RV.editsPending = () => true;
+  p.RV.saveEdits = async () => false;
+  p.tap('approved');
+  await flush();
+  assert.equal(p.calls.api.length, 0);
+  assert.equal(p.RV.deciding(), false);
+});
`````

- [ ] **Step 2: Run them to see them fail**

```bash
cd internal/api/reviewui && node --test jstest/comments.test.js jstest/decide.test.js
```

Expected: the two new tests in `comments.test.js` and the two in `decide.test.js` fail.

- [ ] **Step 3: Implement**

Change `internal/api/reviewui/web/comments.js`:

`````diff
@@ -23,6 +23,30 @@
     return n === 1 ? '1 comment' : n + ' comments';
   }
 
+  // '1 edit', '3 edits', or '' for none.
+  function editsLabel(n) {
+    return n > 0 ? n + (n === 1 ? ' edit' : ' edits') : '';
+  }
+
+  // What an edit changed: { before, after }, the words that differ with a few around them.
+  // quote and body are a block's markdown before and after; either result can be ''.
+  function changedText(quote, body, around = 24) {
+    const a = Array.from(quote || ''); // by character, so an emoji is never split
+    const b = Array.from(body || '');
+    const min = Math.min(a.length, b.length);
+    let s = 0;
+    while (s < min && a[s] === b[s]) s++;
+    let e = 0;
+    while (e < min - s && a[a.length - 1 - e] === b[b.length - 1 - e]) e++;
+    const space = (c) => c === undefined || /\s/.test(c);
+    while (s > 0 && !space(a[s - 1])) s--; // whole words
+    while (e > 0 && !space(a[a.length - e])) e--;
+    const from = Math.max(0, s - around);
+    const keep = Math.max(0, e - around); // characters left out at the end
+    const cut = (t) => (from > 0 ? '…' : '') + t.slice(from, t.length - keep).join('').trim() + (keep > 0 ? '…' : '');
+    return { before: a.length ? cut(a) : '', after: b.length ? cut(b) : '' };
+  }
+
   // One line of at most n characters (whitespace folded), ending in an ellipsis when cut.
   // Never splits an emoji's surrogate pair.
   function truncate(s, n) {
@@ -46,6 +70,7 @@
   function preview(annotations, n = 80) {
     const a = latest(annotations);
     if (!a) return '';
+    if (a.kind === 'edit') return a.body ? 'Edited “' + truncate(changedText(a.quote, a.body).after, n) + '”' : 'Deleted “' + truncate(a.quote, n) + '”';
     const quote = '“' + truncate(a.quote, n) + '”';
     return a.kind === 'deletion' ? 'Delete ' + quote : quote;
   }
@@ -58,17 +83,18 @@
   // Everything the summary button shows. questions: {total, answered}, when the document has any.
   function summary(annotations, note, questions) {
     const list = annotations || [];
-    const answered = answeredLabel(questions);
+    const edits = list.filter((a) => a.kind === 'edit').length;
+    const comments = list.length - edits;
+    const parts = [comments ? countLabel(comments) : '', editsLabel(edits), answeredLabel(questions)].filter(Boolean);
     return {
       count: list.length,
-      label: !answered ? countLabel(list.length)
-        : list.length ? countLabel(list.length) + ' · ' + answered : answered,
+      label: parts.join(' · ') || countLabel(0),
       preview: preview(list),
       hasNote: !!(note && String(note).trim()),
     };
   }
 
-  const api = { ordered, countLabel, truncate, latest, preview, answeredLabel, summary };
+  const api = { ordered, countLabel, editsLabel, changedText, truncate, latest, preview, answeredLabel, summary };
   if (typeof module !== 'undefined' && module.exports) module.exports = api;
   else window.RVComments = api;
 })();
`````

Change `internal/api/reviewui/web/panel.js`:

`````diff
@@ -22,6 +22,12 @@
   // Copy button for a text around the document (web/copybtn.js), or nothing without text.
   const copyOf = (text, what) => (text ? RV.copyButton(() => text, { label: 'Copy', what }) : null);
 
+  // 'Comments (2)', or 'Comments (2) · 1 edit'.
+  function commentsTitle() {
+    const edits = RV.state.annotations.filter((a) => a.kind === 'edit').length;
+    return ['Comments (' + (RV.state.annotations.length - edits) + ')', C.editsLabel(edits)].filter(Boolean).join(' · ');
+  }
+
   RV.renderHeader = function () {
     const r = RV.state.review;
     const p = pill(r);
@@ -41,7 +47,7 @@
         RV.isOpen() ? null : el('button', {
           type: 'button', id: 'notes-toggle', class: 'linkish', 'aria-controls': 'drawer',
           onclick: () => RV.togglePanel(),
-          text: 'Comments (' + RV.state.annotations.length + ')',
+          text: commentsTitle(),
         })),
       el('h1', { text: r.title }),
       el('div', { class: 'meta' }, [r.app + (r.machine ? ' · ' + r.machine : ''), r.path].filter(Boolean).join(' · '),
@@ -104,6 +110,19 @@
 
   const composerOpen = () => { const box = $('#composer'); return !!box && !box.hidden; };
 
+  // An edited block in the panel: the changed words before and after.
+  function editCard(a, open) {
+    const { before, after } = C.changedText(a.quote, a.body);
+    return el('div', { class: 'ann ann-text', onclick: () => RV.focusAnnotation(a.id) },
+      el('div', { class: 'ann-kind', text: a.body ? 'Edited' : 'Deleted text' }),
+      before ? el('p', { class: 'ann-edit' }, el('del', { text: before })) : null,
+      after ? el('p', { class: 'ann-edit' }, el('ins', { text: after })) : null,
+      el('div', { class: 'ann-actions' }, open ? el('button', {
+        type: 'button', class: 'linkish', text: 'Revert',
+        onclick: (e) => { e.stopPropagation(); RV.revertEdit(a); },
+      }) : null));
+  }
+
   RV.renderDrawer = function () {
     if (!$('#ann-list')) buildDrawer();
     const list = sorted();
@@ -111,10 +130,11 @@
     $('#note-box').hidden = !open;
     // replaceChildren takes nodes only (no null, no arrays), unlike el().
     $('#ann-list').replaceChildren(...(list.length ? [] : [el('p', { class: 'empty', text: open ? 'No comments yet. Select text to comment on it or mark it for deletion.' : 'No comments.' })]),
-      ...list.map((a) => el('div', { class: 'ann ann-' + (a.kind === 'deletion' ? 'del' : 'comment'), onclick: () => RV.focusAnnotation(a.id) },
+      ...list.map((a) => (a.kind === 'edit' ? editCard(a, open) : el('div', { class: 'ann ann-' + (a.kind === 'deletion' ? 'del' : 'comment'), onclick: () => RV.focusAnnotation(a.id) },
         el('div', { class: 'ann-kind', text: a.kind === 'deletion' ? 'Delete' : 'Comment' }),
         el('blockquote', { text: RV.anchor.clip(a.quote, 140) }),
         a.body ? el('p', { class: 'ann-body', text: a.body }) : null,
+        RV.state.lost.has(a.id) ? el('p', { class: 'ann-lost', text: 'The text was edited' }) : null,
         el('div', { class: 'ann-actions' }, open ? [
           el('button', {
             type: 'button', class: 'linkish', text: 'Edit',
@@ -128,7 +148,7 @@
           el('button', {
             type: 'button', class: 'linkish', text: 'Remove',
             onclick: (e) => { e.stopPropagation(); RV.deleteAnnotation(a.id); },
-          })] : [], copyOf(window.RVCopy.annotationText(a), a.body ? 'comment' : 'quoted text')))),
+          })] : [], copyOf(window.RVCopy.annotationText(a), a.body ? 'comment' : 'quoted text'))))),
     );
   };
 
@@ -150,13 +170,18 @@
     setExpanded(false);
   };
 
+  // True while the sheet covers part of the document: a tap there only puts it away.
+  RV.sheetOpen = () => $('#drawer').classList.contains('open') && narrow();
+
   RV.togglePanel = function () {
-    if ($('#drawer').classList.contains('open') && narrow()) RV.closePanel();
+    if (RV.sheetOpen()) RV.closePanel();
     else RV.openPanel();
   };
 
-  // Where an annotation shows in the document: its marked text, or the picture it is on.
+  // Where an annotation shows in the document: its marked text, the picture it is on, or the
+  // block it edits.
   const marksOf = (id) => [
+    ...RV.state.annotations.filter((a) => a.id === id && a.kind === 'edit').map((a) => $(`#doc .blk[data-block="${a.start_block}"]`)).filter(Boolean),
     ...RV.$$('mark.hl').filter((m) => m.dataset.aid === String(id)),
     ...RV.$$('#doc .img-btn').filter((b) => (b.dataset.aids || '').split(' ').includes(String(id))),
   ];
@@ -337,6 +362,13 @@
       setBusy(false);
       if (!RV.isOpen()) return;
     }
+    // Text being edited, or not saved yet: the decision waits for it, and is not sent without it.
+    if (RV.editsPending && RV.editsPending()) {
+      setBusy(true);
+      const saved = await RV.saveEdits();
+      setBusy(false);
+      if (!saved || !RV.isOpen()) { disarmReject(); return; }
+    }
     // A decision clears the drafts: a comment not saved yet would go with them.
     if (composerOpen() || RV.state.orphanEditor) {
       disarmReject();
`````

Inline code keeps its look through its own class, because `copy-inline` now appears only where a tap copies:

Change `internal/api/reviewui/web/copybtn.js`:

`````diff
@@ -1,6 +1,7 @@
 'use strict';
 // Copy buttons: one on every code block and web link of the document, and on the texts around it
-// (web/panel.js). A tap on inline code copies it. What is copied is decided in web/copy.js.
+// (web/panel.js). In a closed review a tap on inline code copies it; in an open one it places the
+// caret (web/edit.js). What is copied is decided in web/copy.js.
 //
 // Buttons inside a .blk-body hold an icon and no text node: annotations and find count offsets
 // in the body's textContent (web/anchor.js), which must stay what the document says.
@@ -82,12 +83,14 @@
     // Not inside an option: tapping one picks it (web/questions.js).
     for (const code of body.querySelectorAll('code')) {
       if (code.closest('pre, a, .q-opt') || !code.textContent.trim()) continue;
+      code.classList.add('inline-code');
+      if (RV.textEditable && RV.textEditable()) continue;
       code.classList.add('copy-inline');
       code.title = 'Copy';
     }
   };
 
-  // Inline code: a plain tap copies it; the end of a selection does not.
+  // Inline code of a closed review: a plain tap copies it; the end of a selection does not.
   RV.$('#doc').addEventListener('click', (e) => {
     const code = e.target.closest && e.target.closest('code.copy-inline');
     const sel = window.getSelection();
`````

Change `internal/api/reviewui/web/review.css`:

`````diff
@@ -135,10 +135,15 @@ html.viewing { overflow: hidden; }
 .code-box pre { padding-right: 52px; }
 .copy-btn.copy-code { position: absolute; top: 4px; right: 4px; width: 40px; padding: 0; }
 .copy-btn.copy-link { min-width: 28px; min-height: 24px; padding: 0 4px; margin-left: 2px; border: 0; background: none; vertical-align: middle; }
-code.copy-inline { cursor: pointer; background: var(--panel); border-radius: 4px; padding: 1px 4px; }
+code.inline-code { background: var(--panel); border-radius: 4px; padding: 1px 4px; }
+code.copy-inline { cursor: pointer; }
 @media (hover: hover) { code.copy-inline:hover { outline: 1px solid var(--accent); } }
 .copy-src { position: fixed; top: 0; left: 0; width: 1px; height: 1px; padding: 0; border: 0; opacity: 0; font-size: 16px; }
 
+/* editing in place (web/edit.js): only the caret shows, and nothing moves */
+#doc { -webkit-tap-highlight-color: transparent; }
+.blk-body[contenteditable], .blk-body [contenteditable] { outline: none; caret-color: var(--accent); }
+
 /* highlights */
 mark.hl { color: inherit; border-radius: 2px; }
 mark.hl-comment { background: var(--hl-comment); }
@@ -177,6 +182,10 @@ body:has(#composer:not([hidden])) #toast { bottom: auto; top: calc(12px + env(sa
 .ann blockquote { margin: 4px 0; font-size: 13px; color: var(--muted); padding-left: 8px; border-left: 3px solid var(--hl-comment); }
 .ann-del blockquote { border-left-color: var(--hl-del); text-decoration: line-through; }
 .ann-body { margin: 4px 0; font-size: 14px; white-space: pre-wrap; }
+.ann-edit { margin: 4px 0; font-size: 14px; white-space: pre-wrap; overflow-wrap: anywhere; }
+.ann-edit del { color: var(--muted); }
+.ann-edit ins { text-decoration: none; }
+.ann-lost { margin: 4px 0; font-size: 13px; color: var(--muted); }
 .ann-actions { display: flex; gap: 4px; }
 .empty { color: var(--muted); font-size: 14px; }
 @media (max-width: 899px) {
`````

- [ ] **Step 4: Run every page test**

```bash
cd internal/api/reviewui && node --test jstest/*.test.js
```

Expected: `fail 0`.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui
git commit -m "Review page: list edits in the panel, and make decisions wait for them" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 3: Keep text that is not saved yet

**Files:**
- Modify: `internal/api/reviewui/web/drafts.js`, `web/unsent.js`
- Test: `internal/api/reviewui/jstest/drafts.test.js`, `jstest/unsent.test.js`

- [ ] **Step 1: Write the failing tests**

Change `internal/api/reviewui/jstest/drafts.test.js`:

`````diff
@@ -97,6 +97,22 @@ test('the composer draft keeps its text, its anchor and what it edits', () => {
   assert.equal(kept.loadEditor(7), null, 'garbage is ignored');
 });
 
+test('edits not saved yet are kept, and garbage is ignored', () => {
+  const s = memory();
+  const kept = D.create(s, clock());
+  const item = { block: 'b5', cell: 2, html: '<td>x</td>', was: '<td>y</td>', text: 'x' };
+  assert.deepEqual(kept.loadEdits(7), []);
+  kept.saveEdits(7, [item]);
+  assert.deepEqual(kept.loadEdits(7), [item]);
+  kept.saveEdits(7, []);
+  assert.equal(s.getItem('rv:7:edits'), null);
+  s.setItem('rv:7:edits', '{"items":[null,{"block":"b1"},{"block":"b1","cell":"x","html":"","was":"","text":""}]}');
+  assert.deepEqual(kept.loadEdits(7), []);
+  kept.saveEdits(7, [item]);
+  kept.clear(7, { keepAside: true });
+  assert.equal(s.getItem('rv:7:edits'), null);
+});
+
 test('clear drops everything kept for one review, and only that review', () => {
   const s = memory({ 'rv-note-7': 'old', 'rv:70:note': '{"text":"x","t":1}', other: 'keep me' });
   const kept = D.create(s, clock());
`````

Change `internal/api/reviewui/jstest/unsent.test.js`:

`````diff
@@ -96,3 +96,19 @@ test('discarding set-aside text removes that one, even after another tab changed
   d.dropAside(9, shown.item);
   assert.deepEqual(d.loadAside(9).map((x) => x.text), ['three']);
 });
+
+test('an edit not saved is offered back once the review is closed, or when the server refused it', () => {
+  const d = drafts();
+  const item = { block: 'b1', cell: null, html: '<p>new</p>', was: '<p>old</p>', text: 'new' };
+  d.saveEdits(9, [item]);
+  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: false }), [], 'it shows in the document');
+  assert.deepEqual(unsentTexts(d, 9, { open: false, orphan: false }).map((x) => [x.kind, x.text]), [['edit', 'new']]);
+  d.saveEdits(9, [{ ...item, refused: true }]);
+  assert.equal(unsentTexts(d, 9, { open: true, orphan: false }).length, 1);
+});
+
+test('an edit of a text that changed elsewhere is called an edit', () => {
+  const d = drafts();
+  d.addAside(9, { text: 'new', quote: 'old', edit: true });
+  assert.equal(unsentTexts(d, 9, { open: true, orphan: false })[0].label, 'Your edit on \u201cold\u201d was not saved');
+});
`````

- [ ] **Step 2: Run them to see them fail**

```bash
cd internal/api/reviewui && node --test jstest/drafts.test.js jstest/unsent.test.js
```

Expected: three failures: two with `loadEdits` or `saveEdits is not a function`, and one where the label says "Your comment" in place of "Your edit".

- [ ] **Step 3: Implement**

Change `internal/api/reviewui/web/drafts.js`:

`````diff
@@ -8,7 +8,10 @@
 //   rv:<id>:v<version>:scroll  {block, frac} or {y}   where the viewport's top was
 //   rv:<id>:note               {text, open}           the note textarea
 //   rv:<id>:editor             {kind, anchor, text, edit, caret, base, key}  the open composer
-//   rv:<id>:aside              {items: [{text, quote}]}  comments a newer composer displaced
+//   rv:<id>:aside              {items: [{text, quote, edit}]}  comments a newer composer displaced,
+//                              and (edit: true) edits whose text changed elsewhere
+//   rv:<id>:edits              {items: [{block, cell, html, was, text, refused}]}  text edited in
+//                              place that the server does not have yet (web/edit.js)
 // All of a review's keys go once this page decides it (clear). When it was decided or replaced
 // elsewhere, the texts stay and web/unsent.js offers them back. prune() drops
 // reviews untouched for 90 days or beyond the 50 most recently touched.
@@ -22,6 +25,7 @@
   const noteKey = (id) => `${PREFIX}${id}:note`;
   const editorKey = (id) => `${PREFIX}${id}:editor`;
   const asideKey = (id) => `${PREFIX}${id}:aside`;
+  const editsKey = (id) => `${PREFIX}${id}:edits`;
 
   const NONE = { length: 0, key: () => null, getItem: () => null, setItem() {}, removeItem() {} };
 
@@ -67,6 +71,17 @@
         if (i >= 0) saveAside(id, items.filter((_, j) => j !== i));
       },
 
+      saveEdits(id, items) {
+        if (items.length) write(editsKey(id), { items });
+        else remove(editsKey(id));
+      },
+      loadEdits(id) {
+        const v = read(editsKey(id));
+        return (v && Array.isArray(v.items) ? v.items : []).filter((it) => it && typeof it.block === 'string'
+          && typeof it.html === 'string' && typeof it.was === 'string' && typeof it.text === 'string'
+          && (it.cell == null || Number.isInteger(it.cell)));
+      },
+
       saveScroll(id, version, anchor) {
         if (anchor) write(scrollKey(id, version), anchor);
         else remove(scrollKey(id, version)); // at the top: nothing to restore
`````

Change `internal/api/reviewui/web/unsent.js`:

`````diff
@@ -1,6 +1,7 @@
 'use strict';
-// Text the user typed that this review can no longer take: a note or a comment written while the
-// review was decided or replaced elsewhere, or a comment on a passage that is gone. It stays in
+// Text the user typed that this review can no longer take: a note, a comment or an edit written
+// while the review was decided or replaced elsewhere, a comment on a passage that is gone, or an
+// edit of a text that changed elsewhere or that the server refused. It stays in
 // localStorage (web/drafts.js) and is shown here to copy or discard, never dropped silently.
 // unsentTexts has no DOM, so `node --test` runs it (jstest/unsent.test.js).
 (function () {
@@ -9,7 +10,8 @@
   // The kept texts to offer back for review id: [{ kind, label, text }]. While the review is
   // open, the note and a restorable comment are in their own fields, so only a comment that lost
   // its place (orphan) is listed, plus any set aside. sentNote is the note the decision carries:
-  // the same text was sent, even if this page never got the reply.
+  // the same text was sent, even if this page never got the reply. An edit still waiting to be
+  // sent shows in the document, so an open review lists only those the server refused.
   function unsentTexts(drafts, id, { open, orphan, sentNote }) {
     const out = [];
     const note = open ? null : drafts.loadNote(id);
@@ -19,7 +21,10 @@
       out.push({ kind: 'editor', label: `Your comment${on(editor.anchor.quote)} was not saved`, text: editor.text });
     }
     drafts.loadAside(id).forEach((a) => {
-      out.push({ kind: 'aside', item: a, label: `Your comment${on(a.quote)} was not saved`, text: a.text });
+      out.push({ kind: 'aside', item: a, label: `Your ${a.edit ? 'edit' : 'comment'}${on(a.quote)} was not saved`, text: a.text });
+    });
+    drafts.loadEdits(id).filter((it) => !open || it.refused).forEach((it) => {
+      out.push({ kind: 'edit', item: it, label: 'Your edit was not saved', text: it.text });
     });
     return out;
   }
@@ -40,11 +45,12 @@
       ta.value = it.text;
       return el('div', { class: 'banner warn unsent' },
         el('p', { text: it.label }), ta,
-        RV.copyButton(() => it.text, { label: 'Copy', what: it.kind === 'note' ? 'note' : 'comment' }),
+        RV.copyButton(() => it.text, { label: 'Copy', what: it.kind === 'note' ? 'note' : it.kind === 'edit' ? 'edit' : 'comment' }),
         el('button', {
           type: 'button', text: 'Discard', onclick: () => {
             if (it.kind === 'note') drafts.saveNote(r.id, { text: '', open: false });
             else if (it.kind === 'aside') drafts.dropAside(r.id, it.item);
+            else if (it.kind === 'edit') RV.discardEdit(it.item);
             else { drafts.saveEditor(r.id, null); RV.state.orphanEditor = false; }
             RV.renderUnsent();
           },
`````

- [ ] **Step 4: Run every page test**

```bash
cd internal/api/reviewui && node --test jstest/*.test.js
```

Expected: `fail 0`.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui
git commit -m "Review page: keep edited text in the browser until it is saved" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 4: The save queue

**Files:**
- Create: `internal/api/reviewui/web/edit.js` (its first half)
- Test: `internal/api/reviewui/jstest/edit.test.js`

- [ ] **Step 1: Write the failing test**

Create `internal/api/reviewui/jstest/edit.test.js`:

`````js
'use strict';
// web/edit.js without a page: the save queue, and what becomes of kept text after a reload.
const test = require('node:test');
const assert = require('node:assert/strict');
const { createSaves, keptFate } = require('../web/edit.js');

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
`````

- [ ] **Step 2: Run it to see it fail**

```bash
cd internal/api/reviewui && node --test jstest/edit.test.js
```

Expected: `Cannot find module '../web/edit.js'`.

- [ ] **Step 3: Implement**

Create `internal/api/reviewui/web/edit.js`:

`````js
'use strict';
// Editing the document's text in place: tap a paragraph, title, list, quote, table cell or code
// block, type, tap outside. Follows edit() in ~/c/blogllermo/assets/blogllermo.js, but shows
// nothing except the caret. The page sends the edited HTML; the server turns it into markdown
// (internal/review/edit.go), keeps it as an annotation of kind "edit" (one per block) and
// answers with the redrawn block.
//
// The first half has no DOM, so `node --test` runs it (jstest/edit.test.js): the save queue and
// what becomes of kept text after a reload. The second half is the page.
(function () {
  const keyOf = (block, cell) => (cell == null ? block : block + ':' + cell);
  const words = (s) => String(s || '').replace(/\s+/g, ' ').trim();

  // The texts not on the server yet, sent one at a time. An item is
  //   { block, cell, html, was, text }
  // cell: the cell's number, or null; html: what to send; was: the server's HTML when the edit
  // began; text: the plain words, for the "not saved" box.
  //   send(item)          resolves to RV.api's answer
  //   saved(item, data)   the server has it
  //   stale(item, data)   changed elsewhere: item (the newest text here) was not saved
  //   failed(item, res)   not saved; the item stays and is sent again by the next flush
  function createSaves({ send, saved, stale, failed, changed = () => {} }) {
    const items = new Map();
    let running = null;

    const next = (all, tried) => [...items.values()].find((x) => !(tried && tried.has(x)) && (all || !x.refused));

    // Only called with something to send, so it is still running when flush records it.
    async function run(all) {
      const tried = new Set();
      let ok = true;
      for (;;) {
        const it = next(all, tried);
        if (!it) break;
        tried.add(it);
        const key = keyOf(it.block, it.cell);
        const res = await send(it);
        const now = items.get(key); // newer when the element was edited again meanwhile
        if (res.ok) {
          if (now === it) items.delete(key);
          changed();
          saved(it, res.data);
        } else if (res.status === 409 && res.data && res.data.code === 'stale') {
          items.delete(key);
          ok = false;
          changed();
          stale(now || it, res.data);
        } else if (now === it) { // else the newer text is sent next
          // The server cannot use this text (422) or it is too long (413): sending it again
          // cannot help until it changes.
          it.refused = res.status === 422 || res.status === 413;
          ok = false;
          changed();
          failed(it, res);
          if (!it.refused) break; // offline, or the review closed: the others would fail too
        }
      }
      running = null; // before the caller hears about it: a flush from now on starts a new run
      return ok && (all ? items.size === 0 : true);
    }

    return {
      put(item) { items.set(keyOf(item.block, item.cell), item); changed(); },
      get: (block, cell) => items.get(keyOf(block, cell)) || null,
      drop(block, cell) { items.delete(keyOf(block, cell)); changed(); },
      list: () => [...items.values()],
      pending: () => items.size > 0 || !!running,
      // Sends what is waiting. Resolves to whether all of it was saved. all: also what the
      // server refused before (a decision asks once more).
      async flush({ all = false } = {}) {
        if (running) {
          const ok = await running;
          if (!all || !items.size) return ok;
        }
        if (!running) {
          if (!next(all)) return !all || items.size === 0;
          running = run(all);
        }
        return running;
      },
    };
  }

  // A kept text after a reload, against the element's HTML now (null: the element is gone).
  // 'saved': the reply was lost, the server has it. 'restore': put it back and send it.
  // 'lost': the element changed meanwhile, so it is only offered to copy.
  function keptFate(item, html, text) {
    if (html == null) return 'lost';
    if (html === item.html) return 'saved';
    if (html === item.was) return 'restore';
    return words(text) === words(item.text) ? 'saved' : 'lost';
  }

  if (typeof module !== 'undefined' && module.exports) module.exports = { createSaves, keptFate, keyOf };
})();
`````

- [ ] **Step 4: Run the test**

```bash
cd internal/api/reviewui && node --test jstest/edit.test.js
```

Expected: `pass 9`, `fail 0`.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui
git commit -m "Review page: a queue that saves edits one at a time" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 5: Edit in place

**Files:**
- Modify: `internal/api/reviewui/web/edit.js` (its second half), `web/review.html`, `web/select.js`, `web/findbar.js`, `web/main.js`
- Test: `internal/api/reviewui/jstest/main.test.js`, `reviewui_test.go`

- [ ] **Step 1: Write the failing tests**

Change `internal/api/reviewui/jstest/main.test.js`:

`````diff
@@ -190,6 +190,32 @@ test('the poll leaves a lost pick for the decision to notice', async () => {
   assert.equal(await p.RV.answersSaved(), false);
 });
 
+test('nothing is redrawn while text is edited or its save is on the way', async () => {
+  const p = await page(review());
+  const drawn = p.refreshed;
+  p.answer = review({ annotations: [{ id: 4, kind: 'edit' }] });
+  p.RV.editsPending = () => true;
+  await p.tick();
+  assert.equal(p.refreshed, drawn);
+  p.RV.editsPending = () => false;
+  await p.tick();
+  assert.equal(p.refreshed, drawn + 1);
+  assert.deepEqual(p.toasts, ['Edits changed on another device.']);
+});
+
+test('keys typed in the text are not shortcuts', async () => {
+  const p = await page(review());
+  const did = [];
+  p.RV.actOnSelection = (kind) => did.push(kind);
+  p.RV.decide = (d) => did.push(d);
+  const key = (over, target) => p.on.keydown.forEach((fn) => fn({ target, preventDefault() {}, ...over }));
+  key({ key: 'c' }, { tagName: 'P', isContentEditable: true });
+  key({ key: 'Enter', metaKey: true }, { tagName: 'P', isContentEditable: true });
+  assert.deepEqual(did, []);
+  key({ key: 'c' }, { tagName: 'BODY' });
+  assert.deepEqual(did, ['comment']);
+});
+
 test('nothing is redrawn while a picture is open in the viewer', async () => {
   const p = await page(review());
   const drawn = p.refreshed;
`````

`TestPageJS` listed its files by hand and had left out `api`, `composer` and `unsent`. It now runs every file in `jstest/`.

Change `internal/api/reviewui/reviewui_test.go`:

`````diff
@@ -7,6 +7,7 @@ import (
 	"os"
 	"os/exec"
 	"path"
+	"path/filepath"
 	"regexp"
 	"strings"
 	"testing"
@@ -84,8 +85,8 @@ var assetRef = regexp.MustCompile(`/r/assets/([A-Za-z0-9._-]+)`)
 func TestAssetsAreHashedTypedAndImmutable(t *testing.T) {
 	_, page := get(t, "/r/1")
 	refs := assetRef.FindAllStringSubmatch(page, -1)
-	if len(refs) != 20 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, images, viewer, select, comments, app, panel, dictate, mic, findbar, main
-		t.Fatalf("review shell references %d assets, want 20: %v", len(refs), refs)
+	if len(refs) != 21 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, images, viewer, select, edit, comments, app, panel, dictate, mic, findbar, main
+		t.Fatalf("review shell references %d assets, want 21: %v", len(refs), refs)
 	}
 	hashed := regexp.MustCompile(`^[a-z]+\.[0-9a-f]{10}\.(js|css)$`)
 	for _, m := range refs {
@@ -187,21 +188,27 @@ func TestReactBundleIsEmbeddedAndServed(t *testing.T) {
 	}
 }
 
-// Runs the page logic that needs no browser under node when it is installed; skipped otherwise:
+// Runs the page logic that needs no browser, every jstest/*.test.js, under node when it is
+// installed; skipped otherwise. Among them:
 // jstest/anchor.test.js (anchors), jstest/drafts.test.js (what is kept in localStorage between
 // visits), jstest/decide.test.js (the decision menu's actions and the comments summary button),
 // jstest/find.test.js (the find bar's matching), jstest/comments.test.js (the summary's text
 // and the panel's order), jstest/dictate.test.js (the mic's gestures and how dictation lands on
 // a field), jstest/mic.test.js (the mic's controller and its bridge to the app),
 // jstest/copy.test.js (what the copy buttons copy), jstest/images.test.js (the pictures'
-// buttons and the comments on them), jstest/viewer.test.js (the full-screen viewer) and
-// jstest/main.test.js (when the page redraws).
+// buttons and the comments on them), jstest/viewer.test.js (the full-screen viewer),
+// jstest/edit.test.js (the save queue of edited text) and jstest/main.test.js (when the page
+// redraws).
 func TestPageJS(t *testing.T) {
 	node, err := exec.LookPath("node")
 	if err != nil {
 		t.Skip("node not installed")
 	}
-	out, err := exec.Command(node, "--test", "jstest/anchor.test.js", "jstest/drafts.test.js", "jstest/decide.test.js", "jstest/find.test.js", "jstest/comments.test.js", "jstest/dictate.test.js", "jstest/mic.test.js", "jstest/copy.test.js", "jstest/images.test.js", "jstest/viewer.test.js", "jstest/main.test.js").CombinedOutput()
+	files, err := filepath.Glob("jstest/*.test.js")
+	if err != nil || len(files) == 0 {
+		t.Fatalf("no jstest/*.test.js: %v", err)
+	}
+	out, err := exec.Command(node, append([]string{"--test"}, files...)...).CombinedOutput()
 	if err != nil {
 		t.Fatalf("node --test failed: %v\n%s", err, out)
 	}
@@ -378,6 +385,42 @@ func TestCopyButtons(t *testing.T) {
 	}
 }
 
+// Text is edited in place (web/edit.js) and nothing but the caret may show: no outline, no
+// spelling marks, and inline code keeps its look while a tap on it no longer copies.
+func TestEditingShowsOnlyTheCaret(t *testing.T) {
+	read := func(name string) string {
+		b, err := webFS.ReadFile(name)
+		if err != nil {
+			t.Fatal(err)
+		}
+		return string(b)
+	}
+	shell := read("web/review.html")
+	last := -1
+	for _, ref := range []string{"drafts.js", "doc.js", "unsent.js", "select.js", "edit.js", "panel.js", "main.js"} {
+		i := strings.Index(shell, `/r/assets/`+ref+`"`)
+		if i < 0 || i < last {
+			t.Errorf("review.html must load edit.js after doc.js and select.js, and before panel.js")
+		}
+		last = i
+	}
+	edit := read("web/edit.js")
+	for _, want := range []string{"host.spellcheck = false", "focus({ preventScroll: true })", "expected_updated_at", "getData('text/plain')"} {
+		if !strings.Contains(edit, want) {
+			t.Errorf("edit.js lacks %q", want)
+		}
+	}
+	css := read("web/review.css")
+	for _, want := range []string{".blk-body[contenteditable], .blk-body [contenteditable] { outline: none;", "code.inline-code {"} {
+		if !strings.Contains(css, want) {
+			t.Errorf("review.css lacks %q", want)
+		}
+	}
+	if !strings.Contains(read("web/main.js"), "RV.editsPending()") || !strings.Contains(read("web/panel.js"), "await RV.saveEdits()") {
+		t.Error("the refresh must pause, and a decision must wait, while text is edited or saved")
+	}
+}
+
 // The mic (web/mic.js) is in the app only and talks to it over the "claudio" message handler:
 // the app records and writes the words back through window.RVMic. An app that announces a native
 // mic (window.claudioNativeMic) shows it in its navigation bar and is told its state; an older one
`````

- [ ] **Step 2: Run them to see them fail**

```bash
go test ./internal/api/reviewui
```

Expected: `TestAssetsAreHashedTypedAndImmutable` (20 assets, want 21), `TestEditingShowsOnlyTheCaret` and `TestPageJS` fail.

- [ ] **Step 3: Write the second half of `edit.js`**

In `internal/api/reviewui/web/edit.js`, replace the last line, `})();`, with:

`````js
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { $ } = RV;

  const FIXED = '.copy-btn, .img-btn, img, .code-box, table'; // not editable inside a text
  const BLOCKS = 'P, DIV, UL, OL, PRE, TABLE, BLOCKQUOTE, H1, H2, H3, H4, H5, H6';
  const later = new Set();  // blocks to draw again once no edit is open in them
  let active = null;        // the open edit
  let refreshLater = false; // RV.refresh was asked for while an edit was open

  const indexOf = (block) => RV.state.blocks.findIndex((b) => b.id === block);
  const bodyOf = (block) => { const b = $(`#doc .blk[data-block="${block}"]`); return b && b.firstElementChild; };
  const cellsOf = (body) => Array.from(body.querySelectorAll('th, td'));

  RV.editing = () => !!active;
  // The page may not redraw or poll: an edit is open or not saved yet (web/main.js).
  RV.editsPending = () => RV.isOpen() && (!!active || saves.pending());

  // --- the HTML of an element, without what this page added to it ---

  // Enter and Backspace leave bare text, <div>s or paragraphs inside paragraphs: make them
  // paragraphs next to each other.
  function flattenParagraphs(root) {
    const out = [];
    let cur = null;
    const flush = () => { if (cur && (cur.textContent.trim() || cur.querySelector('img'))) out.push(cur); cur = null; };
    const walk = (node) => {
      for (const kid of [...node.childNodes]) {
        const tag = kid.nodeType === 1 ? kid.tagName : '';
        if (tag === 'P' || tag === 'DIV') { flush(); walk(kid); flush(); continue; }
        if (tag && kid.matches(BLOCKS)) { flush(); out.push(kid); continue; }
        if (!cur) cur = document.createElement('p');
        cur.append(kid);
      }
    };
    walk(root);
    flush();
    root.replaceChildren(...out);
  }

  // body's HTML, or its cell's.
  function htmlOf(kind, body, cell) {
    const box = document.createElement('div');
    box.append((cell == null ? body : cellsOf(body)[cell]).cloneNode(true));
    for (const b of box.querySelectorAll('.copy-btn')) b.remove();
    for (const b of box.querySelectorAll('.img-btn')) b.replaceWith(...b.childNodes);
    for (const b of box.querySelectorAll('.code-box')) b.replaceWith(...b.childNodes);
    for (const m of box.querySelectorAll('mark.hl')) m.replaceWith(...m.childNodes);
    for (const e of box.querySelectorAll('*')) {
      for (const name of ['contenteditable', 'spellcheck', 'autocorrect', 'autocapitalize', 'style', 'target', 'rel', 'title']) e.removeAttribute(name);
      e.classList.remove('copy-inline', 'inline-code');
      if (!e.getAttribute('class')) e.removeAttribute('class');
    }
    box.normalize();
    if (cell != null) return box.innerHTML;
    const top = box.firstElementChild; // the .blk-body
    if (kind === 'paragraph') flattenParagraphs(top);
    return top.innerHTML.trim();
  }

  // web/doc.js draws block b with this HTML: the server's, or the text not saved yet.
  RV.editedHTML = function (b) {
    if (!RV.textEditable()) return b.html;
    const mine = saves.list().filter((it) => it.block === b.id);
    if (!mine.length) return b.html;
    const whole = mine.find((it) => it.cell == null);
    if (whole) return whole.html;
    const box = document.createElement('div');
    box.innerHTML = b.html;
    const cells = cellsOf(box);
    for (const it of mine) {
      const tpl = document.createElement('template');
      tpl.innerHTML = it.html;
      if (cells[it.cell] && tpl.content.firstElementChild) cells[it.cell].replaceChildren(...tpl.content.firstElementChild.childNodes);
    }
    return box.innerHTML;
  };

  // --- which element a tap edits ---

  // Not in a closed review, nor in that of a project revision, whose text is generated: the server
  // says so (`editable`). Not in the diff either.
  RV.textEditable = () => RV.isOpen() && !!RV.state.review.editable && !RV.state.diffOn;

  const canStart = () => RV.textEditable() && !(RV.deciding && RV.deciding())
    && $('#composer').hidden && !(RV.sheetOpen && RV.sheetOpen());

  // { block, kind, body, cell, host } for the element at a tapped node; null when it has no
  // editable text. host is what becomes editable.
  function spotAt(node) {
    const body = node && node.closest && node.closest('#doc .blk-body');
    if (!body) return null;
    const block = body.parentElement.dataset.block;
    const b = RV.state.blocks[indexOf(block)];
    if (!b) return null;
    const spot = { block, kind: b.kind, body, cell: null, host: null };
    switch (b.kind) {
      case 'heading': spot.host = body.querySelector('h1, h2, h3, h4, h5, h6'); break;
      case 'list': spot.host = body.querySelector('ul, ol'); break;
      case 'quote': spot.host = body.querySelector('blockquote'); break;
      case 'code': spot.host = body.querySelector('pre code') || body.querySelector('pre'); break;
      // The block's body, not one <p>: an edited paragraph can be two (Enter), sent together.
      case 'paragraph': spot.host = body.querySelector('p') && body.textContent.trim() ? body : null; break;
      case 'table': {
        spot.host = node.closest('th, td');
        spot.cell = spot.host ? cellsOf(body).indexOf(spot.host) : null;
        break;
      }
      default: // question, rule
    }
    return spot.host ? spot : null;
  }

  // Where the finger is. Read before anything on the page changes.
  function caretAt(x, y) {
    if (document.caretPositionFromPoint) {
      const pos = document.caretPositionFromPoint(x, y);
      if (!pos) return null;
      const r = document.createRange();
      r.setStart(pos.offsetNode, pos.offset);
      r.collapse(true);
      return r;
    }
    return document.caretRangeFromPoint ? document.caretRangeFromPoint(x, y) : null;
  }

  function placeCaret(host, range) {
    if (!range || !host.contains(range.startContainer)) {
      range = document.createRange();
      range.selectNodeContents(host);
      range.collapse(false);
    }
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }

  // --- an edit, from the tap to the tap outside ---

  function start(spot, range) {
    const prev = active;
    const { host, kind } = spot;
    const edit = active = { ...spot, done: false, before: htmlOf(spot.kind, spot.body, spot.cell) };
    for (const e of host.querySelectorAll(FIXED)) e.contentEditable = 'false';
    host.contentEditable = kind === 'code' ? 'plaintext-only' : 'true';
    if (!host.isContentEditable) host.contentEditable = 'true';
    host.spellcheck = false; // no red underlines: only the caret shows
    if (kind === 'code') { host.setAttribute('autocorrect', 'off'); host.setAttribute('autocapitalize', 'off'); }
    document.execCommand('defaultParagraphSeparator', false, 'p');
    edit.on = { blur: () => onBlur(edit), keydown: (e) => onKey(edit, e), beforeinput: (e) => onBeforeInput(e), paste: (e) => onPaste(edit, e), input: persist };
    for (const [type, fn] of Object.entries(edit.on)) host.addEventListener(type, fn);
    // Focus goes straight from the last element to this one, so the keyboard stays up.
    host.focus({ preventScroll: true });
    placeCaret(host, range);
    if (prev) finish(prev, true);
    revealCaret();
  }

  // The text here that the server does not have, or null when nothing was changed.
  function changeOf(edit) {
    let html = htmlOf(edit.kind, edit.body, edit.cell);
    if (html === edit.before) return null;
    // Browsers type a space next to formatting as &nbsp;. Keep only what the document had.
    if (!edit.before.includes('&nbsp;')) html = html.replaceAll('&nbsp;', ' ');
    const earlier = saves.get(edit.block, edit.cell);
    return { block: edit.block, cell: edit.cell, html, was: earlier ? earlier.was : edit.before, text: plain(html) };
  }

  function finish(edit, save) {
    if (edit.done) return;
    edit.done = true;
    if (active === edit) active = null;
    const change = save ? changeOf(edit) : null;
    const { host, body, block } = edit;
    for (const [type, fn] of Object.entries(edit.on)) host.removeEventListener(type, fn);
    for (const e of [host, ...host.querySelectorAll('[contenteditable]')]) e.removeAttribute('contenteditable');
    for (const name of ['spellcheck', 'autocorrect', 'autocapitalize']) host.removeAttribute(name);
    host.blur();
    const sel = window.getSelection();
    if (!active && sel.isCollapsed && host.contains(sel.anchorNode)) sel.removeAllRanges();
    if (change) {
      saves.put(change);
      RV.state.texts[indexOf(block)] = body.textContent; // new comments quote the new words
    } else {
      persist();
      if (!save) later.add(block); // Escape: draw the text as it was
    }
    if (refreshLater && !active) { refreshLater = false; later.clear(); RV.refresh(); }
    else for (const b of [...later]) redraw(b);
    flush();
  }

  // Draws a block again, or later when an edit is open in it.
  function redraw(block) {
    if (active && active.block === block) { later.add(block); return; }
    later.delete(block);
    RV.redrawBlock(indexOf(block)); // web/doc.js
  }

  RV.refreshAfterEdit = () => { refreshLater = true; };

  // Another app or tab: keep editing. The keyboard's own Done button lands here too: save.
  function onBlur(edit) {
    if (document.hidden || !document.hasFocus()) return;
    finish(edit, true);
  }

  const emptyItem = (li) => !!li && !li.textContent.trim() && !li.querySelector('img, input, ul, ol, table, pre');

  function onKey(edit, e) {
    if (e.isComposing) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation(); // main.js: Escape also closes the panel
      finish(edit, false);
    } else if (e.key === 'Enter' && (e.metaKey || e.ctrlKey || edit.kind === 'heading' || edit.kind === 'table')) {
      e.preventDefault();
      e.stopPropagation(); // main.js: Cmd+Enter sends the decision
      finish(edit, true);
    } else if (e.key === 'Enter' && edit.kind === 'code') {
      e.preventDefault();
      document.execCommand('insertText', false, '\n');
    } else if (e.key === 'Enter' && edit.kind === 'list') {
      // In an empty top-level bullet the browser would leave the list, which is all that is edited.
      const at = window.getSelection().anchorNode;
      const li = at && (at.nodeType === 1 ? at : at.parentElement).closest('li');
      if (emptyItem(li) && li.parentElement === edit.host) e.preventDefault();
    }
  }

  // Bold and italic are the only formatting an edit can add.
  function onBeforeInput(e) {
    if (/^format/.test(e.inputType) && e.inputType !== 'formatBold' && e.inputType !== 'formatItalic') e.preventDefault();
    if (e.inputType === 'insertFromDrop') e.preventDefault();
  }

  function onPaste(edit, e) {
    e.preventDefault();
    let text = e.clipboardData.getData('text/plain').replace(/\r\n?/g, '\n');
    if (edit.kind === 'heading' || edit.kind === 'table') text = text.replace(/\s+/g, ' ');
    document.execCommand('insertText', false, text);
  }

  // Scrolls only when the keyboard (or the footer) covers the caret.
  function revealCaret() {
    if (!active) return;
    const sel = window.getSelection();
    if (!sel.rangeCount) return;
    const rect = sel.getRangeAt(0).getClientRects()[0];
    if (!rect) return;
    const v = window.visualViewport;
    const bottom = Math.min(v ? v.offsetTop + v.height : window.innerHeight, $('#decide').getBoundingClientRect().top);
    if (rect.bottom > bottom - 8) window.scrollBy(0, rect.bottom - bottom + 24);
  }
  if (window.visualViewport) window.visualViewport.addEventListener('resize', revealCaret);

  // --- saving ---

  // The edit annotation of a block, as the page knows it.
  const editOf = (block) => RV.state.annotations.find((a) => a.kind === 'edit' && a.start_block === block) || null;

  function adoptBlock(data, block) {
    RV.state.annotations = RV.state.annotations.filter((a) => a.kind !== 'edit' || a.start_block !== block);
    if (data.annotation) RV.state.annotations.push(data.annotation);
    if (data.block) RV.state.blocks[indexOf(block)] = data.block;
    redraw(block);
    RV.renderDrawer();
    RV.renderSummary();
  }

  const setAside = (item) => RV.state.drafts.addAside(RV.state.review.id, { text: item.text, quote: words(plain(item.was)), edit: true });

  // The words of some HTML, a line for each paragraph, bullet and cell.
  function plain(html) {
    const tpl = document.createElement('template');
    tpl.innerHTML = html;
    for (const e of tpl.content.querySelectorAll('p, li, br, td, th')) e.after('\n');
    return tpl.content.textContent.replace(/\n\s*\n/g, '\n').trim();
  }

  const saves = createSaves({
    send(it) {
      const known = editOf(it.block);
      return RV.api('PUT', `/api/reviews/${RV.state.review.id}/edits/${it.block}`, {
        cell: it.cell, html: it.html, expected_updated_at: known ? known.updated_at : null, source: RV.state.source,
      });
    },
    saved: (it, data) => adoptBlock(data, it.block),
    stale(it, data) {
      // Text being typed in that block started from the old one too: it goes to the box as well.
      if (active && active.block === it.block) {
        const typed = changeOf(active);
        finish(active, false);
        if (typed) setAside(typed);
        if (!typed || typed.cell !== it.cell) setAside(it);
      } else setAside(it);
      adoptBlock(data, it.block);
      RV.renderUnsent();
      RV.toast('This text changed on another device. Yours is at the top of the page.');
    },
    failed(it, res) {
      RV.renderUnsent();
      RV.apiError(res, 'Could not save the edit.');
    },
    changed: persist,
  });

  function flush() { if (RV.isOpen() && saves.list().length) saves.flush(); }

  // Everything the server does not have goes to the browser's storage, the open edit included.
  function persist() {
    const r = RV.state.review;
    if (!r || !RV.isOpen()) return;
    const items = saves.list();
    const typed = active && changeOf(active);
    RV.state.drafts.saveEdits(r.id, typed ? [...items.filter((it) => keyOf(it.block, it.cell) !== keyOf(typed.block, typed.cell)), typed] : items);
  }

  // A decision waits for this (web/panel.js). False: something was not saved, and a toast said so.
  RV.saveEdits = async function () {
    if (active) finish(active, true);
    return saves.flush({ all: true });
  };

  // Once, when the page has drawn the review: text typed before iOS reloaded the page.
  RV.restoreEdits = function () {
    const r = RV.state.review;
    if (!RV.textEditable()) return; // web/unsent.js offers it back
    const kept = RV.state.drafts.loadEdits(r.id);
    if (!kept.length) return;
    const drawn = new Set();
    for (const it of kept) {
      const body = bodyOf(it.block);
      const there = body && (it.cell == null || cellsOf(body)[it.cell]);
      const b = there && RV.state.blocks[indexOf(it.block)];
      const html = there ? htmlOf(b.kind, body, it.cell) : null;
      const fate = keptFate(it, html, plain(html || ''));
      if (fate === 'lost') setAside(it);
      if (fate === 'restore') drawn.add(it);
    }
    for (const it of drawn) saves.put(it);
    persist();
    for (const it of drawn) redraw(it.block);
    RV.renderUnsent();
    flush();
  };

  // The Discard button of an edit in the "not saved" box.
  RV.discardEdit = function (it) {
    saves.drop(it.block, it.cell);
    const { drafts, review } = RV.state;
    drafts.saveEdits(review.id, drafts.loadEdits(review.id).filter((x) => keyOf(x.block, x.cell) !== keyOf(it.block, it.cell)));
    if (RV.isOpen()) redraw(it.block);
  };

  // The panel's Revert button. The original text comes with the review: DELETE answers nothing.
  RV.revertEdit = async function (a) {
    for (const it of saves.list()) if (it.block === a.start_block) saves.drop(it.block, it.cell);
    await saves.flush();
    const now = editOf(a.start_block);
    if (!now) return;
    const res = await RV.api('DELETE', `/api/reviews/${RV.state.review.id}/annotations/${now.id}`);
    if (!res.ok && res.status !== 404) { RV.apiError(res, 'Could not revert the edit.'); return; }
    await RV.reload();
  };

  // --- taps ---
  // A click starts an edit: iOS shows the keyboard only inside one. pointerup ends it, because a
  // tap on empty space gives iOS no click and no blur.
  const TAP_PX = 10;
  const TAP_MS = 500;
  const OWN = 'a, button, input, textarea, select, summary, label, img'; // taps that do something else
  let press = null;
  let hadSelection = false; // the tap that clears a selection does not start an edit

  document.addEventListener('pointerdown', (e) => {
    press = e.isPrimary ? { x: e.clientX, y: e.clientY, t: e.timeStamp } : null;
    const sel = window.getSelection();
    hadSelection = !active && !!sel && !sel.isCollapsed;
  }, true);
  document.addEventListener('pointercancel', () => { press = null; }, true);
  document.addEventListener('pointerup', (e) => {
    const p = press;
    press = null;
    if (!p || Math.hypot(e.clientX - p.x, e.clientY - p.y) > TAP_PX || e.timeStamp - p.t > TAP_MS) return;
    const t = e.target;
    if (!t.closest) return;
    if (active) {
      const own = t.closest(OWN);
      if (active.host.contains(t) && !(own && own.tagName === 'BUTTON')) return;
      if (!own && spotAt(t)) return; // the click moves the caret there
      finish(active, true);
    } else if (!t.closest('#unsent, #decide')) flush();
  }, true);

  $('#doc').addEventListener('click', (e) => {
    const t = e.target;
    if (e.defaultPrevented || e.button || !t.closest) return;
    if (active && active.host.contains(t)) {
      if (t.closest('a')) e.preventDefault(); // the caret goes into the link's text
      return;
    }
    const sel = window.getSelection();
    const selected = hadSelection || (!active && !!sel && !sel.isCollapsed);
    const spot = !selected && canStart() && !t.closest(OWN) ? spotAt(t) : null;
    if (spot) start(spot, caretAt(e.clientX, e.clientY));
    else if (active) finish(active, true);
  });
})();
`````

- [ ] **Step 4: Connect it to the page**

Change `internal/api/reviewui/web/review.html`:

`````diff
@@ -18,6 +18,7 @@
 <script src="/r/assets/images.js" defer></script>
 <script src="/r/assets/viewer.js" defer></script>
 <script src="/r/assets/select.js" defer></script>
+<script src="/r/assets/edit.js" defer></script>
 <script src="/r/assets/comments.js" defer></script>
 <script src="/r/assets/app.js" defer></script>
 <script src="/r/assets/panel.js" defer></script>
`````

Change `internal/api/reviewui/web/select.js`:

`````diff
@@ -82,6 +82,7 @@
     clearTimeout(timer);
     timer = setTimeout(() => {
       if (!RV.isOpen() || RV.state.diffOn || !$('#composer').hidden) return;
+      if (RV.editing && RV.editing()) { clearPending(); return; } // selecting inside an edit is only that
       const s = selectionAnchor();
       if (s) {
         pending = s.anchor;
`````

Change `internal/api/reviewui/web/findbar.js`:

`````diff
@@ -236,7 +236,7 @@
     const t = e.target;
     const inMenu = t && t.closest && t.closest('[role="menu"]');
     // In the bar, Escape closes it. Elsewhere it does when nothing else is open to close first.
-    if (bar.contains(t) || (!inMenu && $('#composer').hidden)) {
+    if (bar.contains(t) || (!inMenu && $('#composer').hidden && !(RV.editing && RV.editing()))) {
       e.preventDefault();
       e.stopPropagation();
       RV.closeFind();
`````

Change `internal/api/reviewui/web/main.js`:

`````diff
@@ -104,17 +104,19 @@
   // Another device may have annotated or decided: look again when the page comes back, when the
   // network does, and every POLL_MS while it is on screen. Not while drawing the page again
   // would get in the way: a comment being typed, a passage selected, dictation writing to a
-  // field, an answer being saved, or a decision on its way, or a picture open in the viewer.
+  // field, an answer being saved, text being edited or saved, a decision on its way, or a picture
+  // open in the viewer.
   const POLL_MS = 15000;
   const selecting = () => { const s = window.getSelection(); return !!s && !s.isCollapsed; };
   const busy = () => document.hidden || !RV.state.review || RV.state.diffOn || !$('#composer').hidden
     || selecting() || !!(RV.mic && RV.mic.active()) || !!(RV.deciding && RV.deciding())
-    || RV.answersPending() || !!(RV.viewing && RV.viewing())
+    || RV.answersPending() || !!(RV.editsPending && RV.editsPending()) || !!(RV.viewing && RV.viewing())
     || !!$('#decide-menu [aria-expanded="true"]'); // the Decide menu: the tap counts what was seen
   // What a redraw would change. By id: the server lists comments in document order, the page
   // appends the ones made here.
   const comments = (list) => JSON.stringify([...(list || [])].sort((a, b) => a.id - b.id));
   const picks = (list) => JSON.stringify((list || []).map((a) => [a.block, a.selected]).sort());
+  const ofKind = (list, edit) => comments((list || []).filter((a) => (a.kind === 'edit') === edit));
   const sig = (r, annotations, answers) => JSON.stringify([r.status, r.decision, comments(annotations), picks(answers)]);
   const shown = () => sig(RV.state.review, RV.state.annotations, RV.state.answers);
   async function pull(opts) {
@@ -124,7 +126,8 @@
     // A change made here while the request was out is newer than this answer.
     if (!r || busy() || shown() !== before) return;
     if (sig(r, r.annotations, r.answers) !== before) {
-      const news = comments(r.annotations) !== comments(RV.state.annotations) ? 'Comments'
+      const news = ofKind(r.annotations, false) !== ofKind(RV.state.annotations, false) ? 'Comments'
+        : ofKind(r.annotations, true) !== ofKind(RV.state.annotations, true) ? 'Edits'
         : picks(r.answers) !== picks(RV.state.answers) ? 'Answers' : '';
       adopt(r);
       RV.refresh();
@@ -138,6 +141,7 @@
   setInterval(() => pull({ quiet: true }), POLL_MS);
 
   document.addEventListener('keydown', (e) => {
+    if (e.target && e.target.isContentEditable) return; // typing in the text (web/edit.js)
     if (e.key === 'Escape') { RV.closeTransient(); RV.closePanel(); return; }
     if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
       e.preventDefault();
@@ -165,6 +169,7 @@
     RV.buildDecide();
     RV.refresh();
     RV.restoreEditor();
+    if (RV.restoreEdits) RV.restoreEdits(); // web/edit.js
     // Restore once laid out, and again when web fonts settle unless the user scrolled first.
     requestAnimationFrame(() => {
       restoreScroll();
`````

- [ ] **Step 5: Run the tests**

```bash
go test ./internal/api/reviewui
```

Expected: `ok`. It runs all the `node --test` files too.

- [ ] **Step 6: Commit**

```bash
git add internal/api/reviewui
git commit -m "Review page: tap the text to edit it in place" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 6: The dev server takes edits

**Files:**
- Create: `internal/api/reviewui/devserver/edits.go`
- Modify: `internal/api/reviewui/devserver/main.go`
- Test: `internal/api/reviewui/devserver/main_test.go`

It converts with the real `review.ConvertEdit`, so what you see on it is what the server does.

- [ ] **Step 1: Write the failing test**

Change `internal/api/reviewui/devserver/main_test.go`:

`````diff
@@ -1,6 +1,8 @@
 package main
 
 import (
+	"encoding/json"
+	"fmt"
 	"net/http"
 	"net/http/httptest"
 	"regexp"
@@ -79,3 +81,58 @@ func TestDevServerServesImagesOfTheDocument(t *testing.T) {
 		}
 	}
 }
+
+func TestDevServerEditsABlock(t *testing.T) {
+	ts := httptest.NewServer(newServer().handler())
+	defer ts.Close()
+	type reply struct {
+		Code       string      `json:"code"`
+		Annotation *annotation `json:"annotation"`
+		Block      struct {
+			HTML string `json:"html"`
+		} `json:"block"`
+	}
+	do := func(method, path, body string, out any) int {
+		t.Helper()
+		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
+		req.Header.Set("Content-Type", "application/json")
+		res, err := http.DefaultClient.Do(req)
+		if err != nil {
+			t.Fatal(err)
+		}
+		defer res.Body.Close()
+		if out != nil {
+			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
+				t.Fatal(err)
+			}
+		}
+		return res.StatusCode
+	}
+	const path = "/api/reviews/2/edits/b1"
+	var one, again, stale reply
+	if code := do("PUT", path, `{"cell":null,"html":"<p>Two words.</p>","expected_updated_at":null,"source":"web"}`, &one); code != 200 {
+		t.Fatalf("PUT edit: %d", code)
+	}
+	if one.Annotation == nil || one.Annotation.Kind != "edit" || one.Annotation.Body != "Two words." || one.Block.HTML != "<p>Two words.</p>" {
+		t.Fatalf("PUT edit answered %+v", one)
+	}
+	if code := do("PUT", path, `{"cell":null,"html":"<p>Two words.</p>","expected_updated_at":null,"source":"web"}`, &again); code != 200 || again.Annotation.ID != one.Annotation.ID {
+		t.Fatalf("the same save again: %d %+v", code, again)
+	}
+	if code := do("PUT", path, `{"cell":null,"html":"<p>Other words.</p>","expected_updated_at":null,"source":"web"}`, &stale); code != 409 || stale.Code != "stale" || stale.Block.HTML != "<p>Two words.</p>" {
+		t.Fatalf("stale save: %d %+v", code, stale)
+	}
+	var got struct {
+		Editable bool
+		Blocks   []struct{ HTML string }
+	}
+	if do("GET", "/api/reviews/2", "", &got); !got.Editable || got.Blocks[1].HTML != "<p>Two words.</p>" {
+		t.Fatalf("GET after an edit: editable %v, %q", got.Editable, got.Blocks[1].HTML)
+	}
+	if code := do("DELETE", fmt.Sprintf("/api/reviews/2/annotations/%d", one.Annotation.ID), "", nil); code != 204 {
+		t.Fatalf("revert: %d", code)
+	}
+	if do("GET", "/api/reviews/2", "", &got); !strings.Contains(got.Blocks[1].HTML, "A small spec") {
+		t.Fatalf("the original is not back: %q", got.Blocks[1].HTML)
+	}
+}
`````

- [ ] **Step 2: Run it to see it fail**

```bash
go test ./internal/api/reviewui/devserver
```

Expected: `TestDevServerEditsABlock` fails; `PUT edit` answers 404 or 405.

- [ ] **Step 3: Implement**

Create `internal/api/reviewui/devserver/edits.go`:

`````go
package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"time"

	"claudio/internal/review"
)

// editOf is the index of a block's edit in list, or -1.
func editOf(list []annotation, block string) int {
	return slices.IndexFunc(list, func(a annotation) bool { return a.Kind == review.KindEdit && a.StartBlock == block })
}

// drawBlocks is r's blocks with the edits in them. r.Blocks stays the original.
func (s *server) drawBlocks(r *rev) []review.Block {
	out := slices.Clone(r.Blocks)
	for i, b := range out {
		if k := editOf(s.anns[r.ID], b.ID); k >= 0 {
			out[i] = r.draw(b, &s.anns[r.ID][k])
		}
	}
	return out
}

// draw is block b as edited; only its HTML changes.
func (r *rev) draw(b review.Block, edit *annotation) review.Block {
	if edit == nil {
		return b
	}
	drawn, err := review.RenderEditedBlock(r.Content, b.ID, edit.Body, r.stored)
	if err != nil {
		log.Printf("draw %s: %v", b.ID, err)
	}
	b.HTML = drawn.HTML
	return b
}

// putEdit answers like internal/api's putEdit, with the same conversion, over the in-memory
// reviews.
func (s *server) putEdit(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var in struct {
		Cell              *int       `json:"cell"`
		HTML              string     `json:"html"`
		ExpectedUpdatedAt *time.Time `json:"expected_updated_at"`
		Source            string     `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 400, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok {
		writeErr(w, 404, "no such review")
		return
	}
	if rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	i := slices.IndexFunc(rv.Blocks, func(b review.Block) bool { return b.ID == r.PathValue("block") })
	if i < 0 {
		writeErr(w, 404, "no such block")
		return
	}
	b := rv.Blocks[i]
	if b.Kind == "question" || b.Kind == "rule" || (in.Cell != nil) != (b.Kind == "table") {
		writeErr(w, 422, "this block or cell cannot be edited")
		return
	}
	quote := review.Source(rv.Content, b.LineStart, b.LineEnd)
	from := quote
	k := editOf(s.anns[id], b.ID)
	var current *annotation
	if k >= 0 {
		c := s.anns[id][k]
		current = &c
		if c.Body != "" {
			from = c.Body
		}
	}
	body, err := review.ConvertEdit(rv.Content, from, in.HTML, in.Cell)
	if current != nil && err == nil && body == current.Body { // the same save again
		writeJSON(w, 200, map[string]any{"annotation": current, "block": rv.draw(b, current)})
		return
	}
	known := current == nil && in.ExpectedUpdatedAt == nil ||
		current != nil && in.ExpectedUpdatedAt != nil && current.UpdatedAt.Equal(*in.ExpectedUpdatedAt)
	switch {
	case !known:
		writeJSON(w, 409, map[string]any{"error": "this text was changed on another device", "code": "stale",
			"annotation": current, "block": rv.draw(b, current)})
		return
	case errors.Is(err, review.ErrUnconvertible):
		writeErr(w, 422, err.Error())
		return
	case err != nil:
		writeErr(w, 500, err.Error())
		return
	}
	var next *annotation
	if body != quote {
		next = &annotation{ID: s.nextAnn, ReviewID: id, Kind: review.KindEdit, StartBlock: b.ID, EndBlock: b.ID,
			StartOffset: -1, EndOffset: -1, Quote: quote, Body: body, LineStart: b.LineStart, LineEnd: b.LineEnd, Source: in.Source}
		if current != nil {
			next.ID = current.ID
		} else {
			s.nextAnn++
		}
		next.UpdatedAt = time.Now()
	}
	if k >= 0 {
		s.anns[id] = slices.Delete(slices.Clone(s.anns[id]), k, k+1)
	}
	if next != nil {
		s.anns[id] = append(s.anns[id], *next)
	}
	log.Printf("edit of %s: %q -> %q", b.ID, quote, body)
	writeJSON(w, 200, map[string]any{"annotation": next, "block": rv.draw(b, next)})
}
`````

Change `internal/api/reviewui/devserver/main.go`:

`````diff
@@ -24,6 +24,7 @@ import (
 	"strconv"
 	"strings"
 	"sync"
+	"time"
 
 	"claudio/internal/api/reviewui"
 	"claudio/internal/review"
@@ -33,20 +34,21 @@ import (
 var fixtures embed.FS
 
 type annotation struct {
-	ID          int64  `json:"id"`
-	ReviewID    int64  `json:"review_id"`
-	Kind        string `json:"kind"`
-	StartBlock  string `json:"start_block"`
-	EndBlock    string `json:"end_block"`
-	StartOffset int    `json:"start_offset"`
-	EndOffset   int    `json:"end_offset"`
-	Quote       string `json:"quote"`
-	Prefix      string `json:"prefix,omitempty"`
-	Suffix      string `json:"suffix,omitempty"`
-	LineStart   int    `json:"line_start"`
-	LineEnd     int    `json:"line_end"`
-	Body        string `json:"body,omitempty"`
-	Source      string `json:"source"`
+	ID          int64     `json:"id"`
+	ReviewID    int64     `json:"review_id"`
+	Kind        string    `json:"kind"`
+	StartBlock  string    `json:"start_block"`
+	EndBlock    string    `json:"end_block"`
+	StartOffset int       `json:"start_offset"`
+	EndOffset   int       `json:"end_offset"`
+	Quote       string    `json:"quote"`
+	Prefix      string    `json:"prefix,omitempty"`
+	Suffix      string    `json:"suffix,omitempty"`
+	LineStart   int       `json:"line_start"`
+	LineEnd     int       `json:"line_end"`
+	Body        string    `json:"body,omitempty"`
+	Source      string    `json:"source"`
+	UpdatedAt   time.Time `json:"updated_at"`
 }
 
 type rev struct {
@@ -68,10 +70,13 @@ type rev struct {
 	DecidedSource    string         `json:"decided_source,omitempty"`
 	AnnotationCount  int            `json:"annotation_count"`
 	URL              string         `json:"url"`
+	Editable         bool           `json:"editable,omitempty"`
 	Content          string         `json:"content,omitempty"`
 	Blocks           []review.Block `json:"blocks,omitempty"`
 	Annotations      []annotation   `json:"annotations,omitempty"`
 	Answers          []answer       `json:"answers,omitempty"`
+
+	stored map[string]review.ImageSource // the document's pictures, to draw a block again
 }
 
 type answer struct {
@@ -136,14 +141,15 @@ func (s *server) addDoc(path string) error {
 	if err != nil {
 		return err
 	}
-	blocks, err := review.RenderImages(string(b), s.loadImages(filepath.Dir(path), string(b)))
+	stored := s.loadImages(filepath.Dir(path), string(b))
+	blocks, err := review.RenderImages(string(b), stored)
 	if err != nil {
 		return err
 	}
 	s.revs[3] = &rev{
 		ID: 3, Version: 1, App: "claudio", Machine: "pc", Path: path,
 		Title: filepath.Base(path), Summary: "A document loaded with -doc.",
-		Status: "open", URL: "/r/3", Content: string(b), Blocks: blocks,
+		Status: "open", URL: "/r/3", Content: string(b), Blocks: blocks, stored: stored,
 	}
 	return nil
 }
@@ -189,7 +195,9 @@ func (s *server) get(id int64, full bool) (rev, bool) {
 	}
 	c := *r
 	c.AnnotationCount = len(s.anns[id])
+	c.Editable = c.Status == "open"
 	if full {
+		c.Blocks = s.drawBlocks(r)
 		c.Annotations = append([]annotation{}, s.anns[id]...)
 		for b, sel := range s.picks[id] {
 			c.Answers = append(c.Answers, answer{b, sel})
@@ -256,6 +264,7 @@ func (s *server) handler() http.Handler {
 	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.patchAnnotation))
 	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.deleteAnnotation))
 	mux.HandleFunc("PUT /api/reviews/{id}/answers/{block}", s.jsonOnly(s.putAnswer))
+	mux.HandleFunc("PUT /api/reviews/{id}/edits/{block}", s.jsonOnly(s.putEdit))
 	mux.HandleFunc("POST /api/reviews/{id}/decision", s.jsonOnly(s.decide))
 	reviewui.Mount(mux)
 	return mux
@@ -294,7 +303,7 @@ func (s *server) addAnnotation(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 422, "kind, start_block, end_block and quote are required")
 		return
 	}
-	a.ID, a.ReviewID = s.nextAnn, id
+	a.ID, a.ReviewID, a.UpdatedAt = s.nextAnn, id, time.Now()
 	s.nextAnn++
 	s.anns[id] = append(s.anns[id], a)
 	writeJSON(w, 201, a)
@@ -318,7 +327,7 @@ func (s *server) patchAnnotation(w http.ResponseWriter, r *http.Request) {
 	}
 	for i := range s.anns[id] {
 		if s.anns[id][i].ID == aid {
-			s.anns[id][i].Body = in.Body
+			s.anns[id][i].Body, s.anns[id][i].UpdatedAt = in.Body, time.Now()
 			writeJSON(w, 200, s.anns[id][i])
 			return
 		}
`````

- [ ] **Step 4: Run the tests**

```bash
gofmt -l internal/api/reviewui; go vet ./internal/api/reviewui/... && go test ./internal/api/reviewui/...
```

Expected: `gofmt` lists nothing, and both packages are `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui
git commit -m "Review dev server: accept edits" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 7: Check it in a browser, then everything

**Files:** none, unless a check finds a problem.

- [ ] **Step 1: Make a document with every kind of block**

```bash
cat > /tmp/edit-check.md <<'MD'
# Retries

The upload retries **five** times and then `shows` an error to the [user](https://example.com).

- Wait one second between tries
- Keep the file on disk
  - nested bullet

> A quote here.

```go
func main() {
}
```

| Field | Type |
|-------|------|
| name  | string |

Last paragraph.
MD
./dev-review -doc /tmp/edit-check.md -addr 127.0.0.1:47443
```

Leave it running and open `http://127.0.0.1:47443/r/3`.

- [ ] **Step 2: Go through the page**

Use the chrome-devtools CLI or a browser window. Each line is one check:

- Click after "five": a caret, no outline, and nothing moves. Type, click the empty margin: the footer says "1 edit", with no message.
- Click a second paragraph while the first is open: the first saves and the caret is in the second.
- Enter in the paragraph makes a second one. Enter in the title and in a cell saves. Enter in a list adds a bullet; Enter again in that empty bullet does nothing. Enter in the code adds a line.
- Type in the "string" cell, then in the "name" cell: both stay, and the panel has one entry for the table.
- Escape puts the text back. Cmd+Enter (Ctrl+Enter) saves and sends no decision. Typing `c`, `j` and `n` types them.
- Drag over words: the Comment bar shows. The click that clears the selection starts no edit. The next click does.
- Comment on "then", then change words before it: the highlight moves along. Delete "then": the panel says "The text was edited".
- Click the link: it opens. Click inside its text while the paragraph is being edited: the caret goes there.
- Delete all of "Last paragraph.": the paragraph is gone. Revert in the panel brings it back.
- Type in the quote and reload the page without clicking outside: the text is there and saved.
- Stop the dev server, edit the title, click outside: an error message shows and your text stays. Choose Approve: no decision is sent. (A restarted dev server has lost its edits, so end this check here.)
- Restart, edit a paragraph and choose Approve without clicking outside first: the terminal prints the feedback with the edit in it.
- Open `/r/1` (closed): a click on text does nothing, and inline code copies.

Expected: all as described, with no error in the console.

- [ ] **Step 3: Run the whole gate**

```bash
.claudio/check
```

Expected: it ends without an error. `scripts/build-reviewui --check` must report no difference in `web/dist`.

- [ ] **Step 4: Check the keyboard on the iPhone and the Mac**

Automated tests cannot show this. On a phone on the same network, run `./dev-review -doc /tmp/edit-check.md -addr 0.0.0.0:4611` and open `/r/3?client=ios`; after the server is deployed, use a real review in the app. If nobody can do it during this task, list these checks in the `complete_task` summary as not done.

- The keyboard comes up on the first tap, with the caret under the finger.
- Nothing moves or zooms when the caret appears, in the code block too. If iOS zooms on code, whose text is 13 px, change the `viewport` tag in `review.html` to `content="width=device-width, initial-scale=1, maximum-scale=1, viewport-fit=cover"`. iOS still lets the user pinch.
- A tap on empty space closes the keyboard and saves. So does the keyboard's Done button.
- Moving between two paragraphs, and between two cells, keeps the keyboard up.
- A tap on a paragraph near the bottom scrolls it above the keyboard.
- Autocorrect works, and no red underlines appear.
- A long press still selects text for Comment and Delete.
- Switching to another app and back keeps the text.

- [ ] **Step 5: Commit any fix**

```bash
git add internal/api/reviewui
git commit -m "Review page: fixes from the browser check" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

Skip this step when nothing changed. The iOS and Mac apps do not change, so there is no app to deploy: the page ships with the server.
