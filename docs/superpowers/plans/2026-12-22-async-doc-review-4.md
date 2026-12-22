# Async Document Review P4 + P7: MCP Tools, CLI and agents-configs Cutover Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give agents a non-blocking way to put a markdown document in front of the user: the `create_review` and `get_review` MCP tools in `internal/proxy`, the `claudio review` CLI in `cmd/claudio`, and the cutover of `~/c/agents-configs/reference/plannotator-spec-review.md` so spec reviews use `create_review` instead of the blocking Plannotator flow.

**Architecture:** The proxy (and the CLI) read the file, enforce the path rules, and POST the content to `claudio-server`'s `POST /api/reviews`; the server never touches the filesystem (spec D4). The path rules, title default and app-from-cwd logic live once in a new `internal/reviewfile` package that both the proxy and the CLI import. Neither the tool nor the CLI ever waits for the user: they return the review id and URL at once. P7 is a prose change in a different repo (`~/c/agents-configs`, committed on `main` there) and is the last task, gated on P3 being live.

**Tech Stack:** Go 1.27, `github.com/modelcontextprotocol/go-sdk/mcp` (already a dependency), `net/http/httptest`, standard `testing`.

**Spec:** `docs/superpowers/specs/2026-12-22-claudio-async-document-review-design.md`, section 16 phases P4 and P7, plus section 9 (tool contracts), section 12 (path rules) and section 13 (coexistence and migration).

---

## Scope and neighbours

This plan owns only:

- `internal/reviewfile/` (new): path rules, title default, `AppFromCwd`, `AbsURL`.
- `internal/model/review.go`: one new type, `PostReviewRequest` (the body of `POST /api/reviews`).
- `internal/proxy/`: `Client.CreateReview`, `Client.GetReview`, `Client.Home`, `review.go` (the two tools), `review_test.go`.
- `cmd/claudio/main.go` and its test: the `review` subcommand.
- `docs/e2e.md`: one section.
- **Outside this repo:** `~/c/agents-configs/reference/plannotator-spec-review.md`, the `brainstorming` and `writing-plans` skill lines that describe the gate, and the `rules/` stub (P7, Task 7).

It does **not** own, and must not create:

- the `reviews` / `review_annotations` tables, `store.*Review*` methods: **P1** (merged: `internal/model/review.go`, `internal/store/reviews*.go` exist).
- `internal/review` (`Feedback`, `BlockNumber`) and the `/r/` page: **P2**. `get_review` calls `review.Feedback` and `review.BlockNumber`, so Task 5 needs P2 merged (its first step checks).
- `POST /api/reviews`, `GET /api/reviews/{id}`, filling `Review.URL`, computing `diff_summary`, APNs push, WebSocket events: **P3**. This plan's tests fake those routes with `httptest`, so P4 builds and passes without P3. Only P7 and the manual e2e need the real routes.
- the decision-to-task wiring and revision prompt text: **P5**. The revision task's prompt (written by P5) tells the agent to call `create_review` with `review_id` and `change_summary`; Task 3 makes sure the tool accepts exactly that.
- iOS: **P6**.

## The contract (what P3, P5 and the agents rely on)

### Wire: `POST /api/reviews` (P3 implements it; this plan defines the body)

```go
// model.PostReviewRequest, JSON tags are the wire names.
type PostReviewRequest struct {
	ReviewID      int64  `json:"review_id,omitempty"`      // previous review when publishing vN+1
	SessionID     string `json:"session_id,omitempty"`
	TaskID        *int64 `json:"task_id,omitempty"`
	Machine       string `json:"machine,omitempty"`
	Cwd           string `json:"cwd,omitempty"`
	App           string `json:"app,omitempty"`            // required unless review_id is set
	Path          string `json:"path,omitempty"`           // relative to cwd when inside it, else absolute
	Title         string `json:"title,omitempty"`
	Summary       string `json:"summary,omitempty"`
	ChangeSummary string `json:"change_summary,omitempty"`
	Attention     string `json:"attention,omitempty"`      // "" | buzz | badge | silent
	Content       string `json:"content"`                  // the markdown, always sent (<= 1 MiB)
}
```

Answer: a `model.Review` (`201` new, `200` when the server returns an existing identical open review, which is the idempotent re-post of spec section 8). `diff_summary` is computed by the server, never sent. `409` means the previous review is not `open`/`revising`; `422` means invalid; both carry `{"error": "..."}`. The proxy and CLI treat any 2xx as success and show the server's text on 4xx.

### MCP tool: `create_review`

Input (spec 9.1, unchanged):

```go
type CreateReviewInput struct {
	Path          string `json:"path,omitempty"           jsonschema:"markdown file to review, relative to cwd or absolute"`
	Content       string `json:"content,omitempty"        jsonschema:"markdown content when not backed by a file"`
	Title         string `json:"title,omitempty"          jsonschema:"short title; defaults to first heading or filename"`
	Summary       string `json:"summary"                  jsonschema:"2-4 sentences explaining what the document is and what to review"`
	ReviewID      int64  `json:"review_id,omitempty"      jsonschema:"previous review id when publishing a revised version"`
	ChangeSummary string `json:"change_summary,omitempty" jsonschema:"brief summary of what changed in this revision (for v2+)"`
	TaskID        int64  `json:"task_id,omitempty"        jsonschema:"originating task id; defaults to CLAUDIO_TASK_ID"`
	Attention     string `json:"attention,omitempty"      jsonschema:"buzz (default), badge, or silent"`
}
type CreateReviewOutput struct {
	ReviewID int64  `json:"review_id"`
	Version  int    `json:"version"`
	URL      string `json:"url"`     // absolute, e.g. http://192.168.1.1:4610/r/42
	Status   string `json:"status"`  // "open"
	Message  string `json:"message"`
}
```

Rules, enforced by the tool before any HTTP call: exactly one of `path` / `content`; `summary` required unless `review_id` is set; `attention` one of `""`, `buzz`, `badge`, `silent`; app derived from the session cwd (`~/c/<app>`, worktrees count) and required unless `review_id` is set; `task_id` falls back to the session's `CLAUDIO_TASK_ID`. It returns as soon as the server answers (retries a down server for at most 2 minutes, then fails with a message that points at the Plannotator fallback). It never polls, long-polls or waits for a decision.

### MCP tool: `get_review`

```go
type GetReviewInput struct {
	ReviewID int64 `json:"review_id" jsonschema:"id returned by create_review"`
}
type GetReviewOutput struct {
	Review   model.Review `json:"review"`   // annotations included, content and blocks stripped
	Feedback string       `json:"feedback"` // review.Feedback(...) markdown; "" when there is nothing to report
}
```

### CLI

```
claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C]
                      [--attention buzz|badge|silent] [--task-id N] [--json]
```

Flags may come before or after `<file>`. Same rules as the tool (`--summary` required unless `--review-id`). Default output is two lines (`review #42 v1 (open)` then the absolute URL); `--json` prints the server's `Review` as one JSON line. Exit 1 with the server's message on any failure. `--task-id` defaults to `CLAUDIO_TASK_ID`.

### Path rules (spec section 12, enforced in `reviewfile.Read`)

