# Async Document Review P3 + P5: HTTP API, Events, Push and Decision Wiring Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Serve the review HTTP API (`internal/api/reviews.go`), publish `review.*` WebSocket events, send APNs pushes for `review_created` and `review_revised`, and wire the user's four decisions into Claudio's task system (approve/reject set `tasks.approval_*`, feedback spawns a queued revision task, publishing v2 supersedes v1 and re-notifies).

**Architecture:** Thin handlers in `internal/api` over the P1 store (`CreateReview`, `DecideReview`, annotation CRUD) and the P2 `internal/review` package (`Render`, `Summarize`, `Diff`, `Feedback`). The handlers add what the store deliberately does not do: URLs, rendered blocks, the diff summary, the revision-task prompt, events and pushes. `Store.DecideReview` already freezes the review, writes `tasks.approval_*` and creates the queued revision task atomically through a callback; P5 here is the callback, the feedback text, and the events around it. Push building lives in `internal/push/review.go`, mirroring `BuildTaskNotification`. One small store addition (`DeleteReview`) is needed because P1 only ships the pruning sweep.

**Tech Stack:** Go 1.27, `net/http` 1.22 patterns (`mux.HandleFunc("POST /api/reviews/{id}/decision", ...)`), `github.com/sideshow/apns2`, `github.com/coder/websocket` (existing `/ws`), standard `testing` + `httptest`.

**Spec:** `docs/superpowers/specs/2026-12-22-claudio-async-document-review-design.md`, section 16 phases **P3** and **P5**, plus section 6 (decisions, revision task, publishing v2), section 8 (routes, WS events) and section 11 (push payload).

---

## Scope and neighbours

**Prerequisites (must be merged before executing this plan):**

- **P1** (`2026-12-22-async-doc-review-1.md`): already in the tree (`internal/model/review.go`, `internal/store/reviews.go`, `review_annotations.go`, `review_decide.go`).
- **P2** (`2026-12-22-async-doc-review-2.md`): `internal/review` (`Render`, `Feedback`, `Diff`, `Summarize`) and `internal/api/reviewui` (`Mount`). This plan imports both. If P2 is not merged, `go build ./internal/api/...` fails at Task 3 Step 1: stop and merge P2 first.

**This plan owns:** `internal/api/reviews.go`, `review_decide.go`, `review_prompt.go`, `review_publish.go` (+ tests), `internal/push/review.go` (+ test), `Store.DeleteReview`, `model.Event` review fields, the `Notifier.NotifyReview` method, mounting `reviewui` and the daily prune loop in `cmd/claudio-server`, one `docs/e2e.md` section.

**Not owned (do not create):** the `create_review` / `get_review` MCP tools, path rules and the `claudio review` CLI (**P4**: the proxy reads the file, the server never touches the filesystem); iOS (`PushRoute.review`, `ReviewWebView`, **P6**); the `agents-configs` cutover (**P7**); the page itself (**P2**).

## Decisions made in this plan (where the spec is silent)

