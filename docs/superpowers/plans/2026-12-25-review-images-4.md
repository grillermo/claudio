# Review Images, Phases 4 and 5: Teaching Writers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Tell every agent that a reviewed document can show real images, and give it one command that renders an HTML mockup to PNG on any of the machines.

**Architecture:** The short rule goes in the `create_review` tool description (every agent sees it), the user-facing rules in `docs/document-review-guide.md`, and the recipe in `agents-configs/reference/document-review.md`. `agents-configs/bin/html-to-png` is a dependency-free Node script that finds the machine's Chromium and drives it over the DevTools protocol.

**Tech Stack:** Go (`internal/proxy`), Markdown, Node (no packages), POSIX sh tests, headless Chromium / Google Chrome / Playwright's Chromium.

**Spec:** `docs/superpowers/specs/2026-12-25-review-images-design.md`, section 7 and phases 4 and 5 of section 10, with the rules of sections 3 and 6.

## Global Constraints

- **Phases 1 to 3 must be merged and deployed first** (other plans own them: server, publishing, page). Task 0 checks this. Agents must not be told about images before images work.
- Two repos: `claudio` (your task worktree) and `~/c/agents-configs` (its own repo, branch `main`, live: files there affect sessions as soon as they are saved). Commit in each separately; never push. git-sync carries `agents-configs` to the other machines.
- In `agents-configs`, run `git status --short` first and stage only the files this plan names.
- Read `~/c/agents-configs/reference/my-machines.md` before any SSH. Use `command ssh` and `command scp`. Never SSH into the machine you are on.
- Image rules, copied from the spec: PNG and JPEG only; 5 MiB and 25 megapixels per image; 20 different images per document; relative path from the document's folder; files in `images/<document name>/`, committed with the document.
- iPhone size for mockups: 390×844. Images are rendered at double resolution.
- No iOS or Mac build changes, so nothing to deploy to the phone.

## Why `html-to-png` does not use `--screenshot`

The spec's command (`chromium --headless --screenshot --window-size=390,844`) was tried on the three machines on 2026-12-25 and is not reliable:

- headless Chrome does not make its window narrower than 500: on the PC a script at load saw `500x757`;
- on the immunemac (Chrome 159) the picture was laid out 500 wide, cropped to 390, and its bottom strip was sometimes unpainted or repeated, differently on each run, with every flag tried.

The script in Task 4 sets the viewport with `Emulation.setDeviceMetricsOverride` over `--remote-debugging-pipe`. It and its test were run on the PC, the immunemac and the Mac Mini on 2026-12-25: they passed, and five renders of the same page were byte-identical on each machine. Do not "simplify" it back to `--screenshot`.

## File Structure

| File | Change | Responsibility |
|---|---|---|
| `internal/proxy/review.go` | Modify | One paragraph in `createReviewDescription` |
| `internal/proxy/review_test.go` | Modify | Assert that paragraph |
| `docs/document-review-guide.md` | Modify | Image rules, viewer, corrected limits |
| `docs/ROADMAP.md` | Modify | One line for the whole feature |
| `~/c/agents-configs/bin/html-to-png` | Create | HTML page → PNG |
| `~/c/agents-configs/tests/html-to-png.test.sh` | Create | Its test |
| `~/c/agents-configs/reference/document-review.md` | Modify | The recipe |
| `~/c/agents-configs/AGENTS.md` | Modify | List the new test |

---

### Task 0: Check that images work

**Files:** none.

- [ ] **Step 1: Check the code is on this branch**

```bash
grep -rn "review-images" internal/api internal/proxy | head
grep -rn "func Images" internal/review
ls internal/api/reviewui
```

Expected: the upload and serving routes in `internal/api`, the upload call in `internal/proxy`, and `func Images(` in `internal/review`.

- [ ] **Step 2: Check the running server has it**

```bash
curl -s -o /dev/null -w '%{http_code}\n' -m 5 -X PUT --data-binary x \
  "http://192.168.1.3:4610/api/review-images/$(printf '0%.0s' $(seq 64))"
```