`path` is joined to the cwd when relative, passed through `filepath.EvalSymlinks`, and the **resolved** path must lie under the resolved cwd or under the resolved `~/c`; it must be a regular file, extension (of the resolved name) in `.md .markdown .mdx .txt`, size <= 1 MiB (`model.MaxReviewContent`), valid UTF-8. A symlink inside the cwd that points outside both roots is rejected. The path sent to the server is relative to the cwd when the resolved file is inside it (so a revision task running in a different worktree sends the same `docs/...` string and the server's `(app, path)` match works), otherwise the resolved absolute path.

---

## File structure

| File | Responsibility |
|---|---|
| Modify `internal/model/review.go` | add `PostReviewRequest` |
| Create `internal/reviewfile/reviewfile.go` | `Read`, `CheckContent`, `TitleOf`, `AppFromCwd`, `AbsURL` |
| Create `internal/reviewfile/reviewfile_test.go` | path-rule and helper tests |
| Modify `internal/proxy/client.go` | `Home` field, `CreateReview`, `GetReview` |
| Modify `internal/proxy/tools.go` | `appFromCwd` delegates to `reviewfile.AppFromCwd`; `Register` calls `registerReviewTools` |
| Create `internal/proxy/review.go` | `create_review` and `get_review` tools |
| Create `internal/proxy/review_test.go` | tests with a faked `/api/reviews` server |
| Modify `cmd/claudio/main.go` | `review` subcommand |
| Modify `cmd/claudio/main_test.go` | CLI tests |
| Modify `docs/e2e.md` | manual check for the tools and CLI |
| Modify (agents-configs) `reference/plannotator-spec-review.md`, `skills/brainstorming/SKILL.md`, `skills/writing-plans/SKILL.md`, `rules/plannotator-spec-review.md` | P7 cutover |

Run Go commands from the worktree root. The pre-merge gate is `.claudio/check` (`go vet ./... && go test ./...`).

---

### Task 1: `model.PostReviewRequest`

**Files:**
- Modify: `internal/model/review.go` (append after `ReviewDecision`)
- Test: `internal/model/review_test.go`

- [ ] **Step 1: Write the failing test** (append to `internal/model/review_test.go`; add `"encoding/json"` and `"strings"` to its imports if missing)

```go
func TestPostReviewRequestJSON(t *testing.T) {
	tid := int64(7)
	b, err := json.Marshal(PostReviewRequest{ReviewID: 3, TaskID: &tid, App: "claudio", Path: "docs/a.md", Content: "# A", ChangeSummary: "fixed"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{`"review_id":3`, `"task_id":7`, `"app":"claudio"`, `"path":"docs/a.md"`, `"content":"# A"`, `"change_summary":"fixed"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	// Empty optional fields are omitted; content is always present.
	b, _ = json.Marshal(PostReviewRequest{})
	if string(b) != `{"content":""}` {
		t.Errorf("empty request = %s, want only content", b)
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/model/ -run TestPostReviewRequestJSON`
Expected: FAIL, `undefined: PostReviewRequest`.

- [ ] **Step 3: Implement** (append to `internal/model/review.go`)

```go
// PostReviewRequest is the body of POST /api/reviews, sent by claudio-proxy and the claudio CLI.
// With ReviewID set it publishes the next version of that review (App, Path, Title and TaskID
// then default to the previous version's); without it, it creates version 1. The server
// computes diff_summary itself and never reads the filesystem (spec D4).
type PostReviewRequest struct {
	ReviewID      int64  `json:"review_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	TaskID        *int64 `json:"task_id,omitempty"`
	Machine       string `json:"machine,omitempty"`
	Cwd           string `json:"cwd,omitempty"`
	App           string `json:"app,omitempty"`
	Path          string `json:"path,omitempty"`
	Title         string `json:"title,omitempty"`
	Summary       string `json:"summary,omitempty"`
	ChangeSummary string `json:"change_summary,omitempty"`
	Attention     string `json:"attention,omitempty"`
	Content       string `json:"content"`
}
```

- [ ] **Step 4: Run it to see it pass**

Run: `go test ./internal/model/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/model/review.go internal/model/review_test.go
git commit -m "model: PostReviewRequest, the body of POST /api/reviews"
```

---

### Task 2: `internal/reviewfile` (path rules and helpers)

**Files:**
- Create: `internal/reviewfile/reviewfile.go`
- Test: `internal/reviewfile/reviewfile_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package reviewfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadInsideCwd(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(cwd, "docs", "spec.md"), "intro\n\n# The Spec\n\nbody\n")
	doc, err := Read(cwd, "docs/spec.md", home)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Path != "docs/spec.md" || doc.Title != "The Spec" || !strings.Contains(doc.Content, "body") {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	// An absolute path inside the cwd is reported relative to it.
	abs, err := filepath.EvalSymlinks(filepath.Join(cwd, "docs", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err = Read(cwd, abs, home)
	if err != nil || doc.Path != "docs/spec.md" {
		t.Fatalf("absolute path: %+v, %v", doc, err)
	}
}

func TestReadUnderHomeC(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "c", "other", "notes.txt"), "plain notes")
	doc, err := Read(cwd, filepath.Join(home, "c", "other", "notes.txt"), home)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(home, "c", "other", "notes.txt"))
	if doc.Path != filepath.ToSlash(want) || doc.Title != "notes" {
		t.Fatalf("outside the cwd the resolved absolute path is reported; got %+v", doc)
	}
}

func TestReadRejects(t *testing.T) {
	cwd, home, outside := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "secret.md"), "# secret")
	write(t, filepath.Join(cwd, "script.sh"), "echo hi")
	write(t, filepath.Join(cwd, "big.md"), strings.Repeat("a", model.MaxReviewContent+1))
	write(t, filepath.Join(cwd, "bad.md"), "ok \xff\xfe not utf8")
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(cwd, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(cwd, "script.sh"), filepath.Join(cwd, "disguised.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cwd, "dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"":                                    "empty",
		"missing.md":                          "cannot read",
		"link.md":                             "outside",     // symlink escaping both roots
		filepath.Join(outside, "secret.md"):   "outside",     // absolute path outside both roots
		"../" + filepath.Base(outside) + "/secret.md": "outside",
		"script.sh":                           "extension",
		"disguised.md":                        "extension",   // the resolved name counts
		"dir.md":                              "regular file",
		"big.md":                              "too large",
		"bad.md":                              "UTF-8",
	}
	for path, want := range cases {
		_, err := Read(cwd, path, home)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Read(%q) error = %v, want it to mention %q", path, err, want)
		}
	}
}

func TestCheckContent(t *testing.T) {
	if err := CheckContent("# ok"); err != nil {
		t.Errorf("valid content rejected: %v", err)
	}
	for name, c := range map[string]string{"empty": "  \n", "huge": strings.Repeat("a", model.MaxReviewContent+1), "utf8": "a\xffb"} {
		if CheckContent(c) == nil {
			t.Errorf("%s content accepted", name)
		}
	}
}

func TestTitleOf(t *testing.T) {
	cases := []struct{ content, path, want string }{
		{"# Heading\n\ntext", "x.md", "Heading"},
		{"```\n# not a heading\n```\n# Real\n", "x.md", "Real"},
		{"## second level only\n", "/a/b/design-notes.md", "design-notes"},
		{"", "", "Untitled document"},
		{"# " + strings.Repeat("é", 300), "", strings.Repeat("é", model.MaxReviewTitle)},
	}
	for _, c := range cases {
		if got := TitleOf(c.content, c.path); got != c.want {
			t.Errorf("TitleOf(%q, %q) = %q, want %q", c.content, c.path, got, c.want)
		}
	}
}

func TestAppFromCwd(t *testing.T) {
	for cwd, want := range map[string]string{
		"/home/u/c/claudio":                 "claudio",
		"/Users/u/c/claudio/.worktrees/t-4": "claudio",
		"/home/u/c":                         "",
		"/tmp/x":                            "",
	} {
		if got := AppFromCwd(cwd); got != want {
			t.Errorf("AppFromCwd(%q) = %q, want %q", cwd, got, want)
		}
	}
}

func TestAbsURL(t *testing.T) {
	for _, c := range []struct{ base, u, want string }{
		{"http://h:4610", "/r/42", "http://h:4610/r/42"},
		{"http://h:4610/", "/r/42", "http://h:4610/r/42"},
		{"http://h:4610", "http://other/r/42", "http://other/r/42"},
		{"http://h:4610", "", ""},
	} {
		if got := AbsURL(c.base, c.u); got != c.want {
			t.Errorf("AbsURL(%q, %q) = %q, want %q", c.base, c.u, got, c.want)
		}
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/reviewfile/`
Expected: FAIL (`undefined: Read` and friends, package does not compile).

- [ ] **Step 3: Implement `internal/reviewfile/reviewfile.go`**

```go
// Package reviewfile holds what claudio-proxy and the claudio CLI share before they post a
// document to claudio-server: the path rules of spec section 12, the title default and the
// app name taken from the working directory. The server never reads files itself (spec D4).
package reviewfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"claudio/internal/model"
)

var allowedExt = map[string]bool{".md": true, ".markdown": true, ".mdx": true, ".txt": true}

// Doc is a file that passed the path rules.
type Doc struct {
	Path    string // relative to cwd when the file is inside it, else the resolved absolute path
	Content string
	Title   string
}

// Read applies the path rules to path (relative to cwd or absolute) and returns the file.
// The resolved file must lie under the resolved cwd or the resolved <home>/c; an empty home
// leaves only the cwd.
func Read(cwd, path, home string) (Doc, error) {
	if strings.TrimSpace(path) == "" {
		return Doc{}, errors.New("path is empty")
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	cwdReal := evalOrEmpty(cwd)
	roots := []string{cwdReal}
	if home != "" {
		roots = append(roots, evalOrEmpty(filepath.Join(home, "c")))
	}
	inside := false
	for _, r := range roots {
		if _, ok := within(r, real); ok {
			inside = true
		}
	}
	if !inside {
		return Doc{}, fmt.Errorf("%s resolves to %s, outside this session's directory and ~/c", path, real)
	}
	if !allowedExt[strings.ToLower(filepath.Ext(real))] {
		return Doc{}, fmt.Errorf("%s: extension must be .md, .markdown, .mdx or .txt", path)
	}
	info, err := os.Stat(real)
	if err != nil {
		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return Doc{}, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > model.MaxReviewContent {
		return Doc{}, fmt.Errorf("%s is too large (%d bytes, limit %d)", path, info.Size(), model.MaxReviewContent)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if err := CheckContent(string(data)); err != nil {
		return Doc{}, fmt.Errorf("%s: %w", path, err)
	}
	shown := real
	if rel, ok := within(cwdReal, real); ok {
		shown = rel
	}
	return Doc{Path: filepath.ToSlash(shown), Content: string(data), Title: TitleOf(string(data), real)}, nil
}

// CheckContent enforces the limits that apply to content whether it came from a file or not.
func CheckContent(content string) error {
	switch {
	case strings.TrimSpace(content) == "":
		return errors.New("the document is empty")
	case len(content) > model.MaxReviewContent:
		return fmt.Errorf("the document is too large (%d bytes, limit %d)", len(content), model.MaxReviewContent)
	case !utf8.ValidString(content):
		return errors.New("the document is not valid UTF-8")
	}
	return nil
}

// TitleOf is the first level-1 heading outside a code fence, else the file name without its
// extension, else "Untitled document". It is cut to model.MaxReviewTitle runes.
func TitleOf(content, path string) string {
	fence := false
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
			continue
		}
		if !fence && strings.HasPrefix(line, "# ") {
			if h := strings.TrimSpace(line[2:]); h != "" {
				return clip(h)
			}
		}
	}
	if path != "" {
		base := filepath.Base(path)
		return clip(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	return "Untitled document"
}

// AppFromCwd names the app a session runs in: the folder right under the "c" directory that
// holds every app (~/c/<app>), so a task worktree such as ~/c/<app>/.worktrees/x counts too.
// It returns "" outside ~/c.
func AppFromCwd(cwd string) string {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(cwd)), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "c" && parts[i+1] != "" {
			return parts[i+1]
		}
	}
	return ""
}

// AbsURL makes the server's review URL absolute: the server may answer "/r/42".
func AbsURL(base, u string) string {
	if u == "" || strings.Contains(u, "://") {
		return u
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(u, "/")
}

func clip(s string) string {
	r := []rune(s)
	if len(r) > model.MaxReviewTitle {
		r = r[:model.MaxReviewTitle]
	}
	return string(r)
}

func evalOrEmpty(p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}

// within reports p relative to root (slash-separated) when p lies strictly under root.
func within(root, p string) (string, bool) {
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}
```

- [ ] **Step 4: Run to see them pass**

Run: `go test ./internal/reviewfile/ && gofmt -l internal/reviewfile`
Expected: `ok` and no file listed by gofmt (fix alignment in the test's `cases` map with `gofmt -w internal/reviewfile` if it lists one).

- [ ] **Step 5: Make the proxy reuse `AppFromCwd`**

In `internal/proxy/tools.go` replace the body of `appFromCwd` with a delegation (keep the function and its existing `TestAppFromCwd`), and drop the now-unused `path/filepath` import only if the compiler says so:

```go
// appFromCwd names the app a session runs in; see reviewfile.AppFromCwd.
func appFromCwd(cwd string) string { return reviewfile.AppFromCwd(cwd) }
```

Add `"claudio/internal/reviewfile"` to the imports.

Run: `go build ./... && go test ./internal/proxy/ -run TestAppFromCwd`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/reviewfile internal/proxy/tools.go
git commit -m "reviewfile: path rules, title default and app-from-cwd shared by the proxy and CLI"
```

---

### Task 3: `Client.CreateReview`, `Client.GetReview` and the `create_review` tool

**Files:**
- Modify: `internal/proxy/client.go`
- Create: `internal/proxy/review.go`
- Modify: `internal/proxy/tools.go` (`Register` last line)
- Test: `internal/proxy/review_test.go`

- [ ] **Step 1: Write the failing tests** (`internal/proxy/review_test.go`)

```go
package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// reviewServer fakes the P3 review routes and records every request.
type reviewServer struct {
	mu       sync.Mutex
	posts    []model.PostReviewRequest
	paths    []string // "METHOD /path" of every request
	answer   func(model.PostReviewRequest) (int, any)
	getBody  model.Review
	getCode  int
	srv      *httptest.Server
}

type reviewHarness struct {
	*reviewServer
	cwd, home string
	client    *Client
	session   *mcp.ClientSession
}

func newReviewHarness(t *testing.T) *reviewHarness {
	t.Helper()
	rs := &reviewServer{getCode: 200}
	rs.answer = func(req model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 42, Version: 1, Status: model.ReviewStatusOpen, App: req.App, Title: req.Title, URL: "/r/42"}
	}
	rs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		rs.paths = append(rs.paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/reviews":
			var req model.PostReviewRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("bad review body: %v", err)
			}
			rs.posts = append(rs.posts, req)
			code, body := rs.answer(req)
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(body)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/reviews/"):
			w.WriteHeader(rs.getCode)
			if rs.getCode/100 == 2 {
				json.NewEncoder(w).Encode(rs.getBody)
			} else {
				w.Write([]byte(`{"error":"review not found"}`))
			}
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(rs.srv.Close)

	base := t.TempDir()
	h := &reviewHarness{reviewServer: rs, cwd: filepath.Join(base, "c", "claudio"), home: filepath.Join(base, "home")}
	if err := os.MkdirAll(h.cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	tid := int64(9)
	h.client = &Client{BaseURL: rs.srv.URL, HTTP: rs.srv.Client(), MaxBackoff: 20 * time.Millisecond, TaskID: &tid, Home: h.home,
		Session: model.Session{ID: "s1", Machine: "pc", Cwd: h.cwd}}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, h.client, Options{PollEvery: time.Second, MaxBlock: time.Second})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	var err error
	h.session, err = mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.session.Close() })
	return h
}

func (h *reviewHarness) write(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.Join(h.cwd, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// call runs a tool and returns its structured output and whether it failed.
func (h *reviewHarness) call(t *testing.T, name string, args map[string]any, out any) (failed bool, text string) {
	t.Helper()
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return true, err.Error()
	}
	if res.IsError {
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		return true, text
	}
	if out != nil {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	return false, ""
}

func TestCreateReviewFromFile(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "docs/specs/a-design.md", "# Alpha Design\n\nwords\n")
	var out CreateReviewOutput
	if failed, text := h.call(t, "create_review", map[string]any{"path": "docs/specs/a-design.md", "summary": "  The alpha spec; check section 2.  "}, &out); failed {
		t.Fatalf("create_review failed: %s", text)
	}
	if out.ReviewID != 42 || out.Version != 1 || out.Status != "open" || out.URL != h.srv.URL+"/r/42" {
		t.Fatalf("unexpected output: %+v", out)
	}
	for _, want := range []string{"Do not wait", "complete_task", out.URL} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message %q lacks %q", out.Message, want)
		}
	}
	if len(h.posts) != 1 {
		t.Fatalf("want exactly one POST, got %d", len(h.posts))
	}
	p := h.posts[0]
	if p.Path != "docs/specs/a-design.md" || p.Title != "Alpha Design" || p.App != "claudio" || p.Summary != "The alpha spec; check section 2." ||
		p.Content != "# Alpha Design\n\nwords\n" || p.Machine != "pc" || p.Cwd != h.cwd || p.SessionID != "s1" || p.ReviewID != 0 {
		t.Fatalf("unexpected body: %+v", p)
	}
	if p.TaskID == nil || *p.TaskID != 9 {
		t.Fatalf("task id should default to the session's CLAUDIO_TASK_ID, got %v", p.TaskID)
	}
	// Non-blocking: nothing but the single POST was requested (no wait, no poll).
	if len(h.paths) != 1 || h.paths[0] != "POST /api/reviews" {
		t.Fatalf("unexpected requests: %v", h.paths)
	}
}

func TestCreateReviewContentModeAndOverrides(t *testing.T) {
	h := newReviewHarness(t)
	var out CreateReviewOutput
	if failed, text := h.call(t, "create_review", map[string]any{"content": "# From Memory\n", "summary": "s", "title": "My Title", "task_id": 55, "attention": "silent"}, &out); failed {
		t.Fatalf("content mode failed: %s", text)
	}
	p := h.posts[0]
	if p.Path != "" || p.Content != "# From Memory\n" || p.Title != "My Title" || p.Attention != "silent" || p.TaskID == nil || *p.TaskID != 55 {
		t.Fatalf("unexpected body: %+v", p)
	}
	// Without a title the heading is used.
	h.call(t, "create_review", map[string]any{"content": "# Heading Title\n", "summary": "s"}, nil)
	if got := h.posts[1].Title; got != "Heading Title" {
		t.Errorf("title = %q, want the first heading", got)
	}
}

func TestCreateReviewRevisionPassesReviewID(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "spec.md", "# Spec v2\n")
	h.answer = func(req model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 43, Version: 2, Status: model.ReviewStatusOpen, URL: "/r/43"}
	}
	var out CreateReviewOutput
	// A revision needs no summary and no title; change_summary and review_id are what matter.
	if failed, text := h.call(t, "create_review", map[string]any{"path": "spec.md", "review_id": 42, "change_summary": "Rewrote section 2"}, &out); failed {
		t.Fatalf("revision failed: %s", text)
	}
	if out.ReviewID != 43 || out.Version != 2 || !strings.Contains(out.Message, "v2") {
		t.Fatalf("unexpected output: %+v", out)
	}
	p := h.posts[0]
	if p.ReviewID != 42 || p.ChangeSummary != "Rewrote section 2" || p.Summary != "" || p.Title != "" {
		t.Fatalf("a revision must pass review_id and change_summary, and leave title to the server: %+v", p)
	}
}

func TestCreateReviewValidation(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "ok.md", "# ok\n")
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"both path and content": {map[string]any{"path": "ok.md", "content": "# x", "summary": "s"}, "exactly one"},
		"neither":               {map[string]any{"summary": "s"}, "exactly one"},
		"no summary on v1":      {map[string]any{"path": "ok.md"}, "summary is required"},
		"bad attention":         {map[string]any{"path": "ok.md", "summary": "s", "attention": "loud"}, "attention"},
		"outside the roots":     {map[string]any{"path": "/etc/hosts", "summary": "s"}, "outside"},
		"wrong extension":       {map[string]any{"path": "/etc/passwd", "summary": "s"}, "outside"},
		"missing file":          {map[string]any{"path": "nope.md", "summary": "s"}, "cannot read"},
	}
	for name, c := range cases {
		if failed, text := h.call(t, "create_review", c.args, nil); !failed || !strings.Contains(text, c.want) {
			t.Errorf("%s: failed=%v text=%q, want an error mentioning %q", name, failed, text, c.want)
		}
	}
	if len(h.paths) != 0 {
		t.Fatalf("validation must fail before any HTTP call, got %v", h.paths)
	}

	// Outside ~/c the app cannot be derived, which only a first version needs.
	h.client.Session.Cwd = t.TempDir()
	if err := os.WriteFile(filepath.Join(h.client.Session.Cwd, "d.md"), []byte("# d"), 0o644); err != nil {
		t.Fatal(err)
	}
	if failed, text := h.call(t, "create_review", map[string]any{"path": "d.md", "summary": "s"}, nil); !failed || !strings.Contains(text, "app") {
		t.Errorf("a cwd outside ~/c must fail with an app error, got failed=%v %q", failed, text)
	}
}

func TestCreateReviewServerRefusal(t *testing.T) {
	h := newReviewHarness(t)
	h.answer = func(model.PostReviewRequest) (int, any) {
		return 409, map[string]string{"error": "review 42 is already decided"}
	}
	failed, text := h.call(t, "create_review", map[string]any{"content": "# x", "summary": "s", "review_id": 42}, nil)
	if !failed || !strings.Contains(text, "already decided") {
		t.Fatalf("a 409 must reach the agent with the server's text, got failed=%v %q", failed, text)
	}
}

func TestCreateReviewServerDownGivesUpAndPointsAtFallback(t *testing.T) {
	h := newReviewHarness(t)
	old := createReviewTimeout
	createReviewTimeout = 300 * time.Millisecond
	t.Cleanup(func() { createReviewTimeout = old })
	h.srv.Close()
	start := time.Now()
	failed, text := h.call(t, "create_review", map[string]any{"content": "# x", "summary": "s"}, nil)
	if !failed || !strings.Contains(text, "Plannotator") {
		t.Fatalf("want a failure that names the Plannotator fallback, got failed=%v %q", failed, text)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("create_review must give up quickly, took %s", time.Since(start))
	}
}

func TestCreateReviewDescriptionTellsAgentNotToWait(t *testing.T) {
	h := newReviewHarness(t)
	tools, err := h.session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tl := range tools.Tools {
		if tl.Name != "create_review" {
			continue
		}
		found = true
		for _, want := range []string{"Commit the document", "print the", "Do not wait", "complete_task"} {
			if !strings.Contains(tl.Description, want) {
				t.Errorf("create_review description lacks %q: %q", want, tl.Description)
			}
		}
	}
	if !found {
		t.Fatal("create_review is not registered")
	}
}
```

The revision case outside `~/c` is covered by this additional test:

```go
func TestCreateReviewRevisionNeedsNoApp(t *testing.T) {
	h := newReviewHarness(t)
	h.client.Session.Cwd = t.TempDir() // not under ~/c: no app can be derived
	if err := os.WriteFile(filepath.Join(h.client.Session.Cwd, "d.md"), []byte("# d"), 0o644); err != nil {
		t.Fatal(err)
	}
	if failed, text := h.call(t, "create_review", map[string]any{"path": "d.md", "review_id": 42, "change_summary": "c"}, nil); failed {
		t.Fatalf("a revision takes its app from the previous version, got %q", text)
	}
	if h.posts[0].App != "" {
		t.Errorf("app must be omitted when it cannot be derived, got %q", h.posts[0].App)
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/proxy/ -run 'CreateReview'`
Expected: FAIL to compile (`Client.Home`, `createReviewTimeout`, `CreateReviewInput` undefined).

- [ ] **Step 3: Add the client methods** (append to `internal/proxy/client.go`; add `"os"` to its imports)

```go
// home is the directory whose "c" folder holds every app; empty Home means the user's home.
func (c *Client) home() string {
	if c.Home != "" {
		return c.Home
	}
	h, _ := os.UserHomeDir()
	return h
}

// CreateReview posts a document as version 1, or as the next version of req.ReviewID. It
// returns as soon as the server has stored it; nothing waits for a decision.
func (c *Client) CreateReview(ctx context.Context, req model.PostReviewRequest) (model.Review, error) {
	var out model.Review
	_, err := c.do(ctx, "POST", "/api/reviews", req, &out)
	return out, err
}

// GetReview fetches one review with its annotations.
func (c *Client) GetReview(ctx context.Context, id int64) (model.Review, error) {
	var out model.Review
	_, err := c.do(ctx, "GET", fmt.Sprintf("/api/reviews/%d", id), nil, &out)
	return out, err
}
```

And add the field to the `Client` struct:

```go
	// Home overrides the user's home directory, whose "c" folder is an allowed review root.
	// Tests set it; empty means os.UserHomeDir.
	Home string
```

- [ ] **Step 4: Implement the tool** (`internal/proxy/review.go`)

```go
package proxy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// createReviewTimeout bounds how long create_review retries a server that is down.
var createReviewTimeout = 2 * time.Minute

// CreateReviewInput is the create_review argument.
type CreateReviewInput struct {
	Path          string `json:"path,omitempty" jsonschema:"markdown file to review, relative to cwd or absolute"`
	Content       string `json:"content,omitempty" jsonschema:"markdown content when not backed by a file"`
	Title         string `json:"title,omitempty" jsonschema:"short title; defaults to first heading or filename"`
	Summary       string `json:"summary" jsonschema:"2-4 sentences explaining what the document is and what to review"`
	ReviewID      int64  `json:"review_id,omitempty" jsonschema:"previous review id when publishing a revised version"`
	ChangeSummary string `json:"change_summary,omitempty" jsonschema:"brief summary of what changed in this revision (for v2+)"`
	TaskID        int64  `json:"task_id,omitempty" jsonschema:"originating task id; defaults to CLAUDIO_TASK_ID"`
	Attention     string `json:"attention,omitempty" jsonschema:"buzz (default), badge, or silent"`
}

// CreateReviewOutput is the create_review result.
type CreateReviewOutput struct {
	ReviewID int64  `json:"review_id"`
	Version  int    `json:"version"`
	URL      string `json:"url"`
	Status   string `json:"status"`
	Message  string `json:"message"`
}

const createReviewDescription = `Put a markdown document (a spec, a plan, any .md/.txt file) in front of the user for review and return at once. It does not wait for the user.
Commit the document, call create_review, print the returned URL for the user, and finish your turn, or call complete_task if you are in a Claudio task. Do not wait for approval, do not poll, and do not call ask_question about the review: the server pushes a notification to the user's phone, who reads the document in the Claudio app, comments on or deletes any span of text, and decides: approve, approve with a note, send feedback or reject.
The decision reaches Claudio's task system without you: an approval is recorded on the originating task (task_id, which defaults to CLAUDIO_TASK_ID); "send feedback" queues a revision task that edits the file and calls create_review again with review_id set to this review's id and a change_summary, which publishes the next version and notifies the user again; a rejection is recorded on the task.
Give exactly one of path (a file under your working directory or ~/c, .md/.markdown/.mdx/.txt, at most 1 MiB, UTF-8) or content. summary is required for a first version: 2-4 sentences on what the document is and what to look at. When publishing a revised version, pass review_id and change_summary (summary and title may be left out).
Use get_review later only if you need the user's decision or annotations.`

func registerReviewTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{Name: "create_review", Description: createReviewDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in CreateReviewInput) (*mcp.CallToolResult, CreateReviewOutput, error) {
			out, err := createReview(ctx, c, in)
			return nil, out, err
		})
	registerGetReview(s, c)
}

func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateReviewOutput, error) {
	in.Summary = strings.TrimSpace(in.Summary)
	if in.ReviewID == 0 && in.Summary == "" {
		return CreateReviewOutput{}, errors.New("summary is required for a first version (2-4 sentences on what the document is and what to review)")
	}
	switch in.Attention {
	case "", "buzz", "badge", "silent":
	default:
		return CreateReviewOutput{}, fmt.Errorf("attention must be buzz, badge or silent, not %q", in.Attention)
	}
	hasPath, hasContent := strings.TrimSpace(in.Path) != "", strings.TrimSpace(in.Content) != ""
	if hasPath == hasContent {
		return CreateReviewOutput{}, errors.New("give exactly one of path or content")
	}

	req := model.PostReviewRequest{
		ReviewID: in.ReviewID, SessionID: c.Session.ID, Machine: c.Session.Machine, Cwd: c.Session.Cwd,
		Summary: in.Summary, ChangeSummary: strings.TrimSpace(in.ChangeSummary), Attention: in.Attention,
		Title: strings.TrimSpace(in.Title), App: reviewfile.AppFromCwd(c.Session.Cwd),
	}
	if req.App == "" && in.ReviewID == 0 {
		return CreateReviewOutput{}, fmt.Errorf("app is required: this session's directory %q is not inside an app folder (~/c/<app>)", c.Session.Cwd)
	}
	switch {
	case in.TaskID > 0:
		req.TaskID = &in.TaskID
	case c.TaskID != nil:
		id := *c.TaskID
		req.TaskID = &id
	}

	if hasPath {
		doc, err := reviewfile.Read(c.Session.Cwd, in.Path, c.home())
		if err != nil {
			return CreateReviewOutput{}, err
		}
		req.Path, req.Content = doc.Path, doc.Content
		if req.Title == "" && in.ReviewID == 0 {
			req.Title = doc.Title
		}
	} else {
		if err := reviewfile.CheckContent(in.Content); err != nil {
			return CreateReviewOutput{}, err
		}
		req.Content = in.Content
		if req.Title == "" && in.ReviewID == 0 {
			req.Title = reviewfile.TitleOf(in.Content, "")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, createReviewTimeout)
	defer cancel()
	rv, err := c.CreateReview(ctx, req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return CreateReviewOutput{}, fmt.Errorf("claudio-server did not accept the review (%w); if it stays down, fall back to the Plannotator flow", err)
		}
		return CreateReviewOutput{}, err
	}
	url := reviewfile.AbsURL(c.BaseURL, rv.URL)
	msg := fmt.Sprintf("Review #%d (v%d) is open at %s. The user is notified on their phone. Do not wait for the decision: print this URL and finish your turn", rv.ID, rv.Version, url)
	if c.TaskID != nil || req.TaskID != nil {
		msg += ", then call complete_task"
	}
	msg += "."
	if rv.Version > 1 {
		msg += " The previous version is superseded."
	}
	return CreateReviewOutput{ReviewID: rv.ID, Version: rv.Version, URL: url, Status: rv.Status, Message: msg}, nil
}
```

`registerGetReview` is added in Task 4; for this task add a temporary stub at the bottom of `review.go` so the package compiles, and delete it in Task 4:

```go
// TEMP: replaced in Task 4.
func registerGetReview(s *mcp.Server, c *Client) {}
```

Finally in `internal/proxy/tools.go`, add as the last line inside `Register` (after the `orchestrate_project` tool):

```go
	registerReviewTools(s, c)
```

- [ ] **Step 5: Run to see them pass**

Run: `go test ./internal/proxy/`
Expected: PASS (the whole package, so nothing regressed).

- [ ] **Step 6: Commit**

```bash
git add internal/proxy
git commit -m "proxy: non-blocking create_review tool with path rules, revision passthrough and a 2-minute server-down limit"
```

---

### Task 4: the `get_review` tool

**Prerequisite:** P2 is merged, so `internal/review` exists. Check: `go doc claudio/internal/review Feedback` prints the `Feedback(in FeedbackInput) string` signature and `go doc claudio/internal/review BlockNumber` exists. If not, stop and report that P2 has not landed; do not stub `internal/review` here.

**Files:**
- Modify: `internal/proxy/review.go`
- Test: `internal/proxy/review_test.go`

- [ ] **Step 1: Write the failing tests** (append to `review_test.go`)

```go
func TestGetReviewReturnsDecisionAndFeedback(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{
		ID: 5, Version: 2, App: "claudio", Path: "docs/a.md", Title: "A", Status: model.ReviewStatusRevising,
		Decision: model.ReviewDecisionChangesRequested, Note: "Tighten the intro", Content: "# A\n\nbody\n",
		Blocks: []model.ReviewBlock{{ID: "b0"}},
		Annotations: []model.ReviewAnnotation{
			{ID: 2, Kind: model.AnnotationKindDeletion, StartBlock: "b3", EndBlock: "b3", StartOffset: 0, EndOffset: 9, Quote: "drop this sentence", LineStart: 20, LineEnd: 20, Body: "not needed"},
			{ID: 1, Kind: model.AnnotationKindComment, StartBlock: "b1", EndBlock: "b1", StartOffset: 4, EndOffset: 12, Quote: "unclear wording", LineStart: 5, LineEnd: 5, Body: "what does this mean?"},
		},
	}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 5}, &out); failed {
		t.Fatalf("get_review failed: %s", text)
	}
	if out.Review.ID != 5 || out.Review.Status != model.ReviewStatusRevising || out.Review.Decision != model.ReviewDecisionChangesRequested || len(out.Review.Annotations) != 2 {
		t.Fatalf("unexpected review: %+v", out.Review)
	}
	if out.Review.Content != "" || out.Review.Blocks != nil {
		t.Error("content and blocks must be stripped from the result")
	}
	for _, want := range []string{"unclear wording", "what does this mean?", "drop this sentence", "Tighten the intro"} {
		if !strings.Contains(out.Feedback, want) {
			t.Errorf("feedback lacks %q:\n%s", want, out.Feedback)
		}
	}
	// The fixture lists the b3 deletion first; the b1 comment must come out first (block order).
	if strings.Index(out.Feedback, "unclear wording") > strings.Index(out.Feedback, "drop this sentence") {
		t.Errorf("feedback must list annotations in document order:\n%s", out.Feedback)
	}
	if h.paths[len(h.paths)-1] != "GET /api/reviews/5" {
		t.Errorf("unexpected request: %v", h.paths)
	}
}