1. **`Review.URL` is `ReviewBaseURL + "/r/{id}"`.** `Server.ReviewBaseURL` comes from `CLAUDIO_PUBLIC_URL` and defaults to `""`, so URLs are relative (`/r/42`) and P4's proxy prefixes its own server URL. The iOS app builds its own `/r/{id}?client=ios` anyway.
2. **No new reopen route.** The spec's route table has none; `Store.ReopenReview` stays unused by HTTP (YAGNI).
3. **`POST /api/reviews` status codes:** `201` for a new review or a new version, `200` when the post was an idempotent re-post (nothing new, no event, no push). Both bodies are the review without `content`/`blocks`/`annotations`.
4. **Omitted `review_id`:** the handler looks for a live review of the same `(app, path)` (`FindLiveReview`). Same content: return it (`200`). Different content: publish it as the next version. A content-only review (no path) is never matched.
5. **Diff summary is computed before `CreateReview`** from the previous version's content and passed in `CreateReviewRequest.DiffSummary` (store never diffs, P1 decision 4). It is `review.Summarize(prev, new).String()`.
6. **Which post pushes:** only a real create (`created == true`). v1 pushes `review_created`, v2+ pushes `review_revised`. The push honors the review's `attention` (D6): `buzz` alert, `badge` badge-only, `silent` nothing.
7. **Decision handler order:** read the review, resolve the revision task's project, then call `DecideReview` once. The callback passed to `DecideReview` must not touch the store (it runs inside the store transaction on the only connection), so everything it needs is resolved first.
8. **Approval note:** for approve variants `tasks.approval_note` is `review.Feedback(...)` (note plus annotations, spec section 6); for reject it is the plain note. The annotation list used for it is read just before the decision; a comment added in the same millisecond from another device may be missed in that note (the review's own annotations are still intact). Accepted.
9. **Revision task project:** inherited from the originating task's `project_id` unless that project is `done` (spec section 6 step 3); otherwise none.
10. **Mutating routes require `Content-Type: application/json`** (spec section 12 CSRF rule), answering `415` otherwise. `DELETE`s have no body and are exempt.

## File structure

| File | Responsibility |
|---|---|
| Modify `internal/model/model.go` (`Event`, ~line 74) | `Review`, `ReviewAnnotation` fields |
| Modify `internal/store/reviews.go` | `ErrReviewLive`, `DeleteReview` |
| Modify `internal/store/reviews_test.go` | `DeleteReview` tests |
| Create `internal/push/review.go` | `BuildReviewNotification`, `Service.NotifyReview` |
| Create `internal/push/review_test.go` | payload and fan-out tests |
| Modify `internal/api/api.go` | `Notifier.NotifyReview`, `Server.ReviewBaseURL`, call `s.mountReviews(mux)` and `reviewui.Mount(mux)` |
| Modify `internal/api/api_test.go` | `fakeNotifier.NotifyReview` and `reviews` channel |
| Create `internal/api/reviews.go` | route table, helpers, list/get/diff/create/annotation/delete handlers |
| Create `internal/api/review_publish.go` | `publishReview`, `notifyReview`, `notifyBadge`, `defaultTitle` |
| Create `internal/api/review_prompt.go` | `revisionPrompt`, `fenceFor`, `toFeedbackAnnotations` |
| Create `internal/api/review_decide.go` | `decideReview` handler, `revisionProject` |
| Create `internal/api/reviews_test.go` | env helper, read, create/publish, annotation and delete tests |
| Create `internal/api/review_decide_test.go` | prompt tests, each decision, 409/422, full loop |
| Modify `cmd/claudio-server/main.go` | `CLAUDIO_PUBLIC_URL`, daily `PruneReviews` loop |
| Modify `docs/e2e.md` | append the async review API check |

Existing helpers reused: `writeJSON`, `writeErr`, `readJSON` (`internal/api/api.go`), `newServer`/`post` (`api_test.go`), `fakeSender`/`newTestStore` (`internal/push/apns_test.go`), `truncate`/`orDefault`/`BuildBadgeUpdate` (`internal/push/apns.go`).

---

### Task 1: Event fields and `Store.DeleteReview`

**Files:**
- Modify: `internal/model/model.go` (the `Event` struct)
- Modify: `internal/store/reviews.go`
- Test: `internal/store/reviews_test.go`

- [ ] **Step 1: Write the failing store test**

Append to `internal/store/reviews_test.go` (helpers `newStore`, `reviewReq`, `mustCreate`, `decide`, `nopRevision` already exist from P1; if a signature differs, read `reviews_test.go` and `review_decide_test.go` first and adapt the calls, not the assertions):

```go
func TestDeleteReview(t *testing.T) {
	st, _ := newStore(t)
	v1 := mustCreate(t, st, reviewReq("claudio", "docs/a.md", "# A\n\nfirst\n"))
	if err := st.DeleteReview(v1.ID); !errors.Is(err, ErrReviewLive) {
		t.Fatalf("open review: want ErrReviewLive, got %v", err)
	}
	req := reviewReq("claudio", "docs/a.md", "# A\n\nsecond\n")
	req.PreviousReviewID = &v1.ID
	v2, _, err := st.CreateReview(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteReview(v1.ID); err != nil { // v1 is superseded now
		t.Fatalf("superseded review: %v", err)
	}
	if _, err := st.GetReview(v1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("v1 should be gone, got %v", err)
	}
	got, err := st.GetReview(v2.ID)
	if err != nil || got.PreviousReviewID != nil {
		t.Fatalf("v2 should survive with its previous link cleared: %+v %v", got, err)
	}
	if err := st.DeleteReview(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: want ErrNotFound, got %v", err)
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/store/ -run TestDeleteReview -v`
Expected: FAIL to compile, `undefined: ErrReviewLive` / `st.DeleteReview undefined`.

- [ ] **Step 3: Implement**

In `internal/store/reviews.go`, next to `ErrReviewNotOpen`:

```go
// ErrReviewLive is returned when deleting a review that is still being worked on (draft, open
// or revising). Only decided and superseded reviews can be deleted.
var ErrReviewLive = errors.New("review is still open or revising")
```

and at the end of the file:

```go
// DeleteReview removes a decided or superseded review and its annotations (ON DELETE CASCADE).
// A newer version that pointed at it loses the previous link (ON DELETE SET NULL).
// ErrNotFound when id does not exist; ErrReviewLive when the review is draft, open or revising.
func (s *Store) DeleteReview(id int64) error {
	return s.inTx(func(tx *Store) error {
		var status string
		err := tx.db.QueryRow(`SELECT status FROM reviews WHERE id=?`, id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != model.ReviewStatusDecided && status != model.ReviewStatusSuperseded {
			return ErrReviewLive
		}
		_, err = tx.db.Exec(`DELETE FROM reviews WHERE id=?`, id)
		return err
	})
}
```

- [ ] **Step 4: Add the event fields**

In `internal/model/model.go`, inside `type Event struct`, after `AgentSettings` and update the `Type` comment to also list `review.{created,updated,deleted}, review.annotation.{created,updated,deleted}`:

```go
	// Review is set on review.created, review.updated and review.deleted. It carries no
	// Content, Blocks or Annotations: clients refetch GET /api/reviews/{id} for those.
	Review *Review `json:"review,omitempty"`
	// ReviewAnnotation is set on review.annotation.created, .updated and .deleted.
	ReviewAnnotation *ReviewAnnotation `json:"review_annotation,omitempty"`
```

- [ ] **Step 5: Run tests**

Run: `go test ./internal/store/ ./internal/model/ -run 'DeleteReview|Contract|Review' -v`
Expected: PASS (if `internal/model/contract_test.go` enumerates `Event` fields, extend its expectation with the two new fields).

- [ ] **Step 6: Commit**

```bash
git add internal/model/model.go internal/store/reviews.go internal/store/reviews_test.go
git commit -m "store: DeleteReview for decided and superseded reviews; Event gains review fields"
```

---

### Task 2: APNs `BuildReviewNotification` and `NotifyReview`

**Files:**
- Create: `internal/push/review.go`
- Test: `internal/push/review_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/push/review_test.go`:

```go
package push

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"claudio/internal/model"
)

func reviewPayload(t *testing.T, raw []byte) (map[string]any, map[string]any) {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p, p["aps"].(map[string]any)
}

func TestBuildReviewNotificationCreated(t *testing.T) {
	r := model.Review{ID: 42, Version: 1, App: "claudio", Title: "Async Document Review",
		Summary: "Design spec for non-blocking document review.", Attention: "buzz"}
	n := BuildReviewNotification(r, model.ReviewEventCreated, 3, "com.grillermo.claudio")
	if n == nil {
		t.Fatal("nil notification")
	}
	if n.Topic != "com.grillermo.claudio" || n.Priority != 10 {
		t.Fatalf("topic/priority: %+v", n)
	}
	p, aps := reviewPayload(t, n.Payload)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "Review: Async Document Review" || alert["subtitle"] != "claudio · v1" ||
		alert["body"] != "Design spec for non-blocking document review." {
		t.Fatalf("alert: %v", alert)
	}
	if aps["badge"] != float64(3) || aps["sound"] != "default" || aps["thread-id"] != "claudio" {
		t.Fatalf("aps: %v", aps)
	}
	if p["review_id"] != float64(42) || p["version"] != float64(1) || p["event"] != "review_created" {
		t.Fatalf("payload: %v", p)
	}
}

func TestBuildReviewNotificationRevised(t *testing.T) {
	r := model.Review{ID: 43, Version: 2, App: "claudio", Title: "Spec", Attention: "buzz",
		DiffSummary: "+18 / -7 lines across 3 sections", ChangeSummary: "Split section 4 in two."}
	n := BuildReviewNotification(r, model.ReviewEventRevised, 1, "t")
	_, aps := reviewPayload(t, n.Payload)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "Revised (v2): Spec" || alert["subtitle"] != "claudio · +18 / -7 lines across 3 sections" ||
		alert["body"] != "Split section 4 in two." {
		t.Fatalf("alert: %v", alert)
	}
	p, _ := reviewPayload(t, n.Payload)
	if p["review_id"] != float64(43) || p["version"] != float64(2) || p["event"] != "review_revised" {
		t.Fatalf("payload: %v", p)
	}
}

func TestBuildReviewNotificationDefaultsAndAttention(t *testing.T) {
	bare := model.Review{ID: 1, Version: 2, App: "claudio", Title: "T", Attention: "buzz"}
	_, aps := reviewPayload(t, BuildReviewNotification(bare, model.ReviewEventRevised, 0, "t").Payload)
	alert := aps["alert"].(map[string]any)
	if alert["subtitle"] != "claudio · revised" || alert["body"] != "A new version is ready to review." {
		t.Fatalf("revised defaults: %v", alert)
	}
	bare.Version = 1
	_, aps = reviewPayload(t, BuildReviewNotification(bare, model.ReviewEventCreated, 0, "t").Payload)
	if aps["alert"].(map[string]any)["body"] != "Open it to read and annotate." {
		t.Fatalf("created default body: %v", aps["alert"])
	}
	silent := bare
	silent.Attention = "silent"
	if BuildReviewNotification(silent, model.ReviewEventCreated, 1, "t") != nil {
		t.Fatal("silent must not push")
	}
	badge := bare
	badge.Attention = "badge"
	n := BuildReviewNotification(badge, model.ReviewEventCreated, 5, "t")
	_, aps = reviewPayload(t, n.Payload)
	if _, has := aps["alert"]; has || aps["badge"] != float64(5) {
		t.Fatalf("badge attention should be badge only: %v", aps)
	}
	if BuildReviewNotification(bare, "bogus", 0, "t") != nil {
		t.Fatal("unknown event must be nil")
	}
}

func TestBuildReviewNotificationStaysUnderAPNsLimit(t *testing.T) {
	big := strings.Repeat("<&\"é", 5000)
	r := model.Review{ID: 1, Version: 2, App: "claudio", Title: big, Summary: big,
		ChangeSummary: big, DiffSummary: big, Attention: "buzz"}
	for _, ev := range []string{model.ReviewEventCreated, model.ReviewEventRevised} {
		n := BuildReviewNotification(r, ev, 1, "t")
		if len(n.Payload) > 4096 {
			t.Fatalf("%s payload is %d bytes", ev, len(n.Payload))
		}
	}
}

func TestNotifyReviewSendsToEveryDevice(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-1", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "dev-1", Environment: "sandbox", Platform: "ios"})
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyReview(context.Background(), model.Review{ID: 7, Version: 1, App: "claudio", Title: "T", Attention: "buzz"},
		model.ReviewEventCreated, 1)
	if len(fake.sent) != 2 {
		t.Fatalf("want 2 pushes, got %d", len(fake.sent))
	}
	var nilSvc *Service
	nilSvc.NotifyReview(context.Background(), model.Review{}, model.ReviewEventCreated, 0) // must not panic
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/push/ -run Review -v`
Expected: FAIL to compile, `undefined: BuildReviewNotification`.

- [ ] **Step 3: Implement**

Create `internal/push/review.go`:

```go
package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"claudio/internal/model"

	"github.com/sideshow/apns2"
)

// NotifyReview sends the push for a review that was just published: event is
// model.ReviewEventCreated for v1 and model.ReviewEventRevised for v2 and later.
// openCount is the app icon badge (open questions plus open reviews).
func (s *Service) NotifyReview(ctx context.Context, r model.Review, event string, openCount int) {
	if s == nil || s.Sender == nil || s.Store == nil {
		return
	}
	n := BuildReviewNotification(r, event, openCount, s.Topic)
	if n == nil {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	s.sendAll(ctx, devices, n)
}

// BuildReviewNotification builds the alert for a published review (spec section 11), or nil for
// attention "silent" or an unknown event. Attention "badge" gives a badge-only update. The
// payload carries review_id, version and event next to "aps"; tapping it opens the review.
func BuildReviewNotification(r model.Review, event string, openCount int, topic string) *apns2.Notification {
	switch r.Attention {
	case "silent":
		return nil
	case "badge":
		return BuildBadgeUpdate(openCount, topic)
	}
	var title, subtitle, body string
	switch event {
	case model.ReviewEventCreated:
		title = "Review: " + r.Title
		subtitle = fmt.Sprintf("%s · v%d", r.App, r.Version)
		body = orDefault(r.Summary, "Open it to read and annotate.")
	case model.ReviewEventRevised:
		title = fmt.Sprintf("Revised (v%d): %s", r.Version, r.Title)
		subtitle = r.App + " · " + orDefault(r.DiffSummary, "revised")
		body = orDefault(r.ChangeSummary, "A new version is ready to review.")
	default:
		return nil
	}
	payload, _ := json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert": map[string]string{
				"title":    truncate(title, maxTaskTitle),
				"subtitle": truncate(subtitle, maxTaskTitle),
				"body":     truncate(body, maxTaskBody),
			},
			"badge":     openCount,
			"sound":     "default",
			"thread-id": r.App,
		},
		"review_id": r.ID,
		"version":   r.Version,
		"event":     event,
	})
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityHigh,
		Payload:  payload,
	}
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/push/ -v`
Expected: PASS (all push tests, old and new).

- [ ] **Step 5: Commit**

```bash
git add internal/push/review.go internal/push/review_test.go
git commit -m "push: NotifyReview for review_created and review_revised"
```

---

### Task 3: Server plumbing and the read routes (list, get, diff)

**Files:**
- Modify: `internal/api/api.go`, `internal/api/api_test.go`
- Create: `internal/api/reviews.go`, `internal/api/review_publish.go`
- Test: `internal/api/reviews_test.go`

- [ ] **Step 1: Extend the Notifier, the server and the test fake**

In `internal/api/api.go` add to the `Notifier` interface:

```go
	// NotifyReview reports a review that was just published: event is model.ReviewEventCreated
	// (v1) or model.ReviewEventRevised (v2 and later); openCount is the app icon badge.
	NotifyReview(ctx context.Context, r model.Review, event string, openCount int)
```

Add to `Server`:

```go
	// ReviewBaseURL prefixes Review.URL ("/r/{id}"). Empty gives relative URLs.
	ReviewBaseURL string
```

In `Handler()`, before `return mux`:

```go
	s.mountReviews(mux)
	reviewui.Mount(mux)
```

and add `"claudio/internal/api/reviewui"` to the imports.

In `internal/api/api_test.go` give `fakeNotifier` a review channel and method (nil channel drops, like `tasks`):

```go
type reviewNote struct {
	review    model.Review
	event     string
	openCount int
}
```

add the field `reviews chan reviewNote // nil: review pushes are dropped` to `fakeNotifier`, and:

```go
func (f *fakeNotifier) NotifyReview(_ context.Context, r model.Review, event string, openCount int) {
	if f.reviews != nil {
		f.reviews <- reviewNote{r, event, openCount}
	}
}
```

- [ ] **Step 2: Write the failing read-route tests and the shared test env**

Create `internal/api/reviews_test.go`:

```go
package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

// reviewEnv is a server with a store, a hub and a recording notifier.
type reviewEnv struct {
	srv *httptest.Server
	st  *store.Store
	hub *hub.Hub
	n   *fakeNotifier
}

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "reviews.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &reviewEnv{st: st, hub: hub.New(), n: &fakeNotifier{
		created: make(chan int, 8), badges: make(chan int, 8), tasks: make(chan taskNote, 8), reviews: make(chan reviewNote, 8),
	}}
	e.srv = httptest.NewServer((&Server{Store: st, Hub: e.hub, Notifier: e.n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(e.srv.Close)
	return e
}

// call sends a JSON request and decodes the answer into out (when non-nil); it returns the status.
func (e *reviewEnv) call(t *testing.T, method, path string, body, out any) int {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode != 204 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func (e *reviewEnv) wantPush(t *testing.T) reviewNote {
	t.Helper()
	select {
	case n := <-e.n.reviews:
		return n
	case <-time.After(2 * time.Second):
		t.Fatal("no review push")
		return reviewNote{}
	}
}

func (e *reviewEnv) wantNoPush(t *testing.T) {
	t.Helper()
	select {
	case n := <-e.n.reviews:
		t.Fatalf("unexpected review push %+v", n)
	case <-time.After(150 * time.Millisecond):
	}
}

// events collects hub events until stop is called.
func (e *reviewEnv) events() (get func() []model.Event) {
	ch, cancel := e.hub.Subscribe()
	var got []model.Event
	return func() []model.Event {
		time.Sleep(100 * time.Millisecond)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					return got
				}
				got = append(got, ev)
			default:
				cancel()
				return got
			}
		}
	}
}

func eventTypes(evs []model.Event) string {
	var ts []string
	for _, e := range evs {
		ts = append(ts, e.Type)
	}
	return strings.Join(ts, ",")
}

const specV1 = "# Spec\n\nIntro paragraph.\n\n## Design\n\nThe design is simple.\n"

func newReviewBody(content string) map[string]any {
	return map[string]any{"app": "claudio", "path": "docs/spec.md", "title": "Spec",
		"summary": "A spec.", "content": content, "machine": "pc", "cwd": "/c/claudio"}
}

func TestGetReviewHasBlocksContentAndURL(t *testing.T) {
	e := newReviewEnv(t)
	var made model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &made); c != 201 {
		t.Fatalf("create: %d", c)
	}
	var got model.Review
	if c := e.call(t, "GET", "/api/reviews/"+itoa(made.ID), nil, &got); c != 200 {
		t.Fatalf("get: %d", c)
	}
	if got.Content != specV1 || len(got.Blocks) < 3 || got.Blocks[0].ID != "b0" || got.Blocks[0].Kind != "heading" {
		t.Fatalf("content/blocks: %q %+v", got.Content, got.Blocks)
	}
	if got.URL != "/r/"+itoa(made.ID) || got.Status != "open" || got.Version != 1 {
		t.Fatalf("review: %+v", got)
	}
	if c := e.call(t, "GET", "/api/reviews/9999", nil, nil); c != 404 {
		t.Fatalf("missing: want 404, got %d", c)
	}
	if c := e.call(t, "GET", "/api/reviews/abc", nil, nil); c != 400 {
		t.Fatalf("bad id: want 400, got %d", c)
	}
}

func TestListReviewsFiltersAndOmitsBodies(t *testing.T) {
	e := newReviewEnv(t)
	for _, app := range []string{"claudio", "other"} {
		b := newReviewBody(specV1)
		b["app"] = app
		if c := e.call(t, "POST", "/api/reviews", b, nil); c != 201 {
			t.Fatalf("create %s: %d", app, c)
		}
	}
	var all, onlyOther, none []model.Review
	e.call(t, "GET", "/api/reviews", nil, &all)
	e.call(t, "GET", "/api/reviews?app=other&status=open&limit=5", nil, &onlyOther)
	e.call(t, "GET", "/api/reviews?status=decided", nil, &none)
	if len(all) != 2 || all[0].App != "other" { // newest first
		t.Fatalf("all: %+v", all)
	}
	if all[0].Content != "" || all[0].Blocks != nil || all[0].URL == "" {
		t.Fatalf("list entries carry no bodies: %+v", all[0])
	}
	if len(onlyOther) != 1 || onlyOther[0].App != "other" {
		t.Fatalf("filtered: %+v", onlyOther)
	}
	if none == nil || len(none) != 0 {
		t.Fatalf("empty list must be [], got %#v", none)
	}
	if c := e.call(t, "GET", "/api/reviews?status=bogus", nil, nil); c != 422 {
		t.Fatalf("bad status: want 422, got %d", c)
	}
}

func TestReviewDiffRoute(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1)
	var d struct {
		From  int64 `json:"from"`
		To    int64 `json:"to"`
		Hunks []struct {
			Op    string   `json:"op"`
			Lines []string `json:"lines"`
		} `json:"hunks"`
	}
	if c := e.call(t, "GET", "/api/reviews/"+itoa(v1.ID)+"/diff", nil, &d); c != 404 {
		t.Fatalf("v1 has no previous version: want 404, got %d", c)
	}
	b := newReviewBody(specV1 + "\nA new closing line.\n")
	b["review_id"] = v1.ID
	e.call(t, "POST", "/api/reviews", b, &v2)
	if c := e.call(t, "GET", "/api/reviews/"+itoa(v2.ID)+"/diff", nil, &d); c != 200 {
		t.Fatalf("diff: %d", c)
	}
	if d.From != v1.ID || d.To != v2.ID || len(d.Hunks) == 0 {
		t.Fatalf("diff: %+v", d)
	}
	added := false
	for _, h := range d.Hunks {
		if h.Op == "add" && strings.Contains(strings.Join(h.Lines, "\n"), "A new closing line.") {
			added = true
		}
	}
	if !added {
		t.Fatalf("diff has no added line: %+v", d.Hunks)
	}
}

func TestReviewMutationsNeedJSONContentType(t *testing.T) {
	e := newReviewEnv(t)
	b, _ := json.Marshal(newReviewBody(specV1))
	resp, err := http.Post(e.srv.URL+"/api/reviews", "text/plain", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Fatalf("want 415, got %d", resp.StatusCode)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
```

(add `"strconv"` to that file's imports).

These tests use the create route, so they only pass after Task 4. Run now to confirm the failure mode:

Run: `go test ./internal/api/ -run 'GetReview|ListReviews|ReviewDiff|ReviewMutations' -v`
Expected: FAIL to compile (`undefined: s.mountReviews`).

- [ ] **Step 3: Implement the plumbing and read routes**

Create `internal/api/review_publish.go`:

```go
package api

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"claudio/internal/model"
)

// brief is r without the heavy fields: what events, lists and create answers carry.
func brief(r model.Review) model.Review {
	r.Content, r.Blocks, r.Annotations = "", nil, nil
	return r
}

// publishReview sends a review.* event on the hub (without content, blocks or annotations).
func (s *Server) publishReview(typ string, r model.Review) {
	b := s.withURL(brief(r))
	s.Hub.Publish(model.Event{Type: typ, Review: &b})
}

// notifyReview pushes a published review without holding up the response, as notifyTask does.
func (s *Server) notifyReview(r model.Review, event string) {
	if s.Notifier == nil {
		return
	}
	openCount, err := s.Store.OpenCount()
	if err != nil {
		return
	}
	r = brief(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyReview(ctx, r, event, openCount)
	}()
}

// notifyBadge pushes the new open count (a review was decided, so the icon badge drops).
func (s *Server) notifyBadge() {
	if s.Notifier == nil {
		return
	}
	openCount, err := s.Store.OpenCount()
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyBadge(ctx, openCount)
	}()
}

// defaultTitle names a review whose caller gave no title: its first markdown heading, else the
// file name without extension, else "Untitled document".
func defaultTitle(content, path string) string {
	for _, line := range strings.Split(content, "\n") {
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); strings.HasPrefix(strings.TrimSpace(line), "#") && t != "" {
			return t
		}
	}
	if path != "" {
		base := filepath.Base(path)
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
	return "Untitled document"
}
```

Create `internal/api/reviews.go` (read side now; later tasks append handlers to it):

```go
package api

import (
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/store"
)

// maxReviewBody caps POST /api/reviews: a 1 MiB document plus JSON overhead (spec 7.1).
const maxReviewBody = 2 << 20

func (s *Server) mountReviews(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/reviews", jsonOnly(s.createReview))
	mux.HandleFunc("GET /api/reviews", s.listReviews)
	mux.HandleFunc("GET /api/reviews/{id}", s.getReview)
	mux.HandleFunc("GET /api/reviews/{id}/diff", s.reviewDiff)
	mux.HandleFunc("POST /api/reviews/{id}/annotations", jsonOnly(s.addAnnotation))
	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", jsonOnly(s.patchAnnotation))
	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.deleteAnnotation)
	mux.HandleFunc("POST /api/reviews/{id}/decision", jsonOnly(s.decideReview))
	mux.HandleFunc("DELETE /api/reviews/{id}", s.deleteReview)
}

// jsonOnly rejects a request whose Content-Type is not application/json (spec section 12).
func jsonOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		h(w, r)
	}
}

// readBodyJSON is readJSON with a caller-chosen size cap; an oversized body answers 413.
func readBodyJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	err := decodeJSON(http.MaxBytesReader(w, r.Body, limit), v)
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeErr(w, http.StatusRequestEntityTooLarge, "request body is over "+strconv.FormatInt(limit, 10)+" bytes")
		return false
	}
	writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
	return false
}

// reviewErr maps a store error to a status.
func reviewErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrReviewNotOpen), errors.Is(err, store.ErrReviewLive):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidReview):
		writeErr(w, 422, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		writeErr(w, 400, "bad "+name)
		return 0, false
	}
	return id, true
}

func (s *Server) withURL(r model.Review) model.Review {
	r.URL = s.ReviewBaseURL + "/r/" + strconv.FormatInt(r.ID, 10)
	return r
}

// fullReview is GET /api/reviews/{id}'s answer: the stored review, its rendered blocks and its URL.
func (s *Server) fullReview(id int64) (model.Review, error) {
	r, err := s.Store.GetReview(id)
	if err != nil {
		return model.Review{}, err
	}
	blocks, err := review.Render(r.Content)
	if err != nil {
		return model.Review{}, err
	}
	r.Blocks = make([]model.ReviewBlock, 0, len(blocks))
	for _, b := range blocks {
		r.Blocks = append(r.Blocks, model.ReviewBlock{ID: b.ID, Kind: b.Kind, Level: b.Level,
			LineStart: b.LineStart, LineEnd: b.LineEnd, HTML: b.HTML})
	}
	return s.withURL(r), nil
}

func (s *Server) getReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	rev, err := s.fullReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	writeJSON(w, 200, rev)
}

func (s *Server) listReviews(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", model.ReviewStatusOpen, model.ReviewStatusRevising, model.ReviewStatusDecided,
		model.ReviewStatusSuperseded, model.ReviewStatusDraft:
	default:
		writeErr(w, 422, "unknown status "+strconv.Quote(status))
		return
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, 500)
	}
	app := strings.TrimSpace(q.Get("app"))
	// App is filtered here, so fetch the cap and trim: reviews are few.
	rs, err := s.Store.ListReviews(status, 500)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]model.Review, 0, min(limit, len(rs)))
	for _, rv := range rs {
		if app != "" && rv.App != app {
			continue
		}
		if len(out) == limit {
			break
		}
		out = append(out, s.withURL(brief(rv)))
	}
	writeJSON(w, 200, out)
}

// reviewDiff answers the line diff between a review and its previous version.
func (s *Server) reviewDiff(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	cur, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if cur.PreviousReviewID == nil {
		writeErr(w, 404, "review has no previous version")
		return
	}
	prev, err := s.Store.GetReview(*cur.PreviousReviewID)
	if err != nil {
		reviewErr(w, err)
		return
	}
	hunks := review.Diff(prev.Content, cur.Content)
	if hunks == nil {
		hunks = []review.Hunk{}
	}
	writeJSON(w, 200, map[string]any{"from": prev.ID, "to": cur.ID, "hunks": hunks})
}
```

`decodeJSON` does not exist yet: add to `reviews.go`:

```go
func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
```

(importing `encoding/json` and `io`). The handlers `createReview`, `addAnnotation`, `patchAnnotation`, `deleteAnnotation`, `decideReview`, `deleteReview` are added in Tasks 4, 5 and 7; to keep the build green now, create them as stubs in a **temporary** file `internal/api/review_stubs.go` that each later task deletes the matching stub from:

```go
package api

import "net/http"

func (s *Server) createReview(w http.ResponseWriter, r *http.Request)   { writeErr(w, 501, "todo") }
func (s *Server) addAnnotation(w http.ResponseWriter, r *http.Request)   { writeErr(w, 501, "todo") }
func (s *Server) patchAnnotation(w http.ResponseWriter, r *http.Request) { writeErr(w, 501, "todo") }
func (s *Server) deleteAnnotation(w http.ResponseWriter, r *http.Request) { writeErr(w, 501, "todo") }
func (s *Server) decideReview(w http.ResponseWriter, r *http.Request)    { writeErr(w, 501, "todo") }
func (s *Server) deleteReview(w http.ResponseWriter, r *http.Request)    { writeErr(w, 501, "todo") }
```

- [ ] **Step 4: Build and confirm what passes**

Run: `go build ./... && go test ./internal/api/ -run 'ReviewMutations' -v`
Expected: build OK; `TestReviewMutationsNeedJSONContentType` PASS. The other three tests in this task still fail until Task 4 (they create reviews through the stubbed route); that is expected.

- [ ] **Step 5: Commit**

```bash
git add internal/api internal/model
git commit -m "api: review routes plumbing, list/get/diff, Notifier.NotifyReview"
```

---

### Task 4: `POST /api/reviews` (create, publish v2, events, push)

**Files:**
- Modify: `internal/api/reviews.go` (append `createReview`), `internal/api/review_stubs.go` (delete its `createReview` line)
- Test: `internal/api/reviews_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/api/reviews_test.go`:

```go
func TestCreateReviewV1PublishesEventAndPush(t *testing.T) {
	e := newReviewEnv(t)
	events := e.events()
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	if r.ID == 0 || r.Version != 1 || r.Status != "open" || r.Attention != "buzz" || r.URL != "/r/"+itoa(r.ID) {
		t.Fatalf("review: %+v", r)
	}
	if r.Content != "" || r.Blocks != nil {
		t.Fatalf("create answer carries no bodies: %+v", r)
	}
	push := e.wantPush(t)
	if push.event != model.ReviewEventCreated || push.review.ID != r.ID || push.openCount != 1 {
		t.Fatalf("push: %+v", push)
	}
	if got := eventTypes(events()); got != "review.created" {
		t.Fatalf("events: %s", got)
	}
}

func TestCreateReviewIsIdempotent(t *testing.T) {
	e := newReviewEnv(t)
	var a, b model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &a)
	e.wantPush(t)
	events := e.events()
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &b); c != 200 {
		t.Fatalf("re-post: want 200, got %d", c)
	}
	if b.ID != a.ID {
		t.Fatalf("re-post made a new review: %d vs %d", b.ID, a.ID)
	}
	e.wantNoPush(t)
	if got := eventTypes(events()); got != "" {
		t.Fatalf("no events expected, got %s", got)
	}
}

func TestCreateReviewDifferentContentSamePathPublishesNextVersion(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1)
	e.wantPush(t)
	events := e.events()
	body := newReviewBody(specV1 + "\n## Extra\n\nMore.\n") // no review_id: matched by (app, path)
	body["change_summary"] = "Added an Extra section."
	if c := e.call(t, "POST", "/api/reviews", body, &v2); c != 201 {
		t.Fatalf("v2: %d", c)
	}
	if v2.Version != 2 || v2.PreviousReviewID == nil || *v2.PreviousReviewID != v1.ID {
		t.Fatalf("v2: %+v", v2)
	}
	if !strings.Contains(v2.DiffSummary, "+") || v2.ChangeSummary != "Added an Extra section." {
		t.Fatalf("summaries: %q / %q", v2.DiffSummary, v2.ChangeSummary)
	}
	push := e.wantPush(t)
	if push.event != model.ReviewEventRevised || push.review.ID != v2.ID || push.review.DiffSummary != v2.DiffSummary {
		t.Fatalf("push: %+v", push)
	}
	if got := eventTypes(events()); got != "review.updated,review.created" {
		t.Fatalf("events: %s", got)
	}
	var old model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &old)
	if old.Status != "superseded" || old.NextReviewID == nil || *old.NextReviewID != v2.ID {
		t.Fatalf("v1: %+v", old)
	}
}

func TestCreateReviewWithReviewIDKeepsTask(t *testing.T) {
	e := newReviewEnv(t)
	task, _ := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Write spec", Prompt: "write"})
	body := newReviewBody(specV1)
	body["task_id"] = task.ID
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", body, &v1)
	next := map[string]any{"review_id": v1.ID, "content": specV1 + "\nMore.\n", "change_summary": "More."}
	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 {
		t.Fatalf("v2 by review_id: %d", c)
	}
	if v2.TaskID == nil || *v2.TaskID != task.ID || v2.App != "claudio" || v2.Path != "docs/spec.md" {
		t.Fatalf("v2 should inherit task, app and path: %+v", v2)
	}
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"review_id": v1.ID, "content": "# other\n"}, nil); c != 409 {
		t.Fatalf("publishing on a superseded review: want 409, got %d", c)
	}
}

func TestCreateReviewValidation(t *testing.T) {
	e := newReviewEnv(t)
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"app": "claudio", "content": "  "}, nil); c != 422 {
		t.Fatalf("blank content: want 422, got %d", c)
	}
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"content": "# x"}, nil); c != 422 {
		t.Fatalf("no app: want 422, got %d", c)
	}
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"review_id": 999, "content": "# x"}, nil); c != 404 {
		t.Fatalf("unknown review_id: want 404, got %d", c)
	}
	big := newReviewBody(strings.Repeat("a", 1<<20+1))
	if c := e.call(t, "POST", "/api/reviews", big, nil); c != 422 {
		t.Fatalf("1 MiB + 1 content: want 422, got %d", c)
	}
	huge := newReviewBody(strings.Repeat("a", 3<<20))
	if c := e.call(t, "POST", "/api/reviews", huge, nil); c != 413 {
		t.Fatalf("body over 2 MiB: want 413, got %d", c)
	}
}

func TestCreateReviewDefaultsTitleAndSilentAttentionDoesNotPush(t *testing.T) {
	e := newReviewEnv(t)
	var r model.Review
	body := map[string]any{"app": "claudio", "content": "# The Heading\n\nbody\n", "attention": "silent"}
	if c := e.call(t, "POST", "/api/reviews", body, &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	if r.Title != "The Heading" || r.Attention != "silent" {
		t.Fatalf("review: %+v", r)
	}
	// The server still calls the notifier; the silent rule lives in push.BuildReviewNotification.
	if e.wantPush(t).review.Attention != "silent" {
		t.Fatal("notifier should be told the attention")
	}
}

func TestDefaultTitle(t *testing.T) {
	cases := []struct{ content, path, want string }{
		{"# Hello\n", "", "Hello"},
		{"intro\n\n## Second\n", "", "Second"},
		{"no heading", "docs/my-plan.md", "my-plan"},
		{"no heading", "", "Untitled document"},
		{"#\n\n# Real\n", "", "Real"},
	}
	for _, c := range cases {
		if got := defaultTitle(c.content, c.path); got != c.want {
			t.Errorf("defaultTitle(%q,%q) = %q, want %q", c.content, c.path, got, c.want)
		}
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/api/ -run 'CreateReview|DefaultTitle|GetReview|ListReviews|ReviewDiff' -v`
Expected: FAIL (the stub answers 501).

- [ ] **Step 3: Implement `createReview`**

Delete the `createReview` line from `internal/api/review_stubs.go` and append to `internal/api/reviews.go`:

```go
// createReviewBody is POST /api/reviews (the proxy fills path content, summary and the rest).
type createReviewBody struct {
	ReviewID      *int64 `json:"review_id"`
	SessionID     string `json:"session_id"`
	TaskID        *int64 `json:"task_id"`
	Machine       string `json:"machine"`
	Cwd           string `json:"cwd"`
	App           string `json:"app"`
	Path          string `json:"path"`
	Title         string `json:"title"`
	Summary       string `json:"summary"`
	ChangeSummary string `json:"change_summary"`
	Attention     string `json:"attention"`
	Content       string `json:"content"`
}

// createReview stores v1 of a document, or publishes the next version of one (spec sections 4, 6, 8).
// With review_id it supersedes that review. Without it, a live review of the same (app, path) is
// superseded when the content differs, and returned as is when it matches (the agent re-posted).
// A real create sends review.created, review.updated for the superseded version, and the push.
func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
	var body createReviewBody
	if !readBodyJSON(w, r, &body, maxReviewBody) {
		return
	}
	req := model.CreateReviewRequest{
		PreviousReviewID: body.ReviewID, SessionID: body.SessionID, TaskID: body.TaskID,
		Machine: body.Machine, Cwd: body.Cwd, App: body.App, Path: body.Path, Title: body.Title,
		Summary: body.Summary, ChangeSummary: body.ChangeSummary, Attention: body.Attention, Content: body.Content,
	}
	var prev *model.Review
	if body.ReviewID != nil {
		p, err := s.Store.GetReview(*body.ReviewID)
		if err != nil {
			reviewErr(w, err)
			return
		}
		prev = &p
	} else if live, err := s.Store.FindLiveReview(strings.TrimSpace(body.App), strings.TrimSpace(body.Path)); err != nil {
		writeErr(w, 500, err.Error())
		return
	} else if live != nil {
		p, err := s.Store.GetReview(live.ID)
		if err != nil {
			reviewErr(w, err)
			return
		}
		if p.Content == body.Content {
			writeJSON(w, 200, s.withURL(brief(p)))
			return
		}
		prev = &p
		req.PreviousReviewID = &p.ID
	}
	if strings.TrimSpace(req.Title) == "" && prev == nil {
		req.Title = defaultTitle(body.Content, body.Path)
	}
	if prev != nil {
		req.DiffSummary = review.Summarize(prev.Content, body.Content).String()
	}
	rev, created, err := s.Store.CreateReview(req)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if !created {
		writeJSON(w, 200, s.withURL(brief(rev)))
		return
	}
	if prev != nil {
		if old, err := s.Store.GetReview(prev.ID); err == nil {
			s.publishReview("review.updated", old)
		}
	}
	s.publishReview("review.created", rev)
	event := model.ReviewEventCreated
	if rev.Version > 1 {
		event = model.ReviewEventRevised
	}
	s.notifyReview(rev, event)
	writeJSON(w, 201, s.withURL(brief(rev)))
}
```

Note `p.Content == body.Content` compares stored markdown with the posted markdown byte for byte; `CreateReview` hashes the same bytes, so the two agree.

- [ ] **Step 4: Run to see them pass**

Run: `go test ./internal/api/ -run 'CreateReview|DefaultTitle|GetReview|ListReviews|ReviewDiff|ReviewMutations' -v`
Expected: PASS (this also turns the Task 3 read tests green).

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "api: POST /api/reviews creates v1 or publishes vN+1 with events and push"
```

---

### Task 5: annotation routes and `DELETE /api/reviews/{id}`

**Files:**
- Modify: `internal/api/reviews.go` (append handlers), `internal/api/review_stubs.go` (delete 4 stubs)
- Test: `internal/api/reviews_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/api/reviews_test.go`:

```go
func commentBody() map[string]any {
	return map[string]any{"kind": "comment", "start_block": "b2", "end_block": "b2", "start_offset": 0, "end_offset": 5,
		"quote": "Intro", "prefix": "", "suffix": " paragraph.", "line_start": 3, "line_end": 3,
		"body": "Say more.", "source": "ios"}
}

func TestAnnotationRoutes(t *testing.T) {
	e := newReviewEnv(t)
	var r model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &r)
	base := "/api/reviews/" + itoa(r.ID) + "/annotations"
	events := e.events()

	var a model.ReviewAnnotation
	if c := e.call(t, "POST", base, commentBody(), &a); c != 201 {
		t.Fatalf("add: %d", c)
	}
	if a.ID == 0 || a.ReviewID != r.ID || a.Quote != "Intro" || a.Source != "ios" {
		t.Fatalf("annotation: %+v", a)
	}
	var patched model.ReviewAnnotation
	if c := e.call(t, "PATCH", base+"/"+itoa(a.ID), map[string]string{"body": "Say much more."}, &patched); c != 200 || patched.Body != "Say much more." {
		t.Fatalf("patch: %d %+v", c, patched)
	}
	bad := commentBody()
	bad["kind"] = "bogus"
	if c := e.call(t, "POST", base, bad, nil); c != 422 {
		t.Fatalf("invalid annotation: want 422, got %d", c)
	}
	if c := e.call(t, "DELETE", base+"/"+itoa(a.ID), nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if c := e.call(t, "DELETE", base+"/"+itoa(a.ID), nil, nil); c != 404 {
		t.Fatalf("delete twice: want 404, got %d", c)
	}
	if got := eventTypes(events()); got != "review.annotation.created,review.annotation.updated,review.annotation.deleted" {
		t.Fatalf("events: %s", got)
	}
}

func TestAnnotationOfAnotherReviewIs404(t *testing.T) {
	e := newReviewEnv(t)
	var a, b model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &a)
	other := newReviewBody(specV1)
	other["path"] = "docs/other.md"
	e.call(t, "POST", "/api/reviews", other, &b)
	var ann model.ReviewAnnotation
	e.call(t, "POST", "/api/reviews/"+itoa(a.ID)+"/annotations", commentBody(), &ann)
	wrong := "/api/reviews/" + itoa(b.ID) + "/annotations/" + itoa(ann.ID)
	if c := e.call(t, "PATCH", wrong, map[string]string{"body": "x"}, nil); c != 404 {
		t.Fatalf("patch via wrong review: want 404, got %d", c)
	}
	if c := e.call(t, "DELETE", wrong, nil, nil); c != 404 {
		t.Fatalf("delete via wrong review: want 404, got %d", c)
	}
}

func TestAnnotationsLockedOnceNotOpen(t *testing.T) {
	e := newReviewEnv(t)
	var r model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &r)
	var ann model.ReviewAnnotation
	base := "/api/reviews/" + itoa(r.ID) + "/annotations"
	e.call(t, "POST", base, commentBody(), &ann)
	next := map[string]any{"review_id": r.ID, "content": specV1 + "\nmore\n"}
	e.call(t, "POST", "/api/reviews", next, nil) // r is superseded
	if c := e.call(t, "POST", base, commentBody(), nil); c != 409 {
		t.Fatalf("add on superseded: want 409, got %d", c)
	}
	if c := e.call(t, "PATCH", base+"/"+itoa(ann.ID), map[string]string{"body": "late"}, nil); c != 409 {
		t.Fatalf("patch on superseded: want 409, got %d", c)
	}
	if c := e.call(t, "DELETE", base+"/"+itoa(ann.ID), nil, nil); c != 409 {
		t.Fatalf("delete on superseded: want 409, got %d", c)
	}
}