Expected: a 4xx that rejects the upload (the hash does not match), **not** `404` or `405`. A server without phase 1 answers `404`.

- [ ] **Step 3: Stop if either check fails**

Do not write any of the instructions. In a Claudio task call `ask_question` saying which check failed and that phases 4 and 5 wait for phases 1 to 3; otherwise tell the user.

---

### Task 1: The `create_review` description

**Files:**
- Modify: `internal/proxy/review.go` (the `createReviewDescription` constant)
- Test: `internal/proxy/review_test.go`

**Interfaces:**
- Produces: the paragraph beginning `Images: show screens and layouts as real images`, the only place every agent learns of the feature.

- [ ] **Step 1: Write the failing test**

Add to `internal/proxy/review_test.go`, after `TestCreateReviewDescriptionSaysEveryApprovalIsHandedOn` (`strings` and `testing` are already imported):

```go
func TestCreateReviewDescriptionTellsWritersToUseImages(t *testing.T) {
	for _, want := range []string{
		"never as ASCII art",
		"committed PNG or JPEG",
		"path relative to the document",
		"one image per option inside a radio fence",
		`bold name ("**A. Bubbles**")`,
		"rendering it to PNG",
	} {
		if !strings.Contains(createReviewDescription, want) {
			t.Errorf("create_review description lacks %q", want)
		}
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/proxy -run TestCreateReviewDescription -v`
Expected: `TestCreateReviewDescriptionTellsWritersToUseImages` FAILS with six `lacks` lines; the other description tests pass.

- [ ] **Step 3: Add the paragraph**

In `internal/proxy/review.go` the constant ends with `...with every option listed, the chosen ones as [x], and unanswered questions marked.` followed by a backtick. Replace that ending with (the closing backtick moves to the end of the new paragraph):

```go
The answers are sent with the user's decision: they are in the revision task's prompt after "send feedback", in the task's approval note after an approval, and in get_review's feedback, with every option listed, the chosen ones as [x], and unanswered questions marked.
Images: show screens and layouts as real images, never as ASCII art. Reference a committed PNG or JPEG with a path relative to the document. When you offer visual alternatives, give one image per option inside a radio fence and start each option with a bold name ("**A. Bubbles**"). Make a mockup by writing HTML and rendering it to PNG.`
```

If phase 2 already added a sentence about images to this constant, keep its facts and remove only what this paragraph repeats.

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/proxy; go vet ./internal/proxy && go test ./internal/proxy ./internal/mcpremote`
Expected: `gofmt` prints nothing; both packages `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/proxy/review.go internal/proxy/review_test.go
git commit -m "Tell writers in create_review to show real images"
```

---

### Task 2: The how-to guide

**Files:**
- Modify: `docs/document-review-guide.md`

- [ ] **Step 1: Check the text below against what phases 1 to 3 built**

```bash
grep -rn "cannot store images\|is not accepted\|cannot be used\|not available" internal cmd --include=*.go --include=*.js --include=*.css | grep -v _test
grep -rn "images changed\|image changed\|'Choose'\|Chosen\|>Choose<" internal --include=*.go --include=*.js --include=*.html | grep -v _test
```

The text in Steps 2 to 5 comes from the spec. Where the code differs (a label, a limit, a message), the code wins: write what it does.

- [ ] **Step 2: Add the Images section**

Insert before the line `## The four decisions`:

`````markdown
## Images

A document can show real images: screenshots, mockups, diagrams. Use them for any screen, layout
or visual choice, never ASCII drawings. Reference a PNG or JPEG with ordinary markdown, and put one
in each option to choose between proposals:

````markdown
![The template list, with two templates](images/message-templates/list.png)

```radio
How should a template's messages look while editing?
- **A. Bubbles** (recommended)
  Same look as the chat.
  ![A: messages as chat bubbles](images/message-templates/a-bubbles.png)
- **B. Rows**
  More messages fit on the screen.
  ![B: messages as compact rows](images/message-templates/b-rows.png)
