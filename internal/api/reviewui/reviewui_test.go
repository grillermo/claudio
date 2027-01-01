package reviewui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const wantCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'"

func mux() *http.ServeMux {
	m := http.NewServeMux()
	Mount(m)
	return m
}

func get(t *testing.T, path string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	b, _ := io.ReadAll(rec.Body)
	return rec, string(b)
}

func checkSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	h := rec.Header()
	if got := h.Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("CSP = %q, want %q", got, wantCSP)
	}
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := h.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q", got)
	}
}

func TestPagesServedWithSecurityHeaders(t *testing.T) {
	for _, path := range []string{"/r/", "/r/42"} {
		rec, body := get(t, path)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		checkSecurityHeaders(t, rec)
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("%s: content type %q", path, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: cache control %q", path, cc)
		}
		if !strings.Contains(body, "<!doctype html>") {
			t.Errorf("%s: not html: %.80q", path, body)
		}
	}
}

func TestReviewPageIsTheReviewShell(t *testing.T) {
	_, review := get(t, "/r/7")
	_, index := get(t, "/r/")
	if !strings.Contains(review, `id="decide"`) || strings.Contains(index, `id="decide"`) {
		t.Error("/r/{id} must be the review shell and /r/ the list shell")
	}
}

func TestNonNumericIDIs404WithHeaders(t *testing.T) {
	for _, path := range []string{"/r/abc", "/r/assets", "/r/12x", "/r/99999999999999999999"} {
		rec, _ := get(t, path)
		if rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
		checkSecurityHeaders(t, rec)
	}
}

var assetRef = regexp.MustCompile(`/r/assets/([A-Za-z0-9._-]+)`)

func TestAssetsAreHashedTypedAndImmutable(t *testing.T) {
	_, page := get(t, "/r/1")
	refs := assetRef.FindAllStringSubmatch(page, -1)
	if len(refs) != 21 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, images, viewer, select, edit, comments, app, panel, dictate, mic, findbar, main
		t.Fatalf("review shell references %d assets, want 21: %v", len(refs), refs)
	}
	hashed := regexp.MustCompile(`^[a-z]+\.[0-9a-f]{10}\.(js|css)$`)
	for _, m := range refs {
		name := m[1]
		if !hashed.MatchString(name) {
			t.Errorf("asset %q is not content-hashed", name)
			continue
		}
		rec, body := get(t, "/r/assets/"+name)
		if rec.Code != 200 || len(body) == 0 {
			t.Errorf("%s: status %d, %d bytes", name, rec.Code, len(body))
		}
		checkSecurityHeaders(t, rec)
		want := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			want = "text/css; charset=utf-8"
		}
		if ct := rec.Header().Get("Content-Type"); ct != want {
			t.Errorf("%s: content type %q, want %q", name, ct, want)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("%s: cache control %q", name, cc)
		}
	}
	for _, bad := range []string{"review.css", "review.0000000000.css", "nope.js"} {
		if rec, _ := get(t, "/r/assets/"+bad); rec.Code != 404 {
			t.Errorf("/r/assets/%s: status %d, want 404", bad, rec.Code)
		}
	}
	// ServeMux cleans the path and redirects (307); the point is that nothing is served.
	if rec, body := get(t, "/r/assets/../reviewui.go"); rec.Code == 200 || strings.Contains(body, "package reviewui") {
		t.Errorf("path traversal served a file: status %d", rec.Code)
	}
}

func TestListShellReferencesItsOwnScript(t *testing.T) {
	_, page := get(t, "/r/")
	if !regexp.MustCompile(`/r/assets/index\.[0-9a-f]{10}\.js`).MatchString(page) {
		t.Errorf("list shell does not reference a hashed index.js: %s", page)
	}
}

// The CSP forbids inline script and style; a shell that used either would silently break.
func TestShellsHaveNoInlineScriptStyleOrHandlers(t *testing.T) {
	script := regexp.MustCompile(`(?s)<script[^>]*>`)
	for _, path := range []string{"/r/", "/r/1"} {
		_, page := get(t, path)
		for _, tag := range script.FindAllString(page, -1) {
			if !strings.Contains(tag, "src=") {
				t.Errorf("%s: inline script tag %q", path, tag)
			}
		}
		for _, bad := range []string{"<style", ` style=`, ` onclick=`, ` onload=`, `javascript:`} {
			if strings.Contains(page, bad) {
				t.Errorf("%s: contains %q", path, bad)
			}
		}
	}
}