func TestDeleteReviewRoute(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1)
	e.call(t, "POST", "/api/reviews", map[string]any{"review_id": v1.ID, "content": specV1 + "\nmore\n"}, &v2)
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(v2.ID), nil, nil); c != 409 {
		t.Fatalf("delete open: want 409, got %d", c)
	}
	events := e.events()
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(v1.ID), nil, nil); c != 204 {
		t.Fatalf("delete superseded: want 204, got %d", c)
	}
	if got := eventTypes(events()); got != "review.deleted" {
		t.Fatalf("events: %s", got)
	}
	if c := e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, nil); c != 404 {
		t.Fatalf("deleted review: want 404, got %d", c)
	}
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(v1.ID), nil, nil); c != 404 {
		t.Fatalf("delete again: want 404, got %d", c)
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/api/ -run 'Annotation|DeleteReviewRoute' -v`
Expected: FAIL (stubs answer 501).

- [ ] **Step 3: Implement**

Delete the four matching stub lines (`addAnnotation`, `patchAnnotation`, `deleteAnnotation`, `deleteReview`) from `review_stubs.go` and append to `internal/api/reviews.go`:

```go
func (s *Server) addAnnotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in model.AnnotationInput
	if !readJSON(w, r, &in) {
		return
	}
	a, err := s.Store.AddAnnotation(id, in)
	if err != nil {
		reviewErr(w, err)
		return
	}
	s.Hub.Publish(model.Event{Type: "review.annotation.created", ReviewAnnotation: &a})
	writeJSON(w, 201, a)
}