```
````

Keep the files in `images/<document name>/` beside the document and **commit them with it**: a
revision task works in another checkout, where an uncommitted image is missing.

`create_review` and `claudio review` upload the images, and `claudio-server` stores and serves them.

| Reference | What happens |
|---|---|
| Relative path | Resolved from the document's folder; for a review sent as `content`, from the session's directory |
| Absolute path | Accepted under the same path rules |
| `http://` or `https://` | Not downloaded. The page shows a link with the alt text, and the publish warns |
| `data:` | Works, and counts toward the 1 MiB document |
| Inside a normal code block | Ignored: it is code. `radio` and `checkbox` blocks are read |

Percent-encoded names work (`my%20list.png`, or `<my list.png>`).

| Rule | Value |
|---|---|
| Formats | PNG and JPEG, checked by content and by extension (`.png`, `.jpg`, `.jpeg`) |
| Size | 5 MiB per image |
| Dimensions | 25 megapixels per image |
| Count | 20 different images per document |
| Location | After symlinks, inside the session's directory or `~/c` |
| Kind of file | Regular and not empty |

SVG, WebP, GIF and HEIC are refused. Convert an SVG with
`rsvg-convert -w 1200 -o flow.png flow.svg`. If any image breaks a rule, **no review is created**
and one message lists every problem with its line number.

### On the page

A question with an image in any option shows image cards: one per row on the iPhone, two on the Mac
or any window from 700 px wide.

- **Tap the text, the radio button or the card's margin** to pick the option.
- **Tap the image** to open it full screen. That never changes your pick.

In the full-screen view, tap the image to switch between fit and actual size (pinch works too).
**Previous** and **Next** (arrow keys on the Mac) move between the images of the same question,
**Choose** picks the one you are looking at (**Chosen** when it already is; tap to clear),
**Comment** comments on that image, and **Close** or Escape goes back. An image outside a question
has only Comment and Close. After a decision, Choose and Comment are hidden.

A comment on an image covers the whole image. It appears in **Notes** and in the agent's feedback
with the quote `Image <path>: <alt text>`, and the page outlines the image.

### Versions of images

A redrawn image with the same file name is a new version, and the change summary counts it
(`+3 / -1 lines, 2 images changed`). Each version keeps its own images. `get_review` returns
`images`: reference, full URL, width and height. A revision of a `content` review may repeat a
reference whose file is gone, and the previous version's image is reused; for a file review a
missing image is an error.

Stored images live in `data/review-images/` next to the database and are **not backed up**; the
originals are in git. A lost image shows as "Image not available". The daily job that prunes old
reviews also deletes images no review uses.
`````

- [ ] **Step 3: Say what publishing again does**

Replace

```markdown
Publishing the same file again unchanged returns the same review, not a new version. Publishing
a changed file while a review
```

with

```markdown
Publishing the same file again with the same text and images returns the same review, not a new
version. Publishing a changed file while a review
```

- [ ] **Step 4: Correct the limits section**

Under `## Tips and limits`, replace

```markdown
- Code or PR diffs, images and live web pages are not supported; use Plannotator for those.
```

with

```markdown
- **Images:** PNG and JPEG only, 5 MiB and 25 megapixels each, 20 per document; see
  [Images](#images).
- Not supported: drawing on images, video, PDF, HTML pages, image-to-image diffs, thumbnails, and
  attaching images to your own comments. Code or PR diffs and live web pages are not supported
  either.
- A session open since before images shipped keeps its old `claudio-proxy`, and its local images
  show "Image not available" until it restarts. A new proxy with an old server says to update
  `claudio-server`.
```