func TestGetReviewOpenWithoutAnnotationsHasNoFeedback(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 6, Version: 1, Status: model.ReviewStatusOpen, URL: "/r/6"}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 6}, &out); failed {
		t.Fatal(text)
	}
	if out.Feedback != "" || out.Review.Status != "open" || out.Review.URL != h.srv.URL+"/r/6" {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestGetReviewErrors(t *testing.T) {
	h := newReviewHarness(t)
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 0}, nil); !failed || !strings.Contains(text, "review_id") {
		t.Errorf("review_id 0 must be refused, got failed=%v %q", failed, text)
	}
	h.getCode = 404
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 99}, nil); !failed || !strings.Contains(text, "not found") {
		t.Errorf("a 404 must reach the agent, got failed=%v %q", failed, text)
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/proxy/ -run GetReview`
Expected: FAIL (`GetReviewOutput` undefined / tool not found).

- [ ] **Step 3: Implement** (in `internal/proxy/review.go`: delete the TEMP stub, add the imports `"sort"` and `"claudio/internal/review"`, and append)

```go
// GetReviewInput is the get_review argument.
type GetReviewInput struct {
	ReviewID int64 `json:"review_id" jsonschema:"id returned by create_review"`
}

// GetReviewOutput is the get_review result.
type GetReviewOutput struct {
	Review   model.Review `json:"review"`
	Feedback string       `json:"feedback"`
}

const getReviewDescription = `Read the state of a review made with create_review: its status (open, revising, decided, superseded), the user's decision and note, its annotations, and "feedback", the same markdown the revision task is given (comments and deletions in document order, with line numbers and quotes). Use it to find out what the user decided after a resume, or to read the annotations of a review you are revising. It returns at once and never waits for the user.`

func registerGetReview(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{Name: "get_review", Description: getReviewDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in GetReviewInput) (*mcp.CallToolResult, GetReviewOutput, error) {
			out, err := getReview(ctx, c, in)
			return nil, out, err
		})
}