// annotationOf finds annotation aid among the annotations of review id; 404 when it belongs
// to another review (or none), so a URL cannot reach across reviews.
func (s *Server) annotationOf(w http.ResponseWriter, r *http.Request) (int64, model.ReviewAnnotation, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, model.ReviewAnnotation{}, false
	}
	aid, ok := pathID(w, r, "aid")
	if !ok {
		return 0, model.ReviewAnnotation{}, false
	}
	list, err := s.Store.ListAnnotations(id)
	if err != nil {
		reviewErr(w, err)
		return 0, model.ReviewAnnotation{}, false
	}
	for _, a := range list {
		if a.ID == aid {
			return id, a, true
		}
	}
	writeErr(w, 404, "annotation not found")
	return 0, model.ReviewAnnotation{}, false
}

func (s *Server) patchAnnotation(w http.ResponseWriter, r *http.Request) {
	_, found, ok := s.annotationOf(w, r)
	if !ok {
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	a, err := s.Store.UpdateAnnotation(found.ID, body.Body)
	if err != nil {
		reviewErr(w, err)
		return
	}
	s.Hub.Publish(model.Event{Type: "review.annotation.updated", ReviewAnnotation: &a})
	writeJSON(w, 200, a)
}

func (s *Server) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	_, found, ok := s.annotationOf(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteAnnotation(found.ID); err != nil {
		reviewErr(w, err)
		return
	}
	s.Hub.Publish(model.Event{Type: "review.annotation.deleted", ReviewAnnotation: &found})
	w.WriteHeader(204)
}

// deleteReview removes a decided or superseded review (409 while open or revising).
func (s *Server) deleteReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	rev, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if err := s.Store.DeleteReview(id); err != nil {
		reviewErr(w, err)
		return
	}
	s.publishReview("review.deleted", rev)
	w.WriteHeader(204)
}
```

- [ ] **Step 4: Run to see them pass**

Run: `go test ./internal/api/ -run 'Annotation|DeleteReviewRoute|CreateReview' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "api: review annotation routes, review deletion, review.annotation.* and review.deleted events"
```

---

### Task 6: the revision prompt (P5)

**Files:**
- Create: `internal/api/review_prompt.go`
- Test: `internal/api/review_decide_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/api/review_decide_test.go`:

```go
package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