(The old line's Plannotator advice goes: Plannotator is retired.)

- [ ] **Step 5: Check the result**

```bash
grep -n "images are\|Plannotator\|^## Images" docs/document-review-guide.md
```

Expected: exactly one `## Images`, and no line saying images are not supported or recommending Plannotator.

- [ ] **Step 6: Commit**

```bash
git add docs/document-review-guide.md
git commit -m "Guide: images in document reviews"
```

---

### Task 3: The roadmap line

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Add one line**

Run `grep -n -i "image" docs/ROADMAP.md`. If an earlier phase already added a line for this feature, replace it; otherwise add this one as the last item of the list that ends just above the `---` before `## 4. Orchestrator Prompt & Schema (M8)`:

```markdown
- [x] **Real images in document reviews (task #906, not deployed yet):** a reviewed document's PNG and JPEG files are uploaded by `create_review` / `claudio review`, stored and served by `claudio-server` (`data/review-images`, not backed up), shown as image cards with a full-screen viewer and comments on images, and taught to writers by the tool description and `agents-configs` (`bin/html-to-png`). See [the spec](superpowers/specs/2026-12-25-review-images-design.md) and [the guide](document-review-guide.md#images).
```

If Task 0 showed the server already runs it (it did, or you stopped), drop `, not deployed yet`.

- [ ] **Step 2: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Roadmap: real images in document reviews"
```

---

### Task 4: `html-to-png`

**Files:**
- Create: `~/c/agents-configs/bin/html-to-png` (mode 755)
- Create: `~/c/agents-configs/tests/html-to-png.test.sh`
- Modify: `~/c/agents-configs/AGENTS.md` (the list under "Tests are standalone")

**Interfaces:**
- Produces: `~/c/agents-configs/bin/html-to-png <page.html> <out.png> [WIDTHxHEIGHT]`, default `390x844`. Prints the output's absolute path; exit 1 with `html-to-png: <reason>` on failure. Environment: `HTML_TO_PNG_BROWSER`, `HTML_TO_PNG_TIMEOUT` (seconds, default 60). Task 5 documents exactly this.

It is run by its full path, so `install.sh` needs no change.

- [ ] **Step 1: Write the failing test**

Create `~/c/agents-configs/tests/html-to-png.test.sh`:

````sh
#!/bin/sh
# bin/html-to-png: the picture has the size asked for, the page sees exactly that
# viewport, and failures say why and leave nothing behind.
# The subshell exports below are meant to stay inside their subshell.
# shellcheck disable=SC2030,SC2031
set -eu

ROOT_DIR=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
SCRIPT="$ROOT_DIR/bin/html-to-png"

fail() {
  printf '%s\n' "$1" >&2
  exit 1
}

command -v node >/dev/null 2>&1 || { echo "skipped: no node"; exit 0; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/profiles"
export TMPDIR="$tmp/profiles"

size_of() {
  node -e 'const b = require("fs").readFileSync(process.argv[1]); console.log(b.readUInt32BE(16) + "x" + b.readUInt32BE(20))' "$1"
}

# expect_error <text in the message> <arguments for html-to-png...>
expect_error() {
  want=$1
  shift
  if got=$("$SCRIPT" "$@" 2>&1); then
    fail "expected a failure ($want), got success: $got"
  fi
  case $got in
    *"$want"*) ;;
    *) fail "expected '$want' in: $got" ;;
  esac
}

# Green only when both CSS and a script at load see 390x844; red otherwise.
cat >"$tmp/probe #1 & 50%.html" <<'HTML'
<!doctype html><style>html,body{margin:0;height:100%;background:#c00}
@media (width:390px) and (height:844px){body.js{background:#0a0}}</style>
<body><script>if (innerWidth === 390 && innerHeight === 844) document.body.className = 'js'</script></body>
HTML
echo '<!doctype html><style>html,body{margin:0;height:100%;background:#0a0}</style><body></body>' >"$tmp/green.html"

expect_error usage
expect_error "size must be WIDTHxHEIGHT" "$tmp/green.html" "$tmp/out.png" 390
expect_error "no such page" "$tmp/nope.html" "$tmp/out.png"
(export HTML_TO_PNG_BROWSER=/nope; expect_error "cannot start the browser" "$tmp/green.html" "$tmp/out.png")
printf '#!/bin/sh\nexec sleep 30\n' >"$tmp/stuck"
chmod +x "$tmp/stuck"
(export HTML_TO_PNG_BROWSER="$tmp/stuck" HTML_TO_PNG_TIMEOUT=2
  expect_error "no screenshot after 2 s" "$tmp/green.html" "$tmp/out.png")

if ! out=$("$SCRIPT" "$tmp/probe #1 & 50%.html" "$tmp/new/dir/probe.png" 2>&1); then
  case $out in
    *"no Chromium or Chrome found"*) echo "skipped the renders: no browser"; exit 0 ;;
    *) fail "$out" ;;
  esac
fi
"$SCRIPT" "$tmp/green.html" "$tmp/green.png" >/dev/null
[ "$(size_of "$tmp/new/dir/probe.png")" = 780x1688 ] || fail "default size: $(size_of "$tmp/new/dir/probe.png")"
cmp -s "$tmp/new/dir/probe.png" "$tmp/green.png" || fail "the page did not see a 390x844 viewport"

"$SCRIPT" "$tmp/green.html" "$tmp/wide.png" 1440x900 >/dev/null
[ "$(size_of "$tmp/wide.png")" = 2880x1800 ] || fail "1440x900: $(size_of "$tmp/wide.png")"

left=$(find "$tmp/profiles" -maxdepth 1 -name 'html-to-png.*')
[ -z "$left" ] || fail "profiles left behind: $left"

echo "html-to-png: ok"
````

- [ ] **Step 2: Run it to see it fail**

```bash
cd ~/c/agents-configs && git status --short && sh tests/html-to-png.test.sh
```

Expected: `git status` shows only the new test; the test FAILS with `expected 'usage' in: ...` and the shell's message that `bin/html-to-png` does not exist.

- [ ] **Step 3: Write the script**

Create `~/c/agents-configs/bin/html-to-png`:

````javascript
#!/usr/bin/env node
// Render an HTML page to a PNG at double resolution with whichever Chromium
// this machine has.
//
//   html-to-png <page.html> <out.png> [WIDTHxHEIGHT]    (default 390x844, an iPhone)
//
// The page sees a viewport of exactly that size; what does not fit is cut off.
// HTML_TO_PNG_BROWSER overrides the browser, HTML_TO_PNG_TIMEOUT the limit in
// seconds (default 60).
//
// It drives the browser over the DevTools protocol because --screenshot cannot:
// headless Chrome lays out at least 500 wide, and on macOS it sometimes leaves
// the bottom of the picture unpainted.
'use strict'

const { spawn } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')

class Failure extends Error {}

function executable (file) {
  try {
    fs.accessSync(file, fs.constants.X_OK)
    return fs.statSync(file).isFile()
  } catch {
    return false
  }
}

function list (dir) {
  try {
    return fs.readdirSync(dir)
  } catch {
    return []
  }
}

// The newest Playwright download of one kind, such as "chromium".
function playwright (kind, binaries) {
  const home = os.homedir()
  const found = []
  for (const root of [path.join(home, 'Library/Caches/ms-playwright'), path.join(home, '.cache/ms-playwright')]) {
    for (const name of list(root)) {
      const match = name.match(/^(.*)-(\d+)$/)
      if (!match || match[1] !== kind) continue
      for (const platform of list(path.join(root, name))) {
        const file = binaries.map(b => path.join(root, name, platform, b)).find(executable)
        if (file) found.push({ revision: Number(match[2]), file })
      }
    }
  }
  return found.sort((a, b) => b.revision - a.revision)[0]?.file
}

function findBrowser () {
  if (process.env.HTML_TO_PNG_BROWSER) return process.env.HTML_TO_PNG_BROWSER
  const onPath = ['chromium', 'chromium-browser', 'google-chrome-stable', 'google-chrome']
    .flatMap(name => (process.env.PATH || '').split(path.delimiter).map(dir => path.join(dir, name)))
  const apps = [
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium'
  ]
  return [...onPath, ...apps].find(executable) ||
    playwright('chromium_headless_shell', ['chrome-headless-shell', 'headless_shell']) ||
    playwright('chromium', [
      'Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing',
      'Chromium.app/Contents/MacOS/Chromium',
      'chrome'
    ])
}

// DevTools over file descriptors 3 and 4: JSON messages ended by a NUL byte.
function devtools (child) {
  const waiting = new Map()
  const events = new Map()
  let buffer = ''
  let id = 0
  let dead = null
  const fail = error => {
    dead = error
    for (const { reject } of [...waiting.values(), ...events.values()]) reject(error)
  }
  child.on('error', error => fail(new Failure(`cannot start the browser: ${error.message}`)))
  child.on('exit', () => fail(new Failure('the browser quit before the screenshot')))
  child.stdio[3].on('error', () => {})
  child.stdio[4].setEncoding('utf8')
  child.stdio[4].on('data', chunk => {
    const parts = (buffer + chunk).split('\0')
    buffer = parts.pop()
    for (const message of parts.map(part => JSON.parse(part))) {
      const call = waiting.get(message.id)
      if (call) {
        waiting.delete(message.id)
        if (message.error) call.reject(new Failure(message.error.message))
        else call.resolve(message.result)
      } else if (events.has(message.method)) {
        events.get(message.method).resolve(message.params)
      }
    }
  })
  return {
    send (method, params = {}, sessionId) {
      return new Promise((resolve, reject) => {
        if (dead) return reject(dead)
        waiting.set(++id, { resolve, reject })
        child.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + '\0')
      })
    },
    once (method) {
      const event = new Promise((resolve, reject) => events.set(method, { resolve, reject }))
      event.catch(() => {})
      return event
    }
  }
}

async function capture (cdp, url, width, height) {
  const { targetId } = await cdp.send('Target.createTarget', { url: 'about:blank' })
  const { sessionId } = await cdp.send('Target.attachToTarget', { targetId, flatten: true })
  const page = (method, params) => cdp.send(method, params, sessionId)
  await page('Page.enable')
  await page('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 2, mobile: false })
  const loaded = cdp.once('Page.loadEventFired')
  const { errorText } = await page('Page.navigate', { url })
  if (errorText) throw new Failure(`cannot load the page: ${errorText}`)
  await loaded
  // Fonts, then two frames so that what they changed is painted.
  await page('Runtime.evaluate', {
    expression: 'document.fonts.ready.then(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))))',
    awaitPromise: true
  })
  const { data } = await page('Page.captureScreenshot', { format: 'png' })
  return Buffer.from(data, 'base64')
}

async function main (args) {
  if (args.length < 2 || args.length > 3) throw new Failure('usage: html-to-png <page.html> <out.png> [WIDTHxHEIGHT]')
  const [page, out, size = '390x844'] = args
  const match = size.match(/^([1-9]\d*)x([1-9]\d*)$/)
  if (!match) throw new Failure(`size must be WIDTHxHEIGHT, not ${size}`)
  if (!fs.existsSync(page)) throw new Failure(`no such page: ${page}`)
  const browser = findBrowser()
  if (!browser) throw new Failure('no Chromium or Chrome found; set HTML_TO_PNG_BROWSER')

  fs.mkdirSync(path.dirname(path.resolve(out)), { recursive: true })
  fs.rmSync(out, { force: true })
  // A profile of its own, so a browser the user has open does not take the request.
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'html-to-png.'))
  const child = spawn(browser, [
    '--headless', '--remote-debugging-pipe', '--hide-scrollbars', '--no-first-run',
    '--no-default-browser-check', `--user-data-dir=${profile}`
  ], { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] })
  const cdp = devtools(child)
  const closed = new Promise(resolve => child.on('close', resolve).on('error', resolve))
  const seconds = Number(process.env.HTML_TO_PNG_TIMEOUT) || 60
  let timer
  try {
    const png = await Promise.race([
      capture(cdp, pathToFileURL(page).href, Number(match[1]), Number(match[2])),
      new Promise((resolve, reject) => {
        timer = setTimeout(() => reject(new Failure(`no screenshot after ${seconds} s`)), seconds * 1000)
      })
    ])
    fs.writeFileSync(out, png)
    console.log(path.resolve(out))
  } finally {
    clearTimeout(timer)
    // Ask first: a killed browser leaves helpers that still write to the profile.
    cdp.send('Browser.close').catch(() => {})
    const kill = setTimeout(() => child.kill('SIGKILL'), 5000)
    await closed
    clearTimeout(kill)
    fs.rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 })
  }
}

main(process.argv.slice(2)).catch(error => {
  console.error(`html-to-png: ${error instanceof Failure ? error.message : error.stack}`)
  process.exitCode = 1
})
````

```bash
chmod +x ~/c/agents-configs/bin/html-to-png
```

- [ ] **Step 4: Run the test on the PC**

```bash
cd ~/c/agents-configs && shellcheck tests/html-to-png.test.sh && node --check bin/html-to-png && sh tests/html-to-png.test.sh
```

Expected: `html-to-png: ok` (about 10 s).

- [ ] **Step 5: Run the test on both Macs**

git-sync has not carried the files yet, so copy them to a temporary folder. A plain SSH shell has no `node` on its `PATH`, hence the export. An unreachable Mac is reported, not retried.

```bash
cd ~/c/agents-configs
for h in immunemac macmini; do
  echo "== $h"
  dir=$(command ssh -o BatchMode=yes -o ConnectTimeout=10 "$h" 'mktemp -d /tmp/h2p.XXXXXX') || continue
  command scp -qr bin tests "$h:$dir/"
  command ssh -o BatchMode=yes "$h" "export PATH=\$HOME/.nvm/versions/node/\$(ls \$HOME/.nvm/versions/node | tail -1)/bin:/opt/homebrew/bin:\$PATH; sh $dir/tests/html-to-png.test.sh; rm -rf $dir"
done
```

Expected: `html-to-png: ok` for each. A `skipped` line is a failure here: all three machines have Node and a browser.

- [ ] **Step 6: List the test**

In `~/c/agents-configs/AGENTS.md`, in the bullet of commands under "Tests are standalone, no runner:", add `` `sh tests/html-to-png.test.sh`, `` before `` `sh tests/visual-diff.test.sh` ``.

- [ ] **Step 7: Commit**

```bash
cd ~/c/agents-configs
git add bin/html-to-png tests/html-to-png.test.sh AGENTS.md
git commit -m "html-to-png: render a mockup page to PNG on any machine"
git status --short
```

Expected: empty status (unless there were unrelated changes before you started).

---

### Task 5: The recipe for agents

**Files:**
- Modify: `~/c/agents-configs/reference/document-review.md`

**Interfaces:**
- Consumes: `html-to-png` from Task 4.

- [ ] **Step 1: Add the recipe**

Insert before the line `` ## What `create_review` cannot show ``:

`````markdown
## Images in a reviewed document

The user reads the review on a phone and picks between proposals by looking at them. Show screens,
layouts and visual choices as real PNG or JPEG images, never as ASCII art. Flows and data models can
stay as text or tables.

Put the files in `images/<document name>/` beside the document, reference them with a relative path,
and **commit them with the document** (a revision task works in another checkout):

````markdown
```radio
How should a template's messages look while editing?
- **A. Bubbles** (recommended)
  Same look as the chat.
  ![A: messages as chat bubbles](images/message-templates/a-bubbles.png)
- **B. Rows**
  More messages fit on the screen.
  ![B: messages as compact rows](images/message-templates/b-rows.png)
```
````

One image per option, and start each option with a bold name. Limits: PNG and JPEG only, 5 MiB and
25 megapixels per image, 20 images per document. One bad image and no review is created; the error
lists every problem with its line.

### Making the images

1. **Existing screens:** take a real screenshot, from the browser for a web app or with
   `xcrun simctl io booted screenshot out.png` for an iOS simulator.
2. **New screens:** write one small HTML page per proposal with the app's real colors, fonts and
   text, sized for the device (390×844 for an iPhone).
3. **Render it** at double resolution, so text is sharp on the phone:

   ```bash
   ~/c/agents-configs/bin/html-to-png a-bubbles.html images/message-templates/a-bubbles.png 390x844
   ```

   It works on PC-linux and the Macs (it finds Chromium, Google Chrome or Playwright's Chromium, and
   needs `node` on `PATH`). The page sees exactly that viewport; what does not fit is cut off, so
   make the page fit or give a taller size. Don't call a browser's `--screenshot` yourself: it lays
   phone-sized pages out wider and crops them.
4. **Diagrams:** write SVG and convert it with `rsvg-convert -w 1200 -o flow.png flow.svg`. SVG
   itself is refused.
5. **Look at every PNG before publishing** (the Read tool shows it). Cut-off text and wrong sizes are
   common.
6. **Same data and same size in every proposal,** so only the design differs.
7. **Keep files small,** under about 500 KB each, since they stay in git. Commit the HTML too, so a
   revision can edit it.

When you revise a document after a pick, keep the picked image as the decision and remove the
rejected ones from the text.
`````

- [ ] **Step 2: Fix the section about what cannot be shown**

Replace

```markdown
It takes one markdown or text file (`.md`, `.markdown`, `.mdx`, `.txt`, at most 1 MiB) under the
cwd or `~/c`, or inline markdown `content`. For anything else:
```

with

```markdown
It takes one markdown or text file (`.md`, `.markdown`, `.mdx`, `.txt`, at most 1 MiB) under the
cwd or `~/c`, or inline markdown `content`, plus the PNG and JPEG images it references. For
anything else:
```

- [ ] **Step 3: Commit**

```bash
cd ~/c/agents-configs
git add reference/document-review.md
git commit -m "Document review: show real images, and how to make them"
git status --short
```

---

### Task 6: A test mockup on the PC and on a Mac

This is the spec's "done when" for phases 4 and 5. Nothing is committed and no review is published (that would notify the user's phone).

**Files:** temporary only.

- [ ] **Step 1: Render a mockup by following the recipe on the PC**

```bash
dir=$(mktemp -d)
cat > "$dir/a-bubbles.html" <<'HTML'
<!doctype html><meta charset="utf-8">
<style>body{margin:0;font:17px system-ui,sans-serif;background:#f2f2f7}
header{padding:16px;background:#fff;font-weight:600;text-align:center}
p{margin:12px 16px;padding:10px 14px;border-radius:18px;background:#fff;max-width:75%}
p.me{margin-left:auto;background:#0a84ff;color:#fff}</style>
<header>Welcome template</header><p>Hi! Your order is ready.</p><p class="me">Great, on my way.</p>
HTML
~/c/agents-configs/bin/html-to-png "$dir/a-bubbles.html" "$dir/images/test/a-bubbles.png" 390x844
file "$dir/images/test/a-bubbles.png"
echo "$dir"
```

Expected: `PNG image data, 780 x 1688`. Open the PNG with the Read tool: title centered, two bubbles, the blue one on the right, nothing cut off.

- [ ] **Step 2: Render the same page on the Mac Mini**

```bash
remote=$(command ssh -o BatchMode=yes -o ConnectTimeout=10 macmini 'mktemp -d /tmp/h2p.XXXXXX')
command scp -q ~/c/agents-configs/bin/html-to-png "$dir/a-bubbles.html" "macmini:$remote/"
command ssh -o BatchMode=yes macmini "export PATH=\$HOME/.nvm/versions/node/\$(ls \$HOME/.nvm/versions/node | tail -1)/bin:/opt/homebrew/bin:\$PATH; $remote/html-to-png $remote/a-bubbles.html $remote/a.png"
command scp -q "macmini:$remote/a.png" "$dir/macmini.png"
command ssh -o BatchMode=yes macmini "rm -rf $remote"
```

Read `$dir/macmini.png`: the same picture as Step 1 (fonts differ). Then `rm -rf "$dir"`.

- [ ] **Step 3: Check that a new session would see the rules**

Run from the claudio worktree:

```bash
go test ./internal/proxy -run CreateReviewDescription -v
grep -n "html-to-png" ~/c/agents-configs/reference/document-review.md
git status --short
git -C ~/c/agents-configs status --short
```

Expected: tests pass, the recipe names the script, both trees clean. Sessions started after `claudio-proxy` is rebuilt (`~/c/claudio/activate`, run by git-sync once the branch lands) get the new description; do not rebuild or restart anything yourself.