func getReview(ctx context.Context, c *Client, in GetReviewInput) (GetReviewOutput, error) {
	if in.ReviewID <= 0 {
		return GetReviewOutput{}, errors.New("review_id is required")
	}
	rv, err := c.GetReview(ctx, in.ReviewID)
	if err != nil {
		return GetReviewOutput{}, err
	}
	rv.Content, rv.Blocks = "", nil
	rv.URL = reviewfile.AbsURL(c.BaseURL, rv.URL)

	sorted := append([]model.ReviewAnnotation(nil), rv.Annotations...)
	sort.SliceStable(sorted, func(i, j int) bool {
		bi, bj := review.BlockNumber(sorted[i].StartBlock), review.BlockNumber(sorted[j].StartBlock)
		if bi != bj {
			return bi < bj
		}
		if sorted[i].StartOffset != sorted[j].StartOffset {
			return sorted[i].StartOffset < sorted[j].StartOffset
		}
		return sorted[i].ID < sorted[j].ID
	})
	anns := make([]review.Annotation, len(sorted))
	for i, a := range sorted {
		anns[i] = review.Annotation{Kind: a.Kind, StartBlock: a.StartBlock, EndBlock: a.EndBlock, StartOffset: a.StartOffset,
			EndOffset: a.EndOffset, Quote: a.Quote, Body: a.Body, LineStart: a.LineStart, LineEnd: a.LineEnd}
	}
	feedback := ""
	if len(anns) > 0 || strings.TrimSpace(rv.Note) != "" {
		feedback = review.Feedback(review.FeedbackInput{Path: rv.Path, Version: rv.Version, Decision: rv.Decision, Note: rv.Note, Annotations: anns})
	}
	return GetReviewOutput{Review: rv, Feedback: feedback}, nil
}
```

(The `review.Annotation` and `review.FeedbackInput` field names are the ones P2's plan defines; if P2 changed a name when it landed, follow its code, not this snippet.)

- [ ] **Step 4: Run to see them pass**

Run: `go test ./internal/proxy/ && go vet ./internal/proxy/`
Expected: PASS, no vet output.

- [ ] **Step 5: Commit**

```bash
git add internal/proxy
git commit -m "proxy: get_review tool returns status, decision, annotations and the revision feedback markdown"
```

---

### Task 5: `claudio review` CLI

**Files:**
- Modify: `cmd/claudio/main.go`
- Test: `cmd/claudio/main_test.go`

- [ ] **Step 1: Write the failing tests** (append to `main_test.go`; add imports `"bytes"`, `"os"`, `"path/filepath"` as needed)

```go
// reviewFixture returns a fake server, a cwd under a fake ~/c/claudio holding docs/a.md, and
// the bodies the server received. It points HOME at an empty dir and chdirs into the cwd.
func reviewFixture(t *testing.T, answer func(model.PostReviewRequest) (int, any)) (*httptest.Server, *[]model.PostReviewRequest) {
	t.Helper()
	var got []model.PostReviewRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/reviews" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var req model.PostReviewRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		got = append(got, req)
		code, body := answer(req)
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	base := t.TempDir()
	cwd := filepath.Join(base, "c", "claudio")
	if err := os.MkdirAll(filepath.Join(cwd, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "docs", "a.md"), []byte("# Alpha\n\ntext\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("CLAUDIO_MACHINE", "pc")
	t.Chdir(cwd)
	return srv, &got
}

func okReview(model.PostReviewRequest) (int, any) {
	return 201, model.Review{ID: 9, Version: 1, Status: "open", URL: "/r/9"}
}

func TestCLIReviewPostsFileAndPrintsURL(t *testing.T) {
	srv, got := reviewFixture(t, okReview)
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = os.Stdout })

	// Flags after the file name work too.
	args := []string{"review", "docs/a.md", "--summary", "The alpha doc", "--attention", "badge"}
	if err := run(srv.URL, srv.Client(), args, "12"); err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.Path != "docs/a.md" || r.Title != "Alpha" || r.App != "claudio" || r.Summary != "The alpha doc" || r.Attention != "badge" ||
		r.Machine != "pc" || r.Content != "# Alpha\n\ntext\n" || r.TaskID == nil || *r.TaskID != 12 {
		t.Fatalf("unexpected body: %+v", r)
	}
	if want := "review #9 v1 (open)\n" + srv.URL + "/r/9\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

func TestCLIReviewJSONAndRevision(t *testing.T) {
	srv, got := reviewFixture(t, func(model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 10, Version: 2, Status: "open", URL: "/r/10"}
	})
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = os.Stdout })

	args := []string{"review", "--review-id", "9", "--change-summary", "Rewrote part 2", "--task-id", "3", "--json", "docs/a.md"}
	if err := run(srv.URL, srv.Client(), args, ""); err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.ReviewID != 9 || r.ChangeSummary != "Rewrote part 2" || r.Summary != "" || r.TaskID == nil || *r.TaskID != 3 {
		t.Fatalf("unexpected body: %+v", r)
	}
	var rv model.Review
	if err := json.Unmarshal(out.Bytes(), &rv); err != nil || rv.ID != 10 || rv.Version != 2 {
		t.Fatalf("--json must print the server's review on one line, got %q (%v)", out.String(), err)
	}
}