func frozenReview() model.Review {
	return model.Review{
		ID: 12, Version: 1, App: "claudio", Path: "docs/superpowers/specs/foo-design.md", Title: "Foo design",
		Note: "Please tighten section 2.",
		Annotations: []model.ReviewAnnotation{
			{Kind: "deletion", StartBlock: "b3", EndBlock: "b3", Quote: "remove this sentence", LineStart: 9, LineEnd: 9, Body: "redundant"},
			{Kind: "comment", StartBlock: "b1", EndBlock: "b1", Quote: "Intro paragraph", LineStart: 3, LineEnd: 3, Body: "Say more."},
		},
	}
}

func TestRevisionPromptForFileReview(t *testing.T) {
	r := frozenReview()
	p := revisionPrompt(r)
	for _, want := range []string{
		"review #12", "version 1", "docs/superpowers/specs/foo-design.md",
		"review_id: 12", `path: "docs/superpowers/specs/foo-design.md"`, "change_summary", "complete_task",
		"do not merge", "do not push",
		"Please tighten section 2.", "Intro paragraph", "Say more.", "remove this sentence",
	} {
		if !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("prompt misses %q\n%s", want, p)
		}
	}
	if strings.Contains(p, "Original document") {
		t.Errorf("a file review must not embed the document:\n%s", p)
	}
	// Feedback is in document order: the comment on line 3 comes before the deletion on line 9.
	if strings.Index(p, "Intro paragraph") > strings.Index(p, "remove this sentence") {
		t.Errorf("feedback is not in document order:\n%s", p)
	}
}