func TestEmbeddedScriptsAvoidEvalAndDialogs(t *testing.T) {
	for name, a := range site.assets {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		src := string(a.body)
		for _, bad := range []string{"eval(", "new Function", "document.write", "confirm(", "alert(", "prompt("} {
			if strings.Contains(src, bad) {
				t.Errorf("%s uses %q", name, bad)
			}
		}
	}
}

// The React + Mantine bundle from frontend/ is embedded and served like the hand-written assets:
// content-hashed, typed, and with Mantine's CSS as a real stylesheet (the CSP blocks <style>).
func TestReactBundleIsEmbeddedAndServed(t *testing.T) {
	for _, name := range []string{"app.js", "app.css"} {
		var hashed string
		for h := range site.assets {
			if regexp.MustCompile(`^` + regexp.QuoteMeta(strings.TrimSuffix(name, path.Ext(name))) + `\.[0-9a-f]{10}\` + path.Ext(name) + `$`).MatchString(h) {
				hashed = h
			}
		}
		if hashed == "" {
			t.Fatalf("web/dist/%s is not embedded; run scripts/build-reviewui", name)
		}
		rec, body := get(t, "/r/assets/"+hashed)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", hashed, rec.Code)
		}
		checkSecurityHeaders(t, rec)
		if name == "app.js" && !strings.HasPrefix(body, "var RVReact=") {
			t.Errorf("app.js does not define window.RVReact: %.60q", body)
		}
		if name == "app.css" && !strings.Contains(body, "@layer mantine") {
			t.Errorf("app.css lacks Mantine's layered styles")
		}
	}
}

// Runs the page logic that needs no browser, every jstest/*.test.js, under node when it is
// installed; skipped otherwise. Among them:
// jstest/anchor.test.js (anchors), jstest/drafts.test.js (what is kept in localStorage between
// visits), jstest/decide.test.js (the decision menu's actions and the comments summary button),
// jstest/find.test.js (the find bar's matching), jstest/comments.test.js (the summary's text
// and the panel's order), jstest/dictate.test.js (the mic's gestures and how dictation lands on
// a field), jstest/mic.test.js (the mic's controller and its bridge to the app),
// jstest/copy.test.js (what the copy buttons copy), jstest/images.test.js (the pictures'
// buttons and the comments on them), jstest/viewer.test.js (the full-screen viewer),
// jstest/edit.test.js (the save queue of edited text) and jstest/main.test.js (when the page
// redraws).
func TestPageJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	files, err := filepath.Glob("jstest/*.test.js")
	if err != nil || len(files) == 0 {
		t.Fatalf("no jstest/*.test.js: %v", err)
	}
	out, err := exec.Command(node, append([]string{"--test"}, files...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test failed: %v\n%s", err, out)
	}
}

// The decisions live in a Mantine Menu opened from one Decide button: tapping a decision sends
// it, with no Submit. The footer is two controls that fit a phone: nothing wraps, scrolls
// sideways or overlaps the page, and the menu opens upward over the document, not the footer.
func TestDecisionFooterIsAMenu(t *testing.T) {
	read := func(name string) string {
		b, err := webFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	css := read("web/review.css")
	rule := func(selector string) string {
		m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(selector) + ` \{([^}]*)\}`).FindStringSubmatch(css)
		if m == nil {
			t.Fatalf("review.css has no top-level %q rule", selector)
		}
		return m[1]
	}
	expect := func(what, body string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", what, want)
			}
		}
	}

	row := rule("#decide .row")
	expect("#decide .row", row, "display: flex", "flex-wrap: nowrap")
	if strings.Contains(row, "overflow-x") {
		t.Errorf("#decide .row still scrolls sideways: %s", row)
	}
	expect(".btn", rule(".btn"), "min-height: 48px", "font-size: 16px")
	expect("#decide .menu-host", rule("#decide .menu-host"), "min-width: 0", "min-height: 48px")
	expect("#decide .comments-btn", rule("#decide .comments-btn"), "flex: 1 1 auto", "min-width: 0")
	expect(".cs-count, .cs-preview", rule(".cs-count, .cs-preview"), "text-overflow: ellipsis", "white-space: nowrap")
	expect("#decide .decide-open", rule("#decide .decide-open"), "flex: 1 1 auto", "min-width: 0")
	expect(".rv-menu", rule(".rv-menu"), "max-width: calc(100vw")
	expect(".rv-menu .rv-menu-item", rule(".rv-menu .rv-menu-item"), "min-height: 48px", "font-size: 16px")

	shell := read("web/review.html")
	if i, j := strings.Index(shell, `/r/assets/app.js"`), strings.Index(shell, `/r/assets/panel.js"`); i < 0 || j < 0 || i > j {
		t.Error("review.html must load app.js (window.RVReact) before panel.js")
	}
	if i, j := strings.Index(shell, `/r/assets/comments.js"`), strings.Index(shell, `/r/assets/panel.js"`); i < 0 || j < 0 || i > j {
		t.Error("review.html must load comments.js (window.RVComments) before panel.js")
	}
	if !strings.Contains(shell, `<link rel="stylesheet" href="/r/assets/app.css">`) {
		t.Error("review.html does not link Mantine's stylesheet app.css")
	}

	js := read("web/panel.js")
	expect("panel.js", js,
		"['approved', 'Approve']",
		"['approved_with_note', 'Approve with note']",
		"['changes_requested', 'Send feedback']",
		"['rejected', 'Reject']",
		"window.RVReact.renderDecisionMenu(",
		"onDecide: (decision) => { RV.decide(decision); }",
		"setTimeout(disarmReject, 4000)",
		"new ResizeObserver(setFooterHeight)",
		"postMessage({ type: 'decided'",
	)
	// The note lives in the comments panel, under its label; the footer has no Note toggle.
	expect("panel.js (comments panel)", js, "'Note for the author'", "id: 'comments-open'", "C.summary(", "RV.focusNote();")
	for _, gone := range []string{"el('select'", "decide-submit", "Submit", "note-toggle"} {
		if strings.Contains(js, gone) {
			t.Errorf("panel.js still has the picker and Submit: %q", gone)
		}
	}

	src, err := os.ReadFile("frontend/src/DecisionMenu.jsx")
	if err != nil {
		t.Fatal(err)
	}
	expect("DecisionMenu.jsx", string(src),
		"<Menu\n",
		`position="top-end"`,
		`width="target"`,
		"flip: false",
		"closeMenuOnClick={reject ? armed : true}",
		"'Tap again to reject'",
		"onClick={() => onDecide(value)}",
	)
	// The built bundle is what ships: it must carry the component.
	var bundle string
	for name, a := range site.assets {
		if strings.HasPrefix(name, "app.") && strings.HasSuffix(name, ".js") {
			bundle = string(a.body)
		}
	}
	expect("web/dist/app.js", bundle, "renderDecisionMenu", "Tap again to reject")
}

// Cmd+F opens web/findbar.js's bar. Its matches are CSS highlights over the existing text nodes,
// never <mark>s or other DOM changes, so annotation anchoring (text offsets) is untouched.
func TestFindBar(t *testing.T) {
	read := func(name string) string {
		b, err := webFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	shell := read("web/review.html")
	order := []string{"/r/assets/find.js\"", "/r/assets/doc.js\"", "/r/assets/panel.js\"", "/r/assets/findbar.js\"", "/r/assets/main.js\""}
	last := -1
	for _, ref := range order {
		i := strings.Index(shell, ref)
		if i < last {
			t.Errorf("review.html must load %v in that order", order)
		}
		last = i
	}
	bar := read("web/findbar.js")
	for _, want := range []string{"CSS.highlights.set('rv-find'", "CSS.highlights.set('rv-find-current'", "e.preventDefault()", "}, true);"} {
		if !strings.Contains(bar, want) {
			t.Errorf("findbar.js lacks %q", want)
		}
	}
	for _, bad := range []string{"createElement('mark')", "splitText", "innerHTML", ".style."} {
		if strings.Contains(bar, bad) {
			t.Errorf("findbar.js must not change the document DOM or use inline style: %q", bad)
		}
	}
	css := read("web/review.css")
	for _, want := range []string{"::highlight(rv-find)", "::highlight(rv-find-current)", "#find {"} {
		if !strings.Contains(css, want) {
			t.Errorf("review.css lacks %q", want)
		}
	}
	if !strings.Contains(read("web/doc.js"), "RV.find.refresh()") {
		t.Error("RV.refresh does not re-run the search after a re-render")
	}
}

// Every code block gets a copy button (web/copybtn.js). Those inside a block body must hold no
// text: annotation and find offsets count the body's textContent.
func TestCopyButtons(t *testing.T) {
	read := func(name string) string {
		b, err := webFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if !strings.Contains(read("web/doc.js"), "RV.addCopyButtons(body)") {
		t.Error("RV.renderDoc does not add the copy buttons")
	}
	btn := read("web/copybtn.js")
	_, inBody, ok := strings.Cut(btn, "RV.addCopyButtons = function (body) {")
	if !ok || strings.Contains(strings.SplitN(inBody, "\n  };", 2)[0], "label:") {
		t.Error("copybtn.js: buttons inside a block body must have no label")
	}
	for _, bad := range []string{"innerHTML", ".style."} {
		if strings.Contains(btn, bad) {
			t.Errorf("copybtn.js must not use %q", bad)
		}
	}
	shell := read("web/review.html")
	last := -1
	for _, ref := range []string{"doc.js", "copy.js", "copybtn.js", "panel.js", "main.js"} {
		i := strings.Index(shell, `/r/assets/`+ref+`"`)
		if i < 0 || i < last {
			t.Errorf("review.html must load copy.js and copybtn.js after doc.js and before panel.js")
		}
		last = i
	}
}

// Text is edited in place (web/edit.js) and nothing but the caret may show: no outline, no
// spelling marks, and inline code keeps its look while a tap on it no longer copies.
func TestEditingShowsOnlyTheCaret(t *testing.T) {
	read := func(name string) string {
		b, err := webFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	shell := read("web/review.html")
	last := -1
	for _, ref := range []string{"drafts.js", "doc.js", "unsent.js", "select.js", "edit.js", "panel.js", "main.js"} {
		i := strings.Index(shell, `/r/assets/`+ref+`"`)
		if i < 0 || i < last {
			t.Errorf("review.html must load edit.js after doc.js and select.js, and before panel.js")
		}
		last = i
	}
	edit := read("web/edit.js")
	for _, want := range []string{"host.spellcheck = false", "focus({ preventScroll: true })", "expected_updated_at", "getData('text/plain')"} {
		if !strings.Contains(edit, want) {
			t.Errorf("edit.js lacks %q", want)
		}
	}
	css := read("web/review.css")
	for _, want := range []string{".blk-body[contenteditable], .blk-body [contenteditable] { outline: none;", "code.inline-code {", ".blk.pulse {"} {
		if !strings.Contains(css, want) {
			t.Errorf("review.css lacks %q", want)
		}
	}
	if !strings.Contains(read("web/main.js"), "RV.editsPending()") || !strings.Contains(read("web/panel.js"), "await RV.saveEdits()") {
		t.Error("the refresh must pause, and a decision must wait, while text is edited or saved")
	}
}

// The mic (web/mic.js) is in the app only and talks to it over the "claudio" message handler:
// the app records and writes the words back through window.RVMic. An app that announces a native
// mic (window.claudioNativeMic) shows it in its navigation bar and is told its state; an older one
// gets a 48px square at the start of the footer, so the bar still fits a phone, and a hold stays
// a hold.
func TestReviewMic(t *testing.T) {
	read := func(name string) string {
		b, err := webFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	shell := read("web/review.html")
	order := []string{"/r/assets/panel.js\"", "/r/assets/dictate.js\"", "/r/assets/mic.js\"", "/r/assets/main.js\""}
	last := -1
	for _, ref := range order {
		i := strings.Index(shell, ref)
		if i < 0 || i < last {
			t.Errorf("review.html must load %v in that order", order)
		}
		last = i
	}
	mic := read("web/mic.js")
	for _, want := range []string{
		"RV.state.ios", "messageHandlers.claudio", "window.RVMic = {",
		"'mic.start'", "'mic.text'", "'mic.stop'", "'mic.cancel'",
		"window.claudioNativeMic", "'mic.state'", "press()", "move(isInside)", "release(heldMs, isInside)", "abort()", "tap()",
		"started(s)", "apply(s, base, next)", "finished(s)", "failed(s, message)",
		"D.decide(", "D.splice(", "new Event('input', { bubbles: true })", "'aria-label'", "visibilitychange", "pagehide",
	} {
		if !strings.Contains(mic, want) {
			t.Errorf("mic.js lacks %q", want)
		}
	}
	for _, bad := range []string{"innerHTML", ".style.", "eval(", "getUserMedia"} {
		if strings.Contains(mic, bad) {
			t.Errorf("mic.js must not use %q", bad)
		}
	}
	if !strings.Contains(read("web/dictate.js"), "const HOLD_MS = 500;") {
		t.Error("dictate.js's hold threshold must stay 500 ms, like ClaudioCore's MicGesture.holdThreshold")
	}
	panel := read("web/panel.js")
	for _, want := range []string{"RV.micButton ? RV.micButton() : null", "await RV.mic.settle()", "RV.mic.halt()", "RV.mic.show(!box.hidden)"} {
		if !strings.Contains(panel, want) {
			t.Errorf("panel.js lacks %q", want)
		}
	}
	css := read("web/review.css")
	if !strings.Contains(css, "body:has(#composer:not([hidden])) #toast {") {
		t.Error("review.css must keep toasts above the comment box and the keyboard")
	}
	// iOS pans the page under the keyboard; doc.js says how far, or the toast is off screen.
	if !strings.Contains(read("web/doc.js"), "setProperty('--view-top'") || strings.Count(css, "var(--view-top, 0px)") != 2 {
		t.Error("toasts at the top must follow the visual viewport (--view-top)")
	}
	m := regexp.MustCompile(`(?m)^#decide \.mic-btn \{([^}]*)\}`).FindStringSubmatch(css)
	if m == nil {
		t.Fatal("review.css has no #decide .mic-btn rule")
	}
	for _, want := range []string{"flex: 0 0 48px", "touch-action: none", "-webkit-touch-callout: none"} {
		if !strings.Contains(m[1], want) {
			t.Errorf("#decide .mic-btn lacks %q", want)
		}
	}
	for _, want := range []string{`.mic-btn[data-state="recording"]`, `.mic-btn[data-state="arming"]`, "@keyframes mic-pulse", "prefers-reduced-motion"} {
		if !strings.Contains(css, want) {
			t.Errorf("review.css lacks %q", want)
		}
	}
}

// Pictures (web/images.js): cards in a question, stacked on a phone and two to a row from
// 700px. The boxes for missing and web images are drawn by CSS, so they add no text to the
// block, which is what comment offsets are counted in.
func TestImageStyles(t *testing.T) {
	b, err := webFS.ReadFile("web/review.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, want := range []string{
		`.img-missing::before { content: "Image not available: " attr(data-alt);`,
		`.img-web::before { content: "Web image: " attr(data-alt); }`,
		`.blk-body img { max-width: 100%; height: auto; }`,
		`.img-btn img { display: block; border: 1px solid var(--line);`,
		`.has-images .q-label .img-btn { display: block; margin: 6px 0 0 -30px; max-width: calc(100% + 30px); }`,
		`.has-images .q-label img[width][height]`,
		`@media (min-width: 700px) { .question.has-images { grid-template-columns: repeat(2, minmax(0, 1fr)); } }`,
		`calc(60vh * var(--iw) / var(--ih))`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("review.css lacks %q", want)
		}
	}
}

// The viewer's key handler must run before the find bar's, so Escape closes the viewer alone.
func TestViewerLoadsBeforeTheFindBar(t *testing.T) {
	_, page := get(t, "/r/1")
	viewer, find := strings.Index(page, "/r/assets/viewer."), strings.Index(page, "/r/assets/findbar.")
	if viewer < 0 || find < 0 || viewer > find {
		t.Errorf("viewer.js at %d must come before findbar.js at %d", viewer, find)
	}
}