func TestCLIReviewErrors(t *testing.T) {
	srv, got := reviewFixture(t, func(model.PostReviewRequest) (int, any) {
		return 409, map[string]string{"error": "review 9 is already decided"}
	})
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no file":            {[]string{"review", "--summary", "s"}, "usage"},
		"two files":          {[]string{"review", "docs/a.md", "docs/a.md", "--summary", "s"}, "usage"},
		"no summary":         {[]string{"review", "docs/a.md"}, "--summary"},
		"bad attention":      {[]string{"review", "docs/a.md", "--summary", "s", "--attention", "loud"}, "attention"},
		"outside the roots":  {[]string{"review", "/etc/hosts", "--summary", "s"}, "outside"},
		"server says no":     {[]string{"review", "docs/a.md", "--summary", "s"}, "already decided"},
	} {
		err := run(srv.URL, srv.Client(), c.args, "")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want it to mention %q", name, err, c.want)
		}
	}
	if len(*got) != 1 {
		t.Errorf("only the last case may reach the server, got %d requests", len(*got))
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./cmd/claudio/ -run CLIReview`
Expected: FAIL to compile (`stdout` undefined) / `unknown subcommand "review"`.

- [ ] **Step 3: Implement** in `cmd/claudio/main.go`

Add to the imports: `"os"` is there; add `"claudio/internal/reviewfile"`. Update the package doc comment with one more line:

```go
//	claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--json]
```

Add a package variable and the `case`:

```go
// stdout is where review prints; tests swap it.
var stdout io.Writer = os.Stdout
```

Change the usage string to `usage: claudio <done|add|review> [args...]` and add before `default:`:

```go
	case "review":
		return runReview(baseURL, client, args[1:], envTaskID)
```

Append:

```go
// runReview posts one markdown file to POST /api/reviews and returns at once; it never waits
// for the user's decision.
func runReview(baseURL string, client *http.Client, args []string, envTaskID string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	title := fs.String("title", "", "short title; defaults to the first heading or the file name")
	summary := fs.String("summary", "", "2-4 sentences on what the document is and what to review")
	reviewID := fs.Int64("review-id", 0, "previous review id when publishing a revised version")
	changeSummary := fs.String("change-summary", "", "what changed in this revision")
	attention := fs.String("attention", "", "buzz (default), badge or silent")
	taskID := fs.Int64("task-id", 0, "originating task id; defaults to CLAUDIO_TASK_ID")
	asJSON := fs.Bool("json", false, "print the review as one JSON line")
	files, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(files) != 1 {
		return fmt.Errorf("usage: claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--attention A] [--task-id N] [--json]")
	}
	if *reviewID == 0 && strings.TrimSpace(*summary) == "" {
		return fmt.Errorf("claudio review: --summary is required for a first version")
	}
	switch *attention {
	case "", "buzz", "badge", "silent":
	default:
		return fmt.Errorf("claudio review: attention must be buzz, badge or silent, not %q", *attention)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("claudio review: %w", err)
	}
	home, _ := os.UserHomeDir()
	doc, err := reviewfile.Read(cwd, files[0], home)
	if err != nil {
		return fmt.Errorf("claudio review: %w", err)
	}
	app := reviewfile.AppFromCwd(cwd)
	if app == "" && *reviewID == 0 {
		return fmt.Errorf("claudio review: %q is not inside an app folder (~/c/<app>)", cwd)
	}
	machine := os.Getenv("CLAUDIO_MACHINE")
	if machine == "" {
		host, _ := os.Hostname()
		machine = strings.ToLower(strings.Split(host, ".")[0])
	}
	req := model.PostReviewRequest{
		ReviewID: *reviewID, Machine: machine, Cwd: cwd, App: app, Path: doc.Path, Summary: strings.TrimSpace(*summary),
		ChangeSummary: strings.TrimSpace(*changeSummary), Attention: *attention, Content: doc.Content, Title: strings.TrimSpace(*title),
	}
	if req.Title == "" && *reviewID == 0 {
		req.Title = doc.Title
	}
	if *taskID > 0 {
		req.TaskID = taskID
	} else if id, err := strconv.ParseInt(envTaskID, 10, 64); err == nil && id > 0 {
		req.TaskID = &id
	}
	var out model.Review
	if err := postJSON(client, baseURL+"/api/reviews", req, &out); err != nil {
		return err
	}
	out.URL = reviewfile.AbsURL(baseURL, out.URL)
	if *asJSON {
		return json.NewEncoder(stdout).Encode(out)
	}
	fmt.Fprintf(stdout, "review #%d v%d (%s)\n%s\n", out.ID, out.Version, out.Status, out.URL)
	return nil
}

// parseInterspersed parses flags that may come before or after the positional arguments,
// which flag.FlagSet does not (it stops at the first non-flag).
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}
```

- [ ] **Step 4: Run to see them pass**

Run: `go test ./cmd/claudio/ && go vet ./cmd/claudio/ && gofmt -l cmd internal`
Expected: PASS, no vet output, gofmt lists nothing (run `gofmt -w` on any file it lists, including the aligned `cases` map in the tests).

- [ ] **Step 5: Commit**

```bash
git add cmd/claudio
git commit -m "claudio review: post a markdown file to the review server and print its URL, no waiting"
```

---

### Task 6: manual e2e doc and full verification

**Files:**
- Modify: `docs/e2e.md` (append a section)

- [ ] **Step 1: Append the section**

````markdown
## Async document review: create_review, get_review, `claudio review` (P4)

Needs P3 deployed (`POST /api/reviews`, `GET /api/reviews/{id}`). Run from a directory under `~/c/<app>`.

1. CLI, first version:

   ```bash
   claudio review docs/superpowers/specs/<some-spec>.md --summary "Manual check of the review flow."
   ```

   Expect `review #N v1 (open)` and an absolute `.../r/N` URL, immediately (no waiting), and a push on the phone.