func TestRevisionPromptForContentOnlyReviewEmbedsTheDocument(t *testing.T) {
	r := frozenReview()
	r.Path = ""
	r.Content = "# Doc\n\n```go\nfmt.Println()\n```\n"
	p := revisionPrompt(r)
	if !strings.Contains(p, "Original document") || !strings.Contains(p, "fmt.Println()") {
		t.Fatalf("content review must embed the document:\n%s", p)
	}
	if !strings.Contains(p, "content:") || strings.Contains(p, "path:") {
		t.Fatalf("content review asks for create_review with content, not path:\n%s", p)
	}
	// The document holds a ``` fence, so the wrapper fence must be longer.
	if !strings.Contains(p, "````markdown") {
		t.Fatalf("wrapper fence must be longer than any fence inside:\n%s", p)
	}
}

func TestFenceFor(t *testing.T) {
	cases := map[string]string{"plain": "```", "has ``` inside": "````", "a ````` b": "``````"}
	for in, want := range cases {
		if got := fenceFor(in); got != want {
			t.Errorf("fenceFor(%q) = %q, want %q", in, got, want)
		}
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/api/ -run 'RevisionPrompt|FenceFor' -v`
Expected: FAIL to compile, `undefined: revisionPrompt`.

- [ ] **Step 3: Implement**

Create `internal/api/review_prompt.go`:

```go
package api

import (
	"fmt"
	"strings"

	"claudio/internal/model"
	"claudio/internal/review"
)

// toFeedbackAnnotations converts stored annotations to what review.Feedback takes.
func toFeedbackAnnotations(in []model.ReviewAnnotation) []review.Annotation {
	out := make([]review.Annotation, 0, len(in))
	for _, a := range in {
		out = append(out, review.Annotation{Kind: a.Kind, StartBlock: a.StartBlock, EndBlock: a.EndBlock,
			StartOffset: a.StartOffset, EndOffset: a.EndOffset, Quote: a.Quote, Body: a.Body,
			LineStart: a.LineStart, LineEnd: a.LineEnd})
	}
	return out
}

// feedbackFor is the markdown handed to agents and stored as a task's approval_note: the
// general note, then every annotation in document order (review.Feedback).
func feedbackFor(r model.Review, decision, note string) string {
	return review.Feedback(review.FeedbackInput{
		Path: r.Path, Version: r.Version, Decision: decision, Note: note,
		Annotations: toFeedbackAnnotations(r.Annotations),
	})
}

// fenceFor returns a backtick fence longer than any run of backticks in s, so s can be wrapped
// in it without ending the block early.
func fenceFor(s string) string {
	longest, run := 2, 0
	for _, c := range s {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", longest+1)
}

// revisionPrompt is the self-contained prompt of the revision task queued by "Send feedback"
// (spec section 6). r is the frozen review: status revising, annotations included. The agent
// revises the file, commits, publishes the next version with create_review and finishes.
func revisionPrompt(r model.Review) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are revising a document after the reviewer's feedback on review #%d (version %d), \"%s\", in the app %s.\n\n",
		r.ID, r.Version, r.Title, r.App)
	if r.Path != "" {
		fmt.Fprintf(&b, "The document is the file `%s` in this checkout.\n\n", r.Path)
	} else {
		b.WriteString("This review has no file: the original markdown is embedded at the end of this prompt.\n\n")
	}
	b.WriteString("What to do:\n\n")
	b.WriteString("1. Revise the document so that it addresses every item of feedback below and the general note.\n")
	if r.Path != "" {
		fmt.Fprintf(&b, "2. Commit the revised file on this worktree branch; do not merge and do not push.\n")
		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, path: %q, a summary of the document and a concise change_summary of what you changed.\n", r.ID, r.Path)
	} else {
		b.WriteString("2. Do not touch any file.\n")
		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, content: <the full revised markdown>, a summary of the document and a concise change_summary of what you changed.\n", r.ID)
	}
	b.WriteString("4. Call `complete_task`. Do not wait for the reviewer to approve: the next version arrives as a new push notification.\n\n")
	b.WriteString("## Reviewer feedback\n\n")
	b.WriteString(feedbackFor(r, model.ReviewDecisionChangesRequested, r.Note))
	b.WriteString("\n")
	if r.Path == "" {
		fence := fenceFor(r.Content)
		fmt.Fprintf(&b, "\n## Original document\n\n%smarkdown\n%s\n%s\n", fence, strings.TrimRight(r.Content, "\n"), fence)
	}
	return b.String()
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/api/ -run 'RevisionPrompt|FenceFor' -v`
Expected: PASS. If `TestRevisionPromptForFileReview` fails on the document-order assertion, read `review.Feedback` in `internal/review/feedback.go` (P2 sorts by `LineStart`); the test is the contract.

- [ ] **Step 5: Commit**

```bash
git add internal/api/review_prompt.go internal/api/review_decide_test.go
git commit -m "api: revision task prompt with formatted feedback and fence-safe embedded document"
```

---

### Task 7: `POST /api/reviews/{id}/decision` (P5)

**Files:**
- Create: `internal/api/review_decide.go`
- Modify: `internal/api/review_stubs.go` (delete it: no stubs remain)
- Test: `internal/api/review_decide_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/api/review_decide_test.go` (add imports `"claudio/internal/store"`, `"errors"` if needed):

```go
// openReview posts a review linked to a fresh draft task and returns both.
func openReview(t *testing.T, e *reviewEnv, project *int64) (model.Review, model.Task) {
	t.Helper()
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Write the spec", Prompt: "write", ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	body := newReviewBody(specV1)
	body["task_id"] = task.ID
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", body, &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	e.wantPush(t)
	return r, task
}

func decisionPath(r model.Review) string { return "/api/reviews/" + itoa(r.ID) + "/decision" }

func annotate(t *testing.T, e *reviewEnv, r model.Review) model.ReviewAnnotation {
	t.Helper()
	var a model.ReviewAnnotation
	if c := e.call(t, "POST", "/api/reviews/"+itoa(r.ID)+"/annotations", commentBody(), &a); c != 201 {
		t.Fatalf("annotate: %d", c)
	}
	return a
}

func TestApproveMarksTaskApprovedAndQueuesDraft(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	if task.Status != model.TaskStatusDraft {
		t.Fatalf("setup: task should be draft, is %s", task.Status)
	}
	events := e.events()
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, &got)
	if c != 200 || got.Status != "decided" || got.Decision != "approved" || got.DecidedSource != "ios" {
		t.Fatalf("approve: %d %+v", c, got)
	}
	after, _ := e.st.GetTask(task.ID)
	if after.ApprovalStatus != model.TaskApprovalApproved || after.ApprovedAt == nil || after.Status != model.TaskStatusQueued {
		t.Fatalf("task: %+v", after)
	}
	if got := eventTypes(events()); got != "review.updated,task.updated" {
		t.Fatalf("events: %s", got)
	}
	select {
	case n := <-e.n.badges:
		if n != 0 {
			t.Fatalf("badge after deciding the only open review: %d", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no badge push after the decision")
	}
}

func TestApproveWithAnnotationsIsApprovedWithNoteAndStoresFeedback(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	annotate(t, e, r)
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "note": "Looks good overall.", "source": "web"}, &got)
	if c != 200 || got.Decision != "approved_with_note" {
		t.Fatalf("D7: %d %+v", c, got)
	}
	after, _ := e.st.GetTask(task.ID)
	for _, want := range []string{"Looks good overall.", "Intro", "Say more."} {
		if !strings.Contains(after.ApprovalNote, want) {
			t.Errorf("approval_note misses %q: %q", want, after.ApprovalNote)
		}
	}
}

func TestApproveWithNoteNeedsFeedback(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved_with_note", "source": "web"}, nil); c != 422 {
		t.Fatalf("want 422, got %d", c)
	}
}

func TestRejectMarksTaskRejectedAndSpawnsNothing(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	before, _ := e.st.ListTasks()
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "note": "Wrong direction.", "source": "web"}, &got)
	if c != 200 || got.Status != "decided" || got.Decision != "rejected" || got.RevisionTaskID != nil {
		t.Fatalf("reject: %d %+v", c, got)
	}
	after, _ := e.st.GetTask(task.ID)
	if after.ApprovalStatus != model.TaskApprovalRejected || after.ApprovalNote != "Wrong direction." {
		t.Fatalf("task: %+v", after)
	}
	now, _ := e.st.ListTasks()
	if len(now) != len(before) {
		t.Fatalf("reject must not create tasks: %d -> %d", len(before), len(now))
	}
}

func TestSendFeedbackQueuesRevisionTask(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	annotate(t, e, r)
	events := e.events()
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "note": "Tighten it.", "source": "ios"}, &got)
	if c != 200 || got.Status != "revising" || got.Decision != "changes_requested" || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %d %+v", c, got)
	}
	rev, err := e.st.GetTask(*got.RevisionTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Status != model.TaskStatusQueued || rev.Kind != model.TaskKindTask || rev.App != "claudio" ||
		rev.Title != "Revise Spec (v2)" {
		t.Fatalf("revision task: %+v", rev)
	}
	for _, want := range []string{"review_id: " + itoa(r.ID), "docs/spec.md", "Tighten it.", "Say more.", "Intro"} {
		if !strings.Contains(rev.Prompt, want) {
			t.Errorf("revision prompt misses %q:\n%s", want, rev.Prompt)
		}
	}
	if orig, _ := e.st.GetTask(task.ID); orig.ApprovalStatus != model.TaskApprovalPending {
		t.Fatalf("feedback leaves the originating task pending, got %q", orig.ApprovalStatus)
	}
	if got := eventTypes(events()); got != "review.updated,task.created" {
		t.Fatalf("events: %s", got)
	}
	// Annotations are frozen once feedback is sent.
	if c := e.call(t, "POST", "/api/reviews/"+itoa(r.ID)+"/annotations", commentBody(), nil); c != 409 {
		t.Fatalf("annotate while revising: want 409, got %d", c)
	}
}

