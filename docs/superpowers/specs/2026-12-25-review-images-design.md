# Real Images in Document Reviews: Design

Date: 2026-12-25 · Status: proposed · Task: #906

## 1. Summary

You asked what it would take for a document under review to show real images instead of ASCII
drawings, and to choose between proposals by picking an image with a radio button.

Most of it exists. The page already turns a markdown image into an `<img>`, inside a `radio` option
too. Three things are missing:

1. **The image never reaches the server.** Only the markdown text is uploaded, so
   `![Bubbles](images/a.png)` points at nothing.
2. **The page is not built for picking images.** Tapping an image in an option selects the option,
   there is no way to enlarge it, and an image cannot be commented on.
3. **Writers are never told they can use images.** The `daisolar-chat` template spec shows it: its
   writer made an HTML mockup with the app's colors, linked it, and then drew 11 lines of box
   corners in the document. Rendering that mockup to PNG takes one command.

With this design a writer puts PNG or JPEG files next to the document and references them with
ordinary markdown. `create_review` and `claudio review` upload them, claudio-server stores and
serves them, and the page gets image cards, a full-screen viewer and comments on images.

It is five tasks (section 10). The iOS and Mac apps need no change or new build, because the review
page is a web page the server sends.

## 2. Scope

**Decided by you:** a spec before any code, and images stored and served by Claudio, not by
files.chiq.me.

**Not included:** drawing on images, video, PDF, HTML pages in a review, image-to-image visual
diffs, thumbnails, and attaching images to your own comments.

## 3. What a writer does

The document references the file by a path relative to the document:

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

The files live in `images/<document name>/` beside the document and are **committed with it**. A
revision task works in another checkout, so an uncommitted image would be missing there.

### References

| Reference | What happens |
|---|---|
| Relative path | Resolved from the document's folder. For a review sent as `content`, from the session's directory |
| Absolute path | Accepted under the same path rules |
| `http://` or `https://` | Not downloaded. The page shows a link with the alt text, and the publish succeeds with a warning. Today it shows a broken image |
| `data:` | Unchanged: it works today and counts toward the 1 MiB document |
| An image inside a normal code block | Ignored: it is code. `radio` and `checkbox` blocks are read |

Percent-encoded paths are decoded, so `my%20list.png` and `<my list.png>` both work.

### Accepted files

| Rule | Value |
|---|---|
| Formats | PNG and JPEG, checked by content as well as by extension (`.png`, `.jpg`, `.jpeg`) |
| Size | 5 MiB per image |
| Dimensions | 25 megapixels per image, which protects the phone's memory |
| Count | 20 different images per document |
| Location | After symlinks, inside the session's directory or `~/c`, the same rule as the document |
| Kind of file | Regular and not empty |

**SVG is refused** and the error gives the command to convert it. An SVG can hold scripts, and its
fonts would look different on your phone than where it was made. WebP, GIF and HEIC are refused the
same way: PNG and JPEG cover screenshots and mockups using only Go's standard library.

### Errors

Every image is checked before anything is uploaded. If any fails, no review is created, and one
message lists every problem with its line number:

```
2 images cannot be used, so the review was not created:
- line 14: images/list.png: no such file (looked in docs/superpowers/specs/images/list.png)
- line 22: images/flow.svg: SVG is not accepted; convert it: rsvg-convert -w 1200 -o flow.png flow.svg
```

Refusing is deliberate. A review with holes in it would waste your time, and the agent can fix the
file at once.

## 4. Upload and storage

### Upload

1. The proxy or CLI finds the images with a new `review.Images(src)`. It uses the parser the page
   uses, so both agree on what an image is. `internal/reviewfile` applies the rules above.
2. It sends each distinct file with `PUT /api/review-images/{sha256}`, raw bytes. The server checks
   the size, the hash, the format and the dimensions. Repeating an upload is harmless.
3. It sends `POST /api/reviews` as today, plus `images`: a map from the reference as written in the
   document to the file's hash. An unknown hash answers 422.

Sending images separately keeps the 2 MiB limit on the review request and lets one failed upload be
retried alone. The server still never reads an agent's files.

### Storage

- **Bytes** go to `data/review-images/<sha256>`, next to the database, written to a temporary file
  and renamed. The same image used in five versions is stored once.
- **A new table** links them: `review_images(review_id, ref, sha256, mime, width, height)`, primary
  key `(review_id, ref)`, deleted with its review by `ON DELETE CASCADE`.

Files are used instead of the database because the PC copies the whole database every 6 hours, keeps
7 daily archives and sends copies to the Mac Mini and S3. The database is about 6 MB today. At the
current pace (20 reviews in four days), if half carried four 300 KB images, 90 days would add about
270 MB to every copy.

The cost of that choice: the image folder is **not backed up**. The originals are in git beside the
document. If the folder is lost, old reviews keep their text, comments and decisions and show "Image
not available" in place of each picture.

### Cleanup