2. Re-post the same file unchanged: expect the same review id back (idempotent), not a v2.
3. Edit the file, then publish a revision (needs the review to be `open` or `revising`):

   ```bash
   claudio review docs/superpowers/specs/<some-spec>.md --review-id N --change-summary "Edited the intro."
   ```

   Expect `v2`, and `/r/N` now shows `Superseded`.
4. From an agent session with the `claudio` MCP server: call `create_review` with `path`, `summary`; it must return at once with `review_id`, `url`, `status: "open"`. Then `get_review` with that id: `status`, `decision`, `annotations` and `feedback` after the user has commented and decided.
5. Path rules: `claudio review /etc/hosts --summary x` and a symlink inside the repo that points outside `~/c` must both be refused with a message naming the rule.
````

- [ ] **Step 2: Run the whole gate**

Run: `go vet ./... && go test ./...`
Expected: all packages `ok`.

- [ ] **Step 3: Rebuild the binaries the machines use** (the `claudio` MCP server in sessions is `~/.local/bin/claudio-proxy`)

Run: `./activate`
Expected: it rebuilds and installs `claudio`, `claudio-proxy` and friends without error. If `./activate` restarts services or deploys, do not run it here: report instead; the controller deploys after merge.

- [ ] **Step 4: Commit**

```bash
git add docs/e2e.md
git commit -m "docs: manual e2e check for create_review, get_review and claudio review"
```

---

### Task 7 (P7): cut `agents-configs` over to `create_review`