func TestSendFeedbackNeedsNoteOrAnnotation(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "source": "web"}, nil); c != 422 {
		t.Fatalf("want 422, got %d", c)
	}
	var still model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(r.ID), nil, &still)
	if still.Status != "open" {
		t.Fatalf("a refused decision leaves the review open, got %s", still.Status)
	}
}

func TestRevisionTaskInheritsLiveProjectButNotDoneOne(t *testing.T) {
	e := newReviewEnv(t)
	live, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Live project"})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := openReview(t, e, &live.ID)
	var got model.Review
	e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "note": "Fix.", "source": "web"}, &got)
	rev, _ := e.st.GetTask(*got.RevisionTaskID)
	if rev.ProjectID == nil || *rev.ProjectID != live.ID {
		t.Fatalf("revision task should join the project: %+v", rev)
	}
}

func TestDecisionIsFirstWins(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "web"}, nil)
	var stored model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, &stored)
	if c != 409 || stored.ID != r.ID || stored.Decision != "approved" || stored.Status != "decided" {
		t.Fatalf("second decision: %d %+v", c, stored)
	}
	if c := e.call(t, "POST", decisionPath(model.Review{ID: 9999}), map[string]string{"decision": "approved", "source": "web"}, nil); c != 404 {
		t.Fatalf("unknown review: want 404, got %d", c)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "maybe", "source": "web"}, nil); c != 409 {
		t.Fatalf("a decided review answers 409 before validating: got %d", c)
	}
}

func TestDecisionRejectsBadInput(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "maybe", "source": "web"}, nil); c != 422 {
		t.Fatalf("unknown decision: want 422, got %d", c)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "tv"}, nil); c != 422 {
		t.Fatalf("unknown source: want 422, got %d", c)
	}
}
```

Notes for the implementer: `e.st.ListTasks()` — read `internal/store/tasks.go` for the real list method name/signature (it may take a filter) and adapt only that call. `TestRevisionTaskInheritsLiveProjectButNotDoneOne` covers the live-project half; add a second sub-check for the done-project half only if `Store` offers a cheap way to make a project `done` (see `internal/store/projects.go`); otherwise cover it by unit-testing `revisionProject` (Step 3) with a stub-free store set-up using the project helpers in `internal/store/projects_test.go`.

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/api/ -run 'Approve|Reject|SendFeedback|RevisionTask|DecisionIs|DecisionRejects' -v`
Expected: FAIL (the stub answers 501).

- [ ] **Step 3: Implement**

Delete `internal/api/review_stubs.go`. Create `internal/api/review_decide.go`:

```go
package api

import (
	"fmt"
	"net/http"
	"strings"

	"claudio/internal/model"
)

// revisionProject returns the project a revision task should join: the originating task's
// project, unless it is done (spec section 6 step 3) or cannot be read. nil means none.
// It is called before DecideReview: the callback given to DecideReview runs inside the store
// transaction and must not read the store.
func (s *Server) revisionProject(r model.Review) *int64 {
	if r.TaskID == nil {
		return nil
	}
	task, err := s.Store.GetTask(*r.TaskID)
	if err != nil || task.ProjectID == nil {
		return nil
	}
	p, err := s.Store.GetProject(*task.ProjectID)
	if err != nil || p.Status == model.ProjectStatusDone {
		return nil
	}
	id := p.ID
	return &id
}

// decideReview records the user's decision (spec section 6). First decision wins: a review that
// is no longer open answers 409 with the stored review.
//
//	approved / approved_with_note -> review decided, linked task approval_status=approved
//	                                  (+ approval_note = note and annotations; draft task -> queued)
//	rejected                      -> review decided, linked task approval_status=rejected
//	changes_requested             -> review revising, a queued revision task is created atomically
//
// Events: review.updated, then task.updated for the linked task (approve/reject) or task.created
// for the revision task. The icon badge is refreshed because one open review is gone.
func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var d model.ReviewDecision
	if !readJSON(w, r, &d) {
		return
	}
	d.Note = strings.TrimSpace(d.Note)
	before, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	// Approving stores the note plus the annotations on the task; rejecting stores the note only.
	if d.Decision == model.ReviewDecisionApproved || d.Decision == model.ReviewDecisionApprovedWithNote {
		if d.Note != "" || len(before.Annotations) > 0 {
			d.ApprovalNote = feedbackFor(before, d.Decision, d.Note)
		}
	}
	project := s.revisionProject(before)
	revision := func(frozen model.Review) (model.CreateTaskRequest, error) {
		return model.CreateTaskRequest{
			App:       frozen.App,
			Title:     fmt.Sprintf("Revise %s (v%d)", frozen.Title, frozen.Version+1),
			Prompt:    revisionPrompt(frozen),
			ProjectID: project,
			Kind:      model.TaskKindTask,
		}, nil
	}
	decided, err := s.Store.DecideReview(id, d, revision)
	if err != nil {
		if decided.ID != 0 { // ErrReviewNotOpen: the stored review travels with the 409
			writeJSON(w, http.StatusConflict, s.withURL(brief(decided)))
			return
		}
		reviewErr(w, err)
		return
	}
	s.publishReview("review.updated", decided)
	switch {
	case decided.Status == model.ReviewStatusRevising && decided.RevisionTaskID != nil:
		if t, err := s.Store.GetTask(*decided.RevisionTaskID); err == nil {
			s.Hub.Publish(model.Event{Type: "task.created", Task: &t})
		}
	case decided.TaskID != nil:
		if t, err := s.Store.GetTask(*decided.TaskID); err == nil {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &t})
		}
	}
	s.notifyBadge()
	writeJSON(w, 200, s.withURL(brief(decided)))
}
```

A decided review whose store call failed with `ErrInvalidReview` returns `model.Review{}` (ID 0), so it goes through `reviewErr` and answers 422; `ErrReviewNotOpen` returns the stored review (ID != 0) and answers 409. `GetProject` is the existing `Store.GetProject` used in `internal/push/apns.go`.

- [ ] **Step 4: Run to see them pass**

Run: `go test ./internal/api/ -run 'Approve|Reject|SendFeedback|RevisionTask|DecisionIs|DecisionRejects|RevisionPrompt' -v && go build ./...`
Expected: PASS; build OK with `review_stubs.go` gone.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "api: POST /api/reviews/{id}/decision wires approve, reject and feedback into the task system"
```

---

### Task 8: the full loop, feedback to v2 to approve

**Files:**
- Test: `internal/api/review_decide_test.go`

- [ ] **Step 1: Write the loop test**

Append to `internal/api/review_decide_test.go`:

```go
// TestFeedbackRevisionV2ApproveLoop is the spec's closed loop: create v1 for task T, annotate,
// send feedback (queued revision task R), R's agent publishes v2 with review_id (v1 superseded,
// re-notified with a diff summary), the user approves v2, and the ORIGINAL task T is approved.
func TestFeedbackRevisionV2ApproveLoop(t *testing.T) {
	e := newReviewEnv(t)
	v1, orig := openReview(t, e, nil)
	annotate(t, e, v1)

	// 1. Send feedback.
	var revising model.Review
	if c := e.call(t, "POST", decisionPath(v1), map[string]string{"decision": "changes_requested", "note": "Add a rollout section.", "source": "ios"}, &revising); c != 200 {
		t.Fatalf("feedback: %d", c)
	}
	rev, _ := e.st.GetTask(*revising.RevisionTaskID)
	if rev.Status != model.TaskStatusQueued || !strings.Contains(rev.Prompt, "Add a rollout section.") {
		t.Fatalf("revision task: %+v", rev)
	}

	// 2. The revision agent publishes v2 through create_review(review_id=...).
	var v2 model.Review
	next := map[string]any{"review_id": v1.ID, "content": specV1 + "\n## Rollout\n\nShip it behind a flag.\n",
		"summary": "Spec with rollout.", "change_summary": "Added the Rollout section.", "task_id": rev.ID}
	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 {
		t.Fatalf("v2: %d", c)
	}
	if v2.Version != 2 || v2.TaskID == nil || *v2.TaskID != orig.ID {
		t.Fatalf("v2 keeps the ORIGINATING task link (not the revision task's): %+v", v2)
	}
	push := e.wantPush(t)
	if push.event != model.ReviewEventRevised || push.review.ID != v2.ID || push.review.ChangeSummary != "Added the Rollout section." ||
		!strings.Contains(push.review.DiffSummary, "+") {
		t.Fatalf("revised push: %+v", push)
	}
	var old model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &old)
	if old.Status != "superseded" || old.NextReviewID == nil || *old.NextReviewID != v2.ID {
		t.Fatalf("v1 after v2: %+v", old)
	}

	// 3. Approve v2: the originating task is approved.
	var done model.Review
	if c := e.call(t, "POST", decisionPath(v2), map[string]string{"decision": "approved", "source": "ios"}, &done); c != 200 || done.Decision != "approved" {
		t.Fatalf("approve v2: %d %+v", c, done)
	}
	after, _ := e.st.GetTask(orig.ID)
	if after.ApprovalStatus != model.TaskApprovalApproved || after.ApprovedAt == nil {
		t.Fatalf("original task after v2 approval: %+v", after)
	}
	// 4. v1 can no longer be decided (first-decision-wins applies to superseded reviews too).
	if c := e.call(t, "POST", decisionPath(v1), map[string]string{"decision": "approved", "source": "web"}, nil); c != 409 {
		t.Fatalf("deciding the superseded v1: want 409, got %d", c)
	}
}
```

`openReview` already drains the v1 push with `wantPush`, so the first `wantPush` in the test sees the v2 push.

- [ ] **Step 2: Run it**

Run: `go test ./internal/api/ -run TestFeedbackRevisionV2ApproveLoop -v`
Expected: PASS (all behavior exists after Tasks 4 and 7). If step 3 reports the task link is the revision task instead of the original, the proxy-side `task_id` (CLAUDIO_TASK_ID = revision task) is overriding: in `createReview`, when `body.ReviewID != nil` set `req.TaskID = nil` so the store inherits the previous version's `task_id` (P1 `CreateReview` does `if req.TaskID == nil { req.TaskID = p.TaskID }`), then re-run. Keep that behavior: a revision must always approve the **original** task (spec section 6 "preserves link to the originating task").

- [ ] **Step 3: Make the original-task rule explicit in `createReview`**

Even if the test passed, pin the rule so it cannot regress: in `internal/api/reviews.go` `createReview`, right after building `req`, add:

```go
	if body.ReviewID != nil {
		// A revision agent runs inside the revision task, and the proxy sends that task's id.
		// The next version must keep the ORIGINATING task so approving it approves that task.
		req.TaskID = nil
	}