The daily job that prunes reviews after 90 days then deletes every stored file that no
`review_images` row uses and that is more than 24 hours old. The 24 hours protect an upload whose
review has not been created yet; uploading a file again renews its time. Deleting a review by hand
leaves its files for the next daily run.

### Serving and access

`GET /api/review-images/{sha256}` returns the bytes with the stored type, `nosniff`, a long private
cache (the content of a hash never changes) and a policy that forbids scripts. It sits behind the
same LAN and tailnet check as the document. Images come from the page's own origin, so the page's
CSP stays exactly as it is.

### Rendering

The stored document is never changed. When the server renders it, each known reference becomes an
`<img>` with the served address, alt text, original reference, width, height and lazy loading. Width
and height reserve the space, so restoring your scroll position still lands in the right place.

A local reference with no stored image becomes an "Image not available" box with its alt text. That
text, like the link shown for a web image, is drawn by CSS. It adds nothing to the block's text,
because comment positions are counted in that text.

## 5. Versions and revisions

- **A changed image is a new version.** Today, publishing identical text returns the existing
  review. The comparison and `content_sha256` will include the image hashes, so a redrawn mockup
  with the same file name is published as v2. Reviews without images keep their current hash.
- **The change summary counts images**, for example `+3 / -1 lines, 2 images changed`. "Show diff"
  stays a text diff.
- **Each version keeps its own images**, so v1 still shows the old mockup.
- **Revision of a file:** the agent finds the images in its checkout. The revision prompt adds one
  instruction when the document has images: keep the picked image in the document as the decision,
  and remove the rejected ones from the text.
- **Revision of a `content` review:** the session's directory may be gone, so the prompt lists each
  reference with its URL. When the new version repeats a reference whose file is missing, the proxy
  reuses the previous version's image. This applies only to `content` reviews. For a file, a missing
  image usually means someone forgot to commit it, and that must be an error.
- **`get_review`** returns `images`: reference, full URL, width and height. An agent can download
  one and look at it.
- **Approved `content` documents** go to the orchestrator with the same list of references and URLs.

### Mixed versions

| Proxy or CLI | Server | Result |
|---|---|---|
| Old | New | Publishes as today; local images show "Image not available" |
| New | Old | Documents without images work. With images it fails: "this claudio-server cannot store images yet; update it" |

An agent session keeps the proxy it started with, so sessions already open during the rollout behave
as "old" until they restart.

## 6. Choosing between images

### Layout

A question with an image in any option gets image cards. Each card shows the radio button or
checkbox, the option's text and the image; the picked card has the accent border, as now.

- **iPhone:** one card per row, with the image as wide as the card and at most 60% of the screen
  height, so the next option is visible below it.
- **Mac, or any window from 700 px wide:** two cards per row, same height limit.

Images keep their proportions, are never enlarged past their size, and have a thin border so a white
mockup stands out on a white page. Stacked cards are used on the phone because two mockups side by
side would each be about 160 points wide, too small to read. The viewer does the comparing.

### Tapping

- **Tap the text, the radio button or the card's margin:** picks the option, as today.
- **Tap the image:** opens the viewer and never changes the pick. The image becomes a real button
  inside the label, which also makes it work from the keyboard.

### Viewer

A full-screen view over the page:

- The image fits the screen. Tapping it switches between fit and actual size, and you can scroll
  around at actual size. Pinch works too.
- **Previous** and **Next** move between the images of the same question; the left and right arrow
  keys do the same on the Mac. The caption shows the option's text.
- **Choose** picks the option you are looking at, so you do not have to find its card again. It reads
  **Chosen** when it is already picked; tapping that clears it.
- **Comment** opens the normal comment box for this image.
- **Close**, or Escape on the Mac. Escape must close only the viewer: today it also discards an open
  comment.

An image outside a question opens the same viewer with only Comment and Close. After a decision, the
viewer still opens but Choose and Comment are hidden. The page checks for changes every 15 seconds;
it must not redraw while the viewer is open.

### Comments on an image

Today a comment needs selected text, so an image alone cannot have one. A comment made from the
viewer is stored as a normal comment on the image's block, with this quote:

```
Image images/message-templates/a-bubbles.png: A: messages as chat bubbles
```

This needs no database or API change, and the comment appears in the comments panel and the agent's
feedback like any other. The page outlines a commented image in the comment color, and tapping the
comment in the panel scrolls to it. A comment covers the whole image; there are no pins on a spot.

### What the agent receives

No change is needed. The feedback already repeats each option as written, so the picked image is
named by its label, alt text and path:

```
### How should a template's messages look while editing? (lines 9-17, choose one)
- [x] **A. Bubbles** (recommended) Same look as the chat. ![A: messages as chat bubbles](images/message-templates/a-bubbles.png)
- [ ] **B. Rows** More messages fit on the screen. ![B: messages as compact rows](images/message-templates/b-rows.png)
```

## 7. Teaching writers to use images

**The `create_review` description** gets one short paragraph, because every agent sees it:

> Images: show screens and layouts as real images, never as ASCII art. Reference a committed PNG or
> JPEG with a path relative to the document. When you offer visual alternatives, give one image per
> option inside a radio fence and start each option with a bold name ("**A. Bubbles**"). Make a
> mockup by writing HTML and rendering it to PNG.

**`docs/document-review-guide.md`** gets the rules of section 3, the viewer, and a corrected limits
section, which now says images are not supported.

**`~/c/agents-configs/reference/document-review.md`** gets the full recipe:

1. **When:** any screen, layout or visual choice. Flows and data models can stay as text or tables.
2. **Existing screens:** take a real screenshot, from the browser for a web app or with
   `xcrun simctl io booted screenshot out.png` for an iOS simulator.
3. **New screens:** write one small HTML page per proposal with the app's real colors, fonts and
   text. Use the size of the device: 390×844 for an iPhone.
4. **Render at double resolution,** so text is sharp on the phone:

   ```bash
   ~/c/agents-configs/bin/html-to-png a-bubbles.html images/message-templates/a-bubbles.png 390x844
   ```

5. **Diagrams:** write SVG and convert it with `rsvg-convert -w 1200 -o flow.png flow.svg`.
6. **Look at every PNG before publishing** (the Read tool shows it). Cut-off text and wrong sizes
   are common.
7. **Same data and same size in every proposal,** so only the design differs.
8. **Keep files small,** under about 500 KB each, since they stay in git. Commit the HTML too, so a
   revision can edit it.

`html-to-png` is a new small script, because the browser differs by machine: Chromium on the PC,
Google Chrome on immunemac and Playwright's Chromium on the Mac Mini. On the PC it runs the
following, which I tested: a 390×500 page gives a 780×1000 PNG in under a second.

```bash
chromium --headless --hide-scrollbars --force-device-scale-factor=2 \
  --window-size=390,844 --screenshot=out.png file:///path/page.html
```

## 8. Choices made where the request was silent

| Choice | Instead of | Why |
|---|---|---|
| Ordinary markdown images | A new `images` argument | Agents know the syntax, and the document also works on GitHub |
| Refuse to publish with a bad image | Publish with holes | The agent can fix it; you cannot |
| Files on disk | Bytes in SQLite | Keeps four daily backups small |
| PNG and JPEG only | SVG, WebP, GIF | Predictable result, no scripts, no new dependency |
| Tapping an image enlarges it | Tapping an image picks it | You asked for no accidental picks; Choose in the viewer makes up for the extra tap |
| Comment on the whole image | Pins or drawing | Fits today's comments with no schema change |

## 9. Tests

- **`internal/review`:** finds images in paragraphs, lists, tables and question options, and ignores
  code blocks; renders known, missing and web images; adds no text to a block; image-only changes
  appear in the summary.
- **`internal/reviewfile`:** each rule and its message, a symlink leading outside, a wrong
  extension, encoded names, several errors at once.
- **`internal/store`:** cascade on delete and prune; the sweep keeps files that are shared or recent;
  a changed image makes a new version, and an exact repeat does not.
- **`internal/api`:** upload with a wrong hash, type or size; an unknown hash on create; response
  headers; a request without `images` still works.
- **`internal/proxy` and `cmd/claudio`:** upload then create, nothing sent when an image is bad,
  retry, the old-server message, reuse for `content` revisions, `get_review` URLs.
- **Page (`jstest`):** the image quote, moving between options, no redraw while the viewer is open,
  Escape keeps an open comment.
- **By hand, in the iPhone and Mac apps:** publish a sample with images. Tap an image and check that
  nothing is picked, choose from the viewer, comment on an image, send feedback, and check that v2
  arrives with its images. A WebKit check is required here: the tests do not cover how a button
  inside a label behaves in the apps' web view.

## 10. Phases

Each phase is one task, in this order.

| # | Task | Where | Done when |
|---|---|---|---|
| 1 | **Server:** upload, table, storage, serving, rendering, version comparison, sweep | `internal/{review,store,api,model}`, `cmd/claudio-server` | A review created with hand-made requests shows its images |
| 2 | **Publishing:** find, check and upload images; `content` reuse, `get_review`, revision prompt, orchestrator list | `internal/{reviewfile,proxy,api,runner}`, `cmd/claudio` | `claudio review` publishes a document with images, and its revision keeps them |
| 3 | **Page:** image cards, viewer, image comments, dev server support, a sample document with images | `internal/api/reviewui`, `docs/examples` | The by-hand check passes on the iPhone and the Mac |
| 4 | **Claudio's instructions:** the `create_review` description and the guide | `internal/proxy/review.go`, `docs` | A new session sees the image rules |
| 5 | **Agent instructions:** `reference/document-review.md` and `bin/html-to-png` | `~/c/agents-configs` | A test document gets a PNG mockup on the PC and on a Mac |

**Rollout:** the server must be updated before the proxies. Phase 1 therefore merges and deploys
before phase 2. Phases 4 and 5 come last, so agents are told about images only once they work.
Phases 1 to 3 change nothing for documents without images. Images start appearing in reviews after
phase 4.