**Repo:** `~/c/agents-configs`, committed on `main` there. This task edits files outside the claudio worktree; run every command with `git -C ~/c/agents-configs`. Do not push (git-sync does it) and do not touch `bin/plannotator-review.sh`, which stays as the fallback (spec section 13).

**Gate, do first.** Cut over only once the tools are real. Stop and report instead of editing if either check fails:

```bash
curl -s -o /dev/null -w '%{http_code}\n' http://192.168.1.1:4610/api/reviews
```

Expected: `200` (P3 deployed). And `~/.local/bin/claudio-proxy` must offer the tool:

```bash
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}' '{"jsonrpc":"2.0","method":"notifications/initialized"}' '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | timeout 5 ~/.local/bin/claudio-proxy 2>/dev/null | grep -c '"name":"create_review"'
```

Expected: `1`.

**Files (agents-configs):**
- Modify: `reference/plannotator-spec-review.md`
- Modify: `skills/brainstorming/SKILL.md` (the User Review Gate block and the "Inside a Claudio task" paragraph)
- Modify: `skills/writing-plans/SKILL.md` (the "A spec, not a plan" bullet)
- Modify: `rules/plannotator-spec-review.md` (stub)

- [ ] **Step 1: Rewrite `reference/plannotator-spec-review.md`.** Replace the whole file with the text below. It puts `create_review` first and keeps the existing Plannotator instructions, unchanged in substance, as the fallback and the tool for everything that is not a markdown file.

````markdown
# Reviewing specs and documents

A written spec (`docs/superpowers/specs/*-design.md`) is reviewed by the user in Claudio's own
async review, not in Plannotator, whenever the `claudio` MCP server offers `create_review`. The
review never blocks: you create it, give the user its link, and stop. The user gets a push
notification, reads and annotates the document in the Claudio app (or at the link), and decides.
Plannotator is only the fallback (see the end) and the tool for what `create_review` cannot show.

## Spec reviews with `create_review`