```

Run: `go test ./internal/api/ -run 'TestFeedbackRevisionV2ApproveLoop|CreateReviewWithReviewIDKeepsTask' -v`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/api
git commit -m "api: end-to-end feedback, revision, v2 and approve loop; revisions keep the originating task"
```

---

### Task 9: server wiring, prune loop, e2e doc, full verification

**Files:**
- Modify: `cmd/claudio-server/main.go`
- Test: `cmd/claudio-server/main_test.go`
- Modify: `docs/e2e.md`

- [ ] **Step 1: Write the failing test for the prune loop**

`internal/store` already tests `PruneReviews`; the loop in `main` only schedules it. Put the loop in a small testable function. Append to `cmd/claudio-server/main_test.go`:

```go
func TestPruneLoopRunsImmediatelyAndStops(t *testing.T) {
	calls := make(chan struct{}, 4)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		pruneEvery(time.Hour, stop, func() (int, error) { calls <- struct{}{}; return 0, nil })
		close(done)
	}()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("prune did not run at start")
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loop did not stop")
	}
}
```

(add `"time"` to the test imports if missing).

Run: `go test ./cmd/claudio-server/ -run PruneLoop -v`
Expected: FAIL to compile, `undefined: pruneEvery`.

- [ ] **Step 2: Implement**

In `cmd/claudio-server/main.go`, add:

```go
// pruneEvery runs prune now and then every interval until stop is closed, logging what it removed.
func pruneEvery(interval time.Duration, stop <-chan struct{}, prune func() (int, error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if n, err := prune(); err != nil {
			log.Printf("prune reviews: %v", err)
		} else if n > 0 {
			log.Printf("pruned %d old reviews", n)
		}
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}
```

and in `main`, where `srv` is built, set `ReviewBaseURL: strings.TrimRight(os.Getenv("CLAUDIO_PUBLIC_URL"), "/")` in the `api.Server` literal, and just before `log.Fatal(http.ListenAndServe(...))`:

```go
	go pruneEvery(24*time.Hour, nil, st.PruneReviews)
```

(a nil `stop` channel blocks forever in the `select`, which is what the process wants).

- [ ] **Step 3: Document the manual check**

Append to `docs/e2e.md`:

````markdown
## Async review API (P3 + P5)

Needs `claudio-server` running. Replace the URL with the server's.

```bash
S=http://127.0.0.1:4610
# 1. publish v1
curl -s -X POST $S/api/reviews -H 'Content-Type: application/json' \
  -d '{"app":"claudio","path":"docs/x.md","title":"X","summary":"s","content":"# X\n\nHello.\n"}'
# 2. annotate block b1
curl -s -X POST $S/api/reviews/1/annotations -H 'Content-Type: application/json' \
  -d '{"kind":"comment","start_block":"b1","end_block":"b1","start_offset":0,"end_offset":5,"quote":"Hello","line_start":3,"line_end":3,"body":"More.","source":"web"}'
# 3. send feedback: a queued revision task appears in GET /api/tasks
curl -s -X POST $S/api/reviews/1/decision -H 'Content-Type: application/json' \
  -d '{"decision":"changes_requested","note":"Please expand.","source":"web"}'
# 4. publish v2 (what the revision agent does): v1 becomes superseded, the phone gets "Revised (v2)"
curl -s -X POST $S/api/reviews -H 'Content-Type: application/json' \
  -d '{"review_id":1,"content":"# X\n\nHello, world.\n","change_summary":"Expanded."}'
```

Expect: 201 on steps 1 and 4, a `review_revised` push on the phone after step 4 (tap it: the deep link is the iOS plan's job), `GET /api/reviews/1` is `superseded`, and approving review 2 with `{"decision":"approved","source":"web"}` sets `approval_status` to `approved` on the originating task.
````

- [ ] **Step 4: Full verification**

Run:

```bash
gofmt -l . ; go vet ./... && go test ./... 2>&1 | tail -30
```

Expected: `gofmt -l` prints nothing, `go vet` clean, every package `ok`. Run the P3 and P5 acceptance subsets explicitly and confirm they pass:

```bash
go test ./internal/api/... ./internal/push/... ./internal/store/... -run 'Review|Annotation|Approve|Reject|Feedback|Decision|Prompt' -count=1 -v 2>&1 | tail -40
```

- [ ] **Step 5: Commit**

```bash
git add cmd/claudio-server docs/e2e.md
git commit -m "server: CLAUDIO_PUBLIC_URL for review links, daily review prune loop, e2e doc"
```

---

## Self-review (against the spec)

**Spec coverage**

| Requirement | Task |
|---|---|
| Section 8 routes: `POST/GET /api/reviews`, `GET /{id}`, `GET /{id}/diff`, annotation `POST/PATCH/DELETE`, `POST /decision`, `DELETE /{id}` | 3, 4, 5, 7 |
| `GET /r/`, `GET /r/{id}`, `GET /r/assets/{file}` | 3 (`reviewui.Mount`, P2) |
| Idempotent re-post, publish by `review_id` or by `(app, path)` (sections 6, 8) | 4 |
| `409` not-open / already decided, `422` invalid, `404` missing, `415`, body cap | 3, 4, 5, 7 |
| `model.Event` gains `Review`, `ReviewAnnotation`; `review.created/updated/deleted`, `review.annotation.*` | 1, 4, 5, 7 |
| APNs `NotifyReview` and `BuildReviewNotification`, `review_created` payload (section 11) | 2 |
| `review_revised` payload: title `Revised (vN): <title>`, subtitle `<app> · <diff_summary>`, body `<change_summary>`, `review_id`/`version`/`event` (sections 6, 11) | 2, 4, 8 |
| Diff summary computed server-side (D3), set on the new version | 4 |
| Approve / approve with note / D7 upgrade write `tasks.approval_*`; draft task becomes queued; approval note holds note + annotations | 7 (store from P1, feedback text here) |
| Reject sets `approval_status=rejected` + note, spawns nothing | 7 |
| Send feedback: frozen review, formatted prompt, queued revision task (D2), `Revise <title> (vN+1)`, inherited project unless done, `revision_task_id` stored, `task.created` + `review.updated` | 6, 7 |
| Publishing v2 supersedes v1, keeps the originating `task_id`, re-notifies | 4, 8 |
| Content-only review: original markdown embedded in the prompt, `create_review(content=...)` | 6 |
| Open-review badge count in pushes (`openCount`) | 2, 4, 7 |
| Daily prune sweep scheduling (left to P3 by P1) | 9 |
| Full feedback → revision → v2 → approve integration test (P5 "done when") | 8 |

Deliberately not planned: a reopen route (decision 2), the MCP tool/CLI (P4), iOS (P6), attention-based due reminders (section 15 extra 5).

**Placeholder scan:** the only temporary construct is `review_stubs.go`, created in Task 3 and fully deleted by Task 7; the "adapt only that call" notes in Tasks 1 and 7 name the exact function to read (`ListTasks` signature, P1 test helpers) because those live in code this plan does not own.

**Type consistency:** `reviewEnv{srv, st, hub, n}` and its methods `call`, `wantPush`, `wantNoPush`, `events` are defined once (Task 3) and used by Tasks 4, 5, 7, 8; `reviewNote{review, event, openCount}` and `fakeNotifier.reviews` once (Task 3); `brief`, `publishReview`, `notifyReview`, `notifyBadge`, `defaultTitle` in `review_publish.go`; `withURL`, `fullReview`, `pathID`, `reviewErr`, `jsonOnly`, `readBodyJSON` in `reviews.go`; `feedbackFor(r, decision, note)`, `revisionPrompt(r)`, `fenceFor`, `toFeedbackAnnotations` in `review_prompt.go` and used by `review_decide.go`; `Store.DecideReview(id, model.ReviewDecision, func(model.Review) (model.CreateTaskRequest, error))` matches P1; `review.Render/Summarize/Diff/Feedback` match P2's contract.

## Interfaces other plans rely on

- **Routes (all JSON, mutating ones need `Content-Type: application/json`):**
  - `POST /api/reviews`: body `{review_id?, session_id?, task_id?, machine?, cwd?, app, path?, title?, summary?, change_summary?, attention?, content}`; `201` new review or version, `200` idempotent re-post; answer is the review without `content`/`blocks`/`annotations`, with `url`. **P4's proxy calls this.** With `review_id` the task link of the previous version is kept (the sent `task_id` is ignored).
  - `GET /api/reviews?status=&app=&limit=`; `GET /api/reviews/{id}` (with `content`, `blocks`, `annotations`, `next_review_id`); `GET /api/reviews/{id}/diff` → `{from, to, hunks[]}`.
  - `POST /api/reviews/{id}/annotations` → `201`; `PATCH …/annotations/{aid}` body `{body}`; `DELETE …/annotations/{aid}` → `204`.
  - `POST /api/reviews/{id}/decision` body `{decision, note?, source}` → `200` review (`revision_task_id` set on feedback); `409` + stored review; `422` + `{error}`.
  - `DELETE /api/reviews/{id}` → `204`; `409` while open or revising.
- **WebSocket events on `/ws`:** `review.created`, `review.updated`, `review.deleted` (`event.review`, no bodies); `review.annotation.created|updated|deleted` (`event.review_annotation`); decisions also emit `task.updated` (approve/reject) or `task.created` (revision task).
- **Push payload (P6 reads it):** `{"aps":{"alert":{"title","subtitle","body"},"badge":N,"sound":"default","thread-id":"<app>"},"review_id":N,"version":N,"event":"review_created"|"review_revised"}`. Created: title `Review: <title>`, subtitle `<app> · v1`, body = summary. Revised: title `Revised (vN): <title>`, subtitle `<app> · <diff_summary>`, body = change summary. `attention` `silent` sends nothing, `badge` sends a badge-only update.
- **Go:** `push.BuildReviewNotification(r, event, openCount, topic)`, `(*push.Service).NotifyReview`, `api.Notifier.NotifyReview`, `api.Server.ReviewBaseURL`, `store.ErrReviewLive`, `Store.DeleteReview`, `model.Event.Review` / `.ReviewAnnotation`.
- **Revision task contract (the prompt P4's tools must satisfy):** the agent calls `create_review` with `review_id` (+ `path` or `content`, `summary`, `change_summary`), then `complete_task`.