Whenever a brainstorming flow finishes a written spec, whichever copy of the skill is running
(`brainstorming` from this repo, or a plugin's `superpowers:brainstorming`), the user reviews it
before any implementation plan is written. Do not hand over the spec with "here's the path, what
would you change?" alone.

### Steps

1. Commit the spec.
2. Call the `claudio` MCP tool `create_review` with `path` (the spec, relative to the cwd) and
   `summary` (2-4 sentences: what the spec is and what the user should look at). Leave `task_id`
   out: it defaults to `CLAUDIO_TASK_ID`. It returns at once with `review_id` and `url`.
3. Give the user the `url` per the `vvterm-links` skill (alone in its own fenced block, with
   `#vvterm=Spec%20review` appended; for a plan, `Plan%20review`), and list the calls you made on
   their behalf so they can check them while reading. A push notification also reaches their phone.
4. Stop. Do not wait, poll, run `plannotator`, or ask the same thing through `ask_question`.
5. How the decision comes back, so you know what you will see later:
   - **Approve / Approve with note:** recorded on the originating task (`approval_status`); the
     note is guidance for the plans, not a change request.
   - **Send feedback:** the server queues a revision task (`Revise <title> (vN)`) that edits the
     spec and calls `create_review` again with `review_id`, publishing the next version and
     notifying the user again. You do nothing.
   - **Reject:** recorded on the task with the reason; do not queue anything.
6. Interactive session: do not hand the spec on (`orchestrate_app`, or writing-plans) until the
   user says in chat that it is approved, or `get_review` with the `review_id` shows `decision`
   `approved` or `approved_with_note`. Call `get_review` when the user comes back and you need to
   know; it returns at once with the status, annotations and the formatted feedback.

### Inside a Claudio task

When `CLAUDIO_TASK_ID` is set, `claudio-runner` started the session unattended and nobody watches
the terminal. A task prompt that says "write the spec, commit, then call `complete_task`" still
gets the review (task #89 in daisolar skipped it and the user never got a link). Between
committing the spec and `complete_task`:

1. Call `create_review` as in step 2 above. The review is attached to this task automatically.
2. Do not call `ask_question` for the link, do not run Plannotator and do not wait: the push
   notification is the link. Put the URL in your final message anyway.
3. Call `complete_task`; its summary says the spec is committed at `<path>`, is under review as
   review #`<id>` at `<url>` (decided asynchronously by the user), and is **not yet approved**.
   Never call `orchestrate_app` from a task: whoever reads the summary hands the spec on once
   `approval_status` shows approved.
4. A **revision task** (its prompt says `create_review` with a `review_id`): revise the document
   to address every annotation and the general note, commit it (do not merge, do not push), call
   `create_review` with the same `path`, `review_id` and a concise `change_summary`, then
   `complete_task`.

### When `create_review` is unavailable

If the `claudio` MCP server has no `create_review` (older install), or the call fails because
`claudio-server` is down (it retries for two minutes, then errors), use the Plannotator flow below
instead, exactly as before. Say in one line that you fell back and why.

## Plannotator (fallback, and what `create_review` cannot show)

Use it for anything that is not a markdown or text file (HTML, URLs, folders, code review), and
for spec reviews when `create_review` is unavailable. Every Plannotator review runs on the
macmini, at its own path of https://review.chiq.me (`https://review.chiq.me/<id>/`), whichever
machine you are on. Several reviews can be open at once. Never run `plannotator` directly: open
reviews with

```bash
~/c/agents-configs/bin/plannotator-review.sh <file.md | folder/ | https://...> [--gate] [--json]
```

On the macmini it runs Plannotator there; elsewhere it copies the files to the macmini, runs it over
ssh and streams the `--json` decision back to you, so you read the result as if it ran locally. It
prints the review's URL on stderr (read it from there), sets the review.chiq.me environment itself (no reliance on the macmini's `~/.zshrc`), drops
Plannotator's `share.plannotator.ai` link, and on exit removes the remote session. Exit codes: `75`
all 20 review ports are taken (it names the holders; never kill them, ask in chat), `69` the
macmini is unreachable or its router (`~/c/plannotator-router`, tmux session
`plannotator-router`, port 19432; restart with its `./serve`) is down (ask in chat), `64`/`66` bad arguments or a missing file. `--result-file` is
not supported; read `--json` from stdout.

### Spec review through Plannotator (fallback)

1. Commit the spec, then open it with Bash `run_in_background: true` (it blocks until the user
   decides in the browser, often longer than a foreground timeout):

   ```bash
   ~/c/agents-configs/bin/plannotator-review.sh docs/superpowers/specs/<file>.md --gate --json
   ```

2. Tell the user it is open and give them its link (the `open https://review.chiq.me/<id>/` line the
   script prints on stderr, plus its LAN twin `http://192.168.1.1:19432/<id>/`), each in its own line
   so it gets a copy button. Append `#vvterm=Spec%20review` (or `Plan%20review`) per the `vvterm-links` skill. Never pass on a
   `share.plannotator.ai` link, which carries the whole spec to an outside service.
   Alongside the link, still list the calls you made on the user's behalf so they can check them
   while reading.
3. Wait for the completion notification, then read the JSON output:
   - `"decision": "approved"`: go on to the implementation plan. A `"feedback"` field on an approval
     is guidance for the plan, not a change request.
   - Annotations or changes requested: address every one in the spec, commit, and open it again.
     Repeat until approved.
   - Closed without a decision: ask for approval in chat.
4. Other reviews being open is fine; each has its own path. If the command exits `75`, say so and ask
   in chat instead of killing any review. If it exits
   `69` (macmini unreachable, e.g. away from home without the WARP tunnel), ask in chat too.

### Inside a Claudio task (Plannotator fallback)

When `CLAUDIO_TASK_ID` is set and you are on this fallback, the review still runs before
`complete_task`:

1. Commit the spec and open it in the background exactly as in step 1 above (`--gate --json`,
   `run_in_background: true`). Read the `https://review.chiq.me/<id>/` URL from its stderr.
2. Send the link through the Claudio MCP `ask_question` tool (that is how it reaches the user's
   phone; the terminal does not). One question, header `Spec review`, with the review URL (with
   `#vvterm=Spec%20review`) and its LAN twin in the question text and the spec's path in the
   `summary`; options `Approved` and `Changes requested` (annotations are in Plannotator).
   Use `attention: "badge"`. While the question is open the task is `waiting_for_answer`, so the
   runner's idle reaper leaves it alone. If `ask_question` is missing, send the link with the
   `ntfy` skill instead and wait for the Plannotator decision.
3. When either the answer or the Plannotator JSON arrives, act on the JSON if there is one, else on
   the answer: approved → go on; changes requested → address every annotation, commit, open the
   review again and ask again with the new link. Repeat until approved.
4. Exit `75` or `69`: ask through `ask_question` for approval of the committed spec path instead.
5. Only then call `complete_task`; its summary says the spec was approved in Plannotator and carries
   any approval feedback. Still never call `orchestrate_app` from a task: whoever reads the summary
   hands the approved spec on.
````

- [ ] **Step 2: Update `skills/brainstorming/SKILL.md`.** Two edits.

  a. In the **User Review Gate** block, replace the opening sentence and the code block (the lines from `After the spec review loop passes, open the written spec in Plannotator so the user can mark it up in the browser:` through the closing fence of the `plannotator-review.sh` command) with:

  ````markdown
  After the spec review loop passes, put the written spec in front of the user with the `claudio` MCP tool `create_review` (non-blocking), per `~/c/agents-configs/reference/plannotator-spec-review.md`:

  - Call `create_review` with `path` (the committed spec) and a 2-4 sentence `summary`. It returns the review's URL at once; give it to the user (the `vvterm-links` skill says how) and stop. Do not wait, and do not hand the spec on until the user says it is approved in chat, or `get_review` shows an approving decision.
  - If `create_review` is not offered, or fails because the server is down, use the Plannotator fallback in that reference (`~/c/agents-configs/bin/plannotator-review.sh docs/superpowers/specs/<filename>.md --gate --json`, run with Bash `run_in_background: true`) and treat its JSON decision as the approval.
  ````

  b. Replace the bullet list that followed (the lines starting `- It always runs the review on the macmini` through `- Exit \`75\` ... or \`69\` ...`) with these three bullets, then keep the existing `> "Spec written and committed..."` chat fallback and the paragraph after it as they are:

  ```markdown
  - `get_review` (or the user, in chat) reports approved → proceed to Hand Off the Approved Spec. A note on an approval is guidance to carry into the plans (put it in the `orchestrate_app` summary), not a change request.
  - Feedback → a revision task revises the spec and publishes the next version by itself; do not edit the spec here unless the user asks you to.
  - Inside a Claudio task (`CLAUDIO_TASK_ID` set) → same gate: call `create_review`, put the URL in your final message and `complete_task` saying the spec is under review and not yet approved; see "Inside a Claudio task" in `~/c/agents-configs/reference/plannotator-spec-review.md`.
  ```

  c. In the final **Inside a Claudio task** paragraph under "Hand Off the Approved Spec", replace `with the link sent through \`ask_question\` because nobody watches the terminal; follow` with `with \`create_review\` (its push notification is the link; no \`ask_question\`); follow`, and keep the rest of the paragraph.

  Also change the checklist item `8. **User reviews written spec** — open it in Plannotator for the user to approve or annotate` to `8. **User reviews written spec** — create an async review (create_review) for the user to approve or annotate`.

- [ ] **Step 3: Update `skills/writing-plans/SKILL.md`.** Replace the whole bullet that starts `- **A spec, not a plan:**` with:

```markdown
- **A spec, not a plan:** if the task asks you to write or revise a spec (`docs/superpowers/specs/*-design.md`), the user still reviews it before `complete_task`: call `create_review` (non-blocking; the push notification is the link, no `ask_question`) and say in the `complete_task` summary that the spec is under review, not approved; follow "Inside a Claudio task" in `~/c/agents-configs/reference/plannotator-spec-review.md`.
```

- [ ] **Step 4: Update the stub `rules/plannotator-spec-review.md`.** Replace its text with:

```markdown
Whenever you finish a written spec (`docs/superpowers/specs/*-design.md`), in a brainstorming flow
or as a Claudio task (`CLAUDIO_TASK_ID` set, even when the task prompt only says to commit and call
`complete_task`), or any other document review is needed, read
`~/c/agents-configs/reference/plannotator-spec-review.md` first. Use the `claudio` MCP tool
`create_review` (non-blocking); never run `plannotator` directly.
```

- [ ] **Step 5: Check nothing contradicts the cutover**

Run:

```bash
grep -rn -i "plannotator" ~/c/agents-configs/skills/brainstorming/SKILL.md ~/c/agents-configs/skills/writing-plans/SKILL.md ~/c/agents-configs/rules/plannotator-spec-review.md ~/c/agents-configs/AGENTS.md | cut -c1-200
```

Expected: every remaining mention is the reference's pointer, the fallback, or `AGENTS.md`'s install note. In `AGENTS.md`, line 33's `plannotator-spec-review.md` entry in the `reference/*.md` list gets the words `(create_review first, Plannotator as fallback)` appended after its name, and the `./install.sh` paragraph keeps saying Plannotator is installed (it is still the fallback). Fix any other mention that still says specs are reviewed "in Plannotator".

- [ ] **Step 6: Commit on `main` in agents-configs** (stage only these files; the tree there must be clean first: `git -C ~/c/agents-configs status --short` prints nothing)

```bash
git -C ~/c/agents-configs checkout main
git -C ~/c/agents-configs add reference/plannotator-spec-review.md skills/brainstorming/SKILL.md skills/writing-plans/SKILL.md rules/plannotator-spec-review.md AGENTS.md
git -C ~/c/agents-configs commit -m "Spec reviews use the non-blocking create_review; Plannotator stays as the fallback and for non-markdown

Plannotator made the session wait on the user (or burn a long ask_question) and held a
15-26 MB process per open review. claudio-server now stores the document, pushes to the phone
and wires the decision into the task queue, so the agent creates the review, gives the link
and stops. The Plannotator steps are kept verbatim as the fallback for a down server and for
HTML, URLs, folders and code."
```

(End the message with the attribution line from the session's commit instructions.)

- [ ] **Step 7: Verify end to end** (the P7 "done when": the next spec task uses `create_review`). With a throwaway markdown file in any `~/c/<app>` checkout:

```bash
claudio review /path/inside/an/app/test-spec.md --summary "P7 cutover smoke test."
```

Expect the two-line output. Then confirm `git -C ~/c/agents-configs status --short` prints nothing and `git -C ~/c/agents-configs log --oneline -1` shows the cutover commit. The real proof is the next spec-writing Claudio task: its summary must carry a review URL and no Plannotator link.

---

## Self-Review

**Spec coverage**

- 9.1 `create_review` (input and output structs verbatim, description telling the agent to commit, print the URL and finish): Task 3. Non-blocking (one POST, no wait; test asserts a single request): Task 3. `review_id` passthrough and `change_summary` for revisions (spec section 6, "Publishing Version N+1"): Task 3. `task_id` defaulting to `CLAUDIO_TASK_ID`: Task 3. `attention` values and the server-side default `buzz` (D6): Task 3 passes `""` through.
- 9.2 `get_review` (`{review_id}` → `{review, feedback}`): Task 4.
- 9.3 CLI (`claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--json]`, same endpoint, returns immediately with URL and JSON): Task 5, plus `--attention` and `--task-id` as extras the tool also has.
- Section 12 path rules (cwd or `~/c` after `EvalSymlinks`, regular file, `.md .markdown .mdx .txt`, <= 1 MiB, UTF-8, server never reads files; D4): Task 2 (`reviewfile.Read`), with tests for symlink escape, outside roots, wrong extension (including a disguised symlink), directory, oversize, bad UTF-8. The spec's "Proxy" test list (non-blocking return, path rules, content mode, `review_id` passthrough): Task 3.
- Section 13 coexistence: Plannotator unchanged until P7; P7 keeps `plannotator-review.sh` and the reference's Plannotator text as the fallback and for non-markdown: Task 7.
- Section 16 P4 "done when `go test ./internal/proxy/...` passes": Tasks 3, 4, 6. P7 "next spec task uses `create_review` end-to-end": Task 7 steps 1 and 7 (the gate checks, the smoke test, and the named acceptance by the next real task).

**Placeholder scan:** none left. The only TEMP item (`registerGetReview` stub) is created in Task 3 and removed in Task 4, as both tasks say. The one place that follows another plan's code rather than this snippet is the `review.Annotation` / `review.FeedbackInput` field names in Task 4, and the task says so explicitly with a prerequisite check.

**Type consistency:** `model.PostReviewRequest` (Task 1) is the type used by `Client.CreateReview` (Task 3), the proxy tests' fake server, the CLI (Task 5) and the CLI tests. `reviewfile.Read(cwd, path, home) (Doc, error)`, `CheckContent`, `TitleOf(content, path)`, `AppFromCwd`, `AbsURL(base, u)` are defined once in Task 2 and called with those signatures in Tasks 3-5. `Client.Home` and `Client.home()` (Task 3) are used by the tool and the harness. `createReviewTimeout` is a package variable set only by tests. `CreateReviewInput/Output` and `GetReviewInput/Output` match the contract section.

## Interfaces other plans rely on

- **P3 must implement** `POST /api/reviews` accepting `model.PostReviewRequest` (the `review_id` field is the previous review's id; `app` may be empty when `review_id` is set; `content` is always present), answering a `model.Review` with `url` filled (relative `/r/N` or absolute, the clients make it absolute) and status `201` for a new version or `200` for an idempotent re-post; `409`/`422` with `{"error": "..."}`; and `GET /api/reviews/{id}` returning the `Review` with `annotations` (this plan strips `content` and `blocks` from `get_review` itself). The server computes `diff_summary`.
- **P5's revision prompt** must tell the revision agent to call `create_review` with the same `path`, `review_id: <id>` and a `change_summary` (summary and title may be omitted), then `complete_task`; the tool and CLI accept exactly that.
- **Path convention:** `path` sent to the server is relative to the session cwd when the file is inside it, so `(app, path)` stays equal between the originating task's worktree and the revision task's worktree.
- **Tool names registered by `proxy.Register`:** `create_review`, `get_review` (new), alongside the existing tools; `claudio-proxy`'s `main.go` needs no change.
- **Shared package** `internal/reviewfile` (`Read`, `CheckContent`, `TitleOf`, `AppFromCwd`, `AbsURL`) is available to any later code that reads a file for review.
- **agents-configs after P7:** `reference/plannotator-spec-review.md` leads with `create_review`; Plannotator is documented there as the fallback and for non-markdown. An approved spec's handoff (`orchestrate_app`) stays a human or interactive decision driven by `get_review` / the task's `approval_status` (spec open point 2: purely declarative).
