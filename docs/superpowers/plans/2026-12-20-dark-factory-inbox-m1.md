# Dark Factory Inbox — M1 (Round Trip) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A question asked by any Claude Code session on the PC, Mac Mini or MacBook Pro shows up as a card in a Claudio iPhone app. Answering it there, or in the terminal, unblocks the session.

**Architecture:**
- **claudio-server** (Go, on the Mac Mini, `127.0.0.1:4610` behind a Caddy LAN door at `http://192.168.1.1:4610`):
  - Stores cards in SQLite.
  - Serves a JSON API to the proxies.
  - Pushes changes to the app over a WebSocket.
- **claudio-proxy** (Go stdio MCP server):
  - Built on every machine by `./activate` and registered at user scope.
  - Exposes `ask_question`, `record_answer` and `open_questions`.
  - `ask_question` long-polls the server and sends a progress ping every 30 s until every card is answered.
- **The app:** a Swift package. Its iOS build is checked on the PC with xtool and installed with `./deploy` from immunemac.

**Tech stack:**
- Go 1.27: `net/http`, `github.com/modelcontextprotocol/go-sdk` v1.9.1, `github.com/coder/websocket` v1.8.17, `modernc.org/sqlite` v1.64.0.
- SwiftUI on iOS 18, with Swift Testing.
- xtool on the PC; XcodeGen and `./deploy` on immunemac.

**Spec:** `docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md` (approved 2026-12-20).

**Verified while planning:**
- All Go code below passes `go vet` and `go test -race` (scratch copy on the PC).
- The Swift package builds with `xtool dev build` on the PC.
- `CLAUDIO_CORE_ONLY=1 swift test` passes on Linux.
- The XcodeGen project builds for iOS on immunemac with Xcode 27.

**Deviations from the spec (decided while planning, for the reviewer to confirm):**
1. **No Tailscale address.** The server is reached at `http://192.168.1.1:4610` through a Caddy LAN door, the same pattern as every other LAN-only app on the Mac Mini. Away from home it works through the WARP tunnel. `reference/my-machines.md` says WARP is how the Mac Mini is reached off the LAN.
2. **No 7-day timeout.** `ask_question` returns `pending: true` after 20 h, and the tool description tells Claude to call it again; reattach brings back the same cards. This keeps every call under Claude Code's default limit of about 28 h, so no per-server timeout config is needed.
3. **"Stale" is computed, not stored.** It is worked out on read (no heartbeat for 2 minutes), so the `status` column only ever holds `open` or `answered`.
4. **Tables deferred.** `bundle_id` is dropped: the proxy waits on the ids its own call returned. The `messages`, `helper_runs` and `devices` tables wait for M2 and M3.

---

## File map

| Path | Responsibility |
|---|---|
| `go.mod`, `go.sum` | Module `claudio` |
| `internal/model/model.go` | JSON types shared by the server, the proxy and the app |
| `internal/store/store.go` | SQLite: sessions, cards, reattach, first answer wins, stale |
| `internal/hub/hub.go` | Wakes long-polls and fans events out to WebSocket clients |
| `internal/api/api.go` | HTTP routes and the WebSocket |
| `internal/proxy/client.go` | HTTP client to the server, retrying with backoff |
| `internal/proxy/tools.go` | MCP tools: `ask_question`, `record_answer`, `open_questions` |
| `cmd/claudio-server/main.go` | Server binary |
| `cmd/claudio-proxy/main.go` | Proxy binary (stdio), with a heartbeat |
| `serve`, `activate` | Mac Mini deploy (tmux pane) and the git-sync hook (also rebuilds the proxy everywhere) |
| `ios/Package.swift`, `ios/xtool.yml`, `ios/Info.plist`, `ios/build.sh` | Swift package and the xtool build |
| `ios/Sources/ClaudioCore/*` | Models, `AnswerDraft`, `AnswerSummary` (Foundation only) |
| `ios/Sources/Claudio/*` | SwiftUI app, `APIClient`, `InboxStore` |
| `ios/Tests/ClaudioCoreTests/*` | Swift Testing tests for the core |
| `ios/project.yml`, `ios/App/Linked.swift`, `ios/Config/Claudio.xcconfig` | Xcode project for `./deploy` |
| `~/c/server/Caddyfile`, `after-reboot.sh`, `backup-sqlite.list` | Mac Mini wiring (other repo) |
| `~/c/agents-configs/install.sh`, `skills/brainstorming/SKILL.md`, `skills/compound-refresh/SKILL.md` | Global registration and the switch to the inbox (other repo) |

Run all Go commands from the repo root `~/c/claudio`.

---

### Task 1: Repo scaffold and shared model

**Files:**
- Create: `.gitignore`, `go.mod`, `internal/model/model.go`

- [ ] **Step 1: Write `.gitignore`**

```gitignore
/bin/
/data/
/ios/.build/
/ios/xtool/
/ios/.bsp/
/ios/.gen/
/ios/Claudio.xcodeproj/
/ios/Config/Local.xcconfig
/ios/.env
/log/
.env
```

- [ ] **Step 2: Create the module**

```bash
go mod init claudio
go mod edit -go=1.27
```

- [ ] **Step 3: Write `internal/model/model.go`**

```go
// Package model holds the types shared by the server, the proxy and the app's JSON.
package model

import "time"

// Option is one choice of a multiple-choice question.
type Option struct {
	Label       string `json:"label" jsonschema:"short label shown on the button"`
	Description string `json:"description,omitempty" jsonschema:"one line explaining the option"`
}

// QuestionInput is one question as a session asks it.
type QuestionInput struct {
	Question    string   `json:"question" jsonschema:"the full question"`
	Header      string   `json:"header" jsonschema:"very short label, at most 12 characters"`
	Options     []Option `json:"options" jsonschema:"2 to 4 choices; may be empty for a free-text question"`
	MultiSelect bool     `json:"multiSelect" jsonschema:"true when several options may be chosen"`
}

// Answer is what the user decided. At least one of Selected or Text is set.
type Answer struct {
	Selected []string `json:"selected,omitempty"`
	Note     string   `json:"note,omitempty"`
	Text     string   `json:"text,omitempty"`
	Source   string   `json:"source"` // "app" or "terminal"
}

// Session identifies one running claudio-proxy (one Claude Code session).
type Session struct {
	ID      string `json:"id"`
	Machine string `json:"machine"`
	Cwd     string `json:"cwd"`
}

// Question is a stored card.
type Question struct {
	ID          int64      `json:"id"`
	SessionID   string     `json:"session_id"`
	Machine     string     `json:"machine"`
	Cwd         string     `json:"cwd"`
	Project     string     `json:"project"`
	Question    string     `json:"question"`
	Header      string     `json:"header"`
	Options     []Option   `json:"options"`
	MultiSelect bool       `json:"multi_select"`
	Summary     string     `json:"summary"`
	Attention   string     `json:"attention"`
	Status      string     `json:"status"` // "open" or "answered"
	Stale       bool       `json:"stale"`  // session sent no heartbeat for StaleAfter
	Answer      *Answer    `json:"answer,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	AnsweredAt  *time.Time `json:"answered_at,omitempty"`
}

// AskRequest is the body of POST /api/questions.
type AskRequest struct {
	Session   Session         `json:"session"`
	Summary   string          `json:"summary"`
	Attention string          `json:"attention"`
	Questions []QuestionInput `json:"questions"`
}

// Event is pushed to app clients over the WebSocket.
type Event struct {
	Type     string    `json:"type"` // "question.created" or "question.updated"
	Question *Question `json:"question"`
}

const (
	StatusOpen     = "open"
	StatusAnswered = "answered"

	// StaleAfter is how long a session may go without a heartbeat before its cards show as stale.
	StaleAfter = 2 * time.Minute
	// ReattachWindow is how long an answered question can be picked up again by an identical ask.
	ReattachWindow = 24 * time.Hour
)
```

- [ ] **Step 4: Check it compiles**

```bash
go build ./...
```

Expected: no output, exit 0.

- [ ] **Commit**

```bash
git add .gitignore go.mod internal/model/model.go
git commit -m "Add module and shared inbox types"
```

---

### Task 2: SQLite store (TDD)

**Files:**
- Create: `internal/store/store_test.go`, `internal/store/store.go`

These tests pin down the spec's rules:
- reattach matches an open card, or one answered within 24 h, with the same machine, cwd and question text
- the first answer wins
- an answer is checked against the card's options
- a card is stale after 2 minutes without a heartbeat
- the open list is oldest first, and the answered list newest first

- [ ] **Step 1: Write the failing tests**

```go
package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/model"
)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	return s, &now
}

func ask(sessionID, question string) model.AskRequest {
	return model.AskRequest{
		Session:   model.Session{ID: sessionID, Machine: "pc", Cwd: "/home/u/c/claudio"},
		Summary:   "choosing a color",
		Questions: []model.QuestionInput{{Question: question, Header: "Color", Options: []model.Option{{Label: "Red"}, {Label: "Blue"}}}},
	}
}

func TestAskCreatesOpenCard(t *testing.T) {
	s, _ := newStore(t)
	all, created, err := s.Ask(ask("s1", "Which color?"))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || len(created) != 1 {
		t.Fatalf("got %d cards, %d created; want 1, 1", len(all), len(created))
	}
	q := all[0]
	if q.Status != model.StatusOpen || q.Project != "claudio" || q.Attention != "silent" || len(q.Options) != 2 {
		t.Fatalf("unexpected card: %+v", q)
	}
}

func TestAskReattachesOpenQuestionToNewSession(t *testing.T) {
	s, _ := newStore(t)
	first, _, _ := s.Ask(ask("s1", "Which color?"))
	again, created, err := s.Ask(ask("s2", "Which color?"))
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 || again[0].ID != first[0].ID || again[0].SessionID != "s2" {
		t.Fatalf("want reattach to card %d in s2, got %+v (created %d)", first[0].ID, again[0], len(created))
	}
}

func TestAskReattachesRecentAnswerButNotOldOne(t *testing.T) {
	s, now := newStore(t)
	first, _, _ := s.Ask(ask("s1", "Which color?"))
	if _, err := s.Answer(first[0].ID, model.Answer{Selected: []string{"Blue"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	again, _, _ := s.Ask(ask("s2", "Which color?"))
	if again[0].ID != first[0].ID || again[0].Answer == nil {
		t.Fatalf("want the answered card back, got %+v", again[0])
	}
	*now = now.Add(model.ReattachWindow + time.Minute)
	later, created, _ := s.Ask(ask("s3", "Which color?"))
	if len(created) != 1 || later[0].ID == first[0].ID {
		t.Fatalf("want a new card after the window, got %+v", later[0])
	}
}

func TestFirstAnswerWins(t *testing.T) {
	s, _ := newStore(t)
	all, _, _ := s.Ask(ask("s1", "Which color?"))
	id := all[0].ID
	if _, err := s.Answer(id, model.Answer{Selected: []string{"Red"}, Source: "terminal"}); err != nil {
		t.Fatal(err)
	}
	q, err := s.Answer(id, model.Answer{Selected: []string{"Blue"}, Source: "app"})
	if !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("want ErrAlreadyAnswered, got %v", err)
	}
	if q.Answer.Selected[0] != "Red" || q.Answer.Source != "terminal" {
		t.Fatalf("stored answer changed: %+v", q.Answer)
	}
}

func TestAnswerValidation(t *testing.T) {
	s, _ := newStore(t)
	all, _, _ := s.Ask(ask("s1", "Which color?"))
	id := all[0].ID
	cases := map[string]model.Answer{
		"empty":       {Source: "app"},
		"unknown":     {Selected: []string{"Green"}, Source: "app"},
		"two for one": {Selected: []string{"Red", "Blue"}, Source: "app"},
		"bad source":  {Selected: []string{"Red"}, Source: "phone"},
	}
	for name, a := range cases {
		if _, err := s.Answer(id, a); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := s.Answer(id, model.Answer{Text: "neither, use green", Note: "", Source: "app"}); err != nil {
		t.Fatalf("free text should be accepted: %v", err)
	}
	if _, err := s.Answer(999, model.Answer{Text: "x", Source: "app"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestStaleAfterMissedHeartbeats(t *testing.T) {
	s, now := newStore(t)
	all, _, _ := s.Ask(ask("s1", "Which color?"))
	*now = now.Add(model.StaleAfter + time.Second)
	qs, _ := s.Get([]int64{all[0].ID})
	if !qs[0].Stale {
		t.Fatal("want stale after missed heartbeats")
	}
	s.Heartbeat(model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"})
	qs, _ = s.Get([]int64{all[0].ID})
	if qs[0].Stale {
		t.Fatal("want fresh after a heartbeat")
	}
}

func TestListAndForSession(t *testing.T) {
	s, _ := newStore(t)
	a, _, _ := s.Ask(ask("s1", "Q1"))
	s.Ask(ask("s1", "Q2"))
	s.Answer(a[0].ID, model.Answer{Text: "done", Source: "app"})
	open, _ := s.List(model.StatusOpen, 100)
	answered, _ := s.List(model.StatusAnswered, 100)
	mine, _ := s.ForSession("pc", "/home/u/c/claudio")
	if len(open) != 1 || open[0].Question != "Q2" || len(answered) != 1 || len(mine) != 2 {
		t.Fatalf("open=%d answered=%d mine=%d", len(open), len(answered), len(mine))
	}
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
go test ./internal/store/...
```

Expected: build failure, `undefined: Open` and similar.

- [ ] **Step 3: Add the SQLite driver**

```bash
go get modernc.org/sqlite@v1.64.0
```

- [ ] **Step 4: Write `internal/store/store.go`**

```go
// Package store keeps sessions and questions in SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"

	_ "modernc.org/sqlite"
)

// ErrAlreadyAnswered is returned by Answer when the question already has an answer.
var ErrAlreadyAnswered = errors.New("question already answered")

// ErrNotFound is returned when a question id does not exist.
var ErrNotFound = errors.New("question not found")

// Store wraps the SQLite database. Now is replaceable in tests.
type Store struct {
	db  *sql.DB
	Now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	machine TEXT NOT NULL,
	cwd TEXT NOT NULL,
	last_heartbeat INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS questions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	machine TEXT NOT NULL,
	cwd TEXT NOT NULL,
	question TEXT NOT NULL,
	header TEXT NOT NULL,
	options_json TEXT NOT NULL,
	multi_select INTEGER NOT NULL,
	summary TEXT NOT NULL,
	attention TEXT NOT NULL,
	status TEXT NOT NULL,
	answer_json TEXT,
	created_at INTEGER NOT NULL,
	answered_at INTEGER
);
CREATE INDEX IF NOT EXISTS questions_status ON questions(status);
CREATE INDEX IF NOT EXISTS questions_reattach ON questions(machine, cwd, question);
`

// Open opens (and creates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; SQLite serializes anyway
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &Store{db: db, Now: time.Now}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Heartbeat records that a session is alive, creating it if needed.
func (s *Store) Heartbeat(sess model.Session) error {
	_, err := s.db.Exec(`INSERT INTO sessions(id, machine, cwd, last_heartbeat) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET last_heartbeat=excluded.last_heartbeat`,
		sess.ID, sess.Machine, sess.Cwd, s.Now().UnixMilli())
	return err
}

// Ask stores the questions of one ask_question call and returns one card per question.
// A question identical to an open one, or to one answered within ReattachWindow, from the
// same machine and cwd is reattached: its card is reused and moved to this session.
// created lists the cards that are new.
func (s *Store) Ask(req model.AskRequest) (all []model.Question, created []model.Question, err error) {
	if err := s.Heartbeat(req.Session); err != nil {
		return nil, nil, err
	}
	now := s.Now()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	var ids []int64
	var newIDs []int64
	for _, q := range req.Questions {
		var id int64
		err := tx.QueryRow(`SELECT id FROM questions
			WHERE machine=? AND cwd=? AND question=?
			AND (status='open' OR answered_at >= ?)
			ORDER BY id DESC LIMIT 1`,
			req.Session.Machine, req.Session.Cwd, q.Question, now.Add(-model.ReattachWindow).UnixMilli()).Scan(&id)
		switch {
		case err == nil:
			if _, err := tx.Exec(`UPDATE questions SET session_id=? WHERE id=?`, req.Session.ID, id); err != nil {
				return nil, nil, err
			}
		case errors.Is(err, sql.ErrNoRows):
			opts, _ := json.Marshal(nonNil(q.Options))
			res, err := tx.Exec(`INSERT INTO questions(session_id, machine, cwd, question, header, options_json,
				multi_select, summary, attention, status, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
				req.Session.ID, req.Session.Machine, req.Session.Cwd, q.Question, q.Header, string(opts),
				q.MultiSelect, req.Summary, attentionOrSilent(req.Attention), model.StatusOpen, now.UnixMilli())
			if err != nil {
				return nil, nil, err
			}
			id, _ = res.LastInsertId()
			newIDs = append(newIDs, id)
		default:
			return nil, nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	all, err = s.Get(ids)
	if err != nil {
		return nil, nil, err
	}
	for _, q := range all {
		if slices.Contains(newIDs, q.ID) {
			created = append(created, q)
		}
	}
	return all, created, nil
}

// Answer records an answer. It returns ErrAlreadyAnswered (and the stored question) when
// another answer got there first.
func (s *Store) Answer(id int64, a model.Answer) (model.Question, error) {
	qs, err := s.Get([]int64{id})
	if err != nil {
		return model.Question{}, err
	}
	if len(qs) == 0 {
		return model.Question{}, ErrNotFound
	}
	if err := validate(qs[0], a); err != nil {
		return model.Question{}, err
	}
	body, _ := json.Marshal(a)
	res, err := s.db.Exec(`UPDATE questions SET status='answered', answer_json=?, answered_at=?
		WHERE id=? AND status='open'`, string(body), s.Now().UnixMilli(), id)
	if err != nil {
		return model.Question{}, err
	}
	n, _ := res.RowsAffected()
	qs, err = s.Get([]int64{id})
	if err != nil {
		return model.Question{}, err
	}
	if n == 0 {
		return qs[0], ErrAlreadyAnswered
	}
	return qs[0], nil
}

// Get returns the questions with these ids, in the order given. Unknown ids are skipped.
func (s *Store) Get(ids []int64) ([]model.Question, error) {
	out := make([]model.Question, 0, len(ids))
	for _, id := range ids {
		qs, err := s.query(`WHERE q.id=?`, id)
		if err != nil {
			return nil, err
		}
		out = append(out, qs...)
	}
	return out, nil
}

// List returns open questions oldest first, or answered ones newest first (at most limit).
func (s *Store) List(status string, limit int) ([]model.Question, error) {
	if status == model.StatusAnswered {
		return s.query(`WHERE q.status='answered' ORDER BY q.answered_at DESC LIMIT ?`, limit)
	}
	return s.query(`WHERE q.status='open' ORDER BY q.id ASC LIMIT ?`, limit)
}

// ForSession returns the open questions, and those answered within ReattachWindow,
// asked from this machine and cwd, oldest first.
func (s *Store) ForSession(machine, cwd string) ([]model.Question, error) {
	return s.query(`WHERE q.machine=? AND q.cwd=? AND (q.status='open' OR q.answered_at >= ?) ORDER BY q.id ASC`,
		machine, cwd, s.Now().Add(-model.ReattachWindow).UnixMilli())
}

func (s *Store) query(where string, args ...any) ([]model.Question, error) {
	rows, err := s.db.Query(`SELECT q.id, q.session_id, q.machine, q.cwd, q.question, q.header, q.options_json,
		q.multi_select, q.summary, q.attention, q.status, q.answer_json, q.created_at, q.answered_at,
		COALESCE(se.last_heartbeat, 0)
		FROM questions q LEFT JOIN sessions se ON se.id = q.session_id `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Question
	staleBefore := s.Now().Add(-model.StaleAfter).UnixMilli()
	for rows.Next() {
		var q model.Question
		var opts string
		var answer sql.NullString
		var created int64
		var answered sql.NullInt64
		var heartbeat int64
		if err := rows.Scan(&q.ID, &q.SessionID, &q.Machine, &q.Cwd, &q.Question, &q.Header, &opts,
			&q.MultiSelect, &q.Summary, &q.Attention, &q.Status, &answer, &created, &answered, &heartbeat); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(opts), &q.Options); err != nil {
			return nil, err
		}
		if answer.Valid {
			q.Answer = &model.Answer{}
			if err := json.Unmarshal([]byte(answer.String), q.Answer); err != nil {
				return nil, err
			}
		}
		q.Project = filepath.Base(q.Cwd)
		q.CreatedAt = time.UnixMilli(created)
		if answered.Valid {
			t := time.UnixMilli(answered.Int64)
			q.AnsweredAt = &t
		}
		q.Stale = q.Status == model.StatusOpen && heartbeat < staleBefore
		out = append(out, q)
	}
	return out, rows.Err()
}

func validate(q model.Question, a model.Answer) error {
	if a.Source != "app" && a.Source != "terminal" {
		return fmt.Errorf("source must be app or terminal, got %q", a.Source)
	}
	if len(a.Selected) == 0 && strings.TrimSpace(a.Text) == "" {
		return errors.New("choose an option or write an answer")
	}
	if len(a.Selected) > 1 && !q.MultiSelect {
		return errors.New("this question takes one option")
	}
	for _, label := range a.Selected {
		if !slices.ContainsFunc(q.Options, func(o model.Option) bool { return o.Label == label }) {
			return fmt.Errorf("unknown option %q", label)
		}
	}
	return nil
}

func attentionOrSilent(a string) string {
	switch a {
	case "badge", "buzz":
		return a
	}
	return "silent"
}

func nonNil(o []model.Option) []model.Option {
	if o == nil {
		return []model.Option{}
	}
	return o
}
```

- [ ] **Step 5: Run the tests**

```bash
go test ./internal/store/...
```

Expected: `ok  claudio/internal/store`.

- [ ] **Commit**

```bash
git add go.mod go.sum internal/store
git commit -m "Add SQLite store with reattach, first-answer-wins and stale cards"
```

---

### Task 3: Hub (TDD)

**Files:**
- Create: `internal/hub/hub_test.go`, `internal/hub/hub.go`

- [ ] **Step 1: Write the failing tests**

```go
package hub

import (
	"testing"
	"time"

	"claudio/internal/model"
)

func TestPublishWakesWaitersAndSubscribers(t *testing.T) {
	h := New()
	changed := h.Changed()
	events, cancel := h.Subscribe()
	defer cancel()
	h.Publish(model.Event{Type: "question.created", Question: &model.Question{ID: 7}})
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("waiter not woken")
	}
	select {
	case e := <-events:
		if e.Question.ID != 7 {
			t.Fatalf("got %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
}

func TestSlowSubscriberIsDropped(t *testing.T) {
	h := New()
	events, cancel := h.Subscribe()
	defer cancel()
	for i := 0; i < 65; i++ {
		h.Publish(model.Event{Type: "question.updated"})
	}
	n := 0
	for range events {
		n++
	}
	if n != 64 {
		t.Fatalf("want 64 buffered events then close, got %d", n)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
go test ./internal/hub/...
```

Expected: build failure, `undefined: New`.

- [ ] **Step 3: Write `internal/hub/hub.go`**

```go
// Package hub fans changes out to WebSocket clients and to long-polling waiters.
package hub

import (
	"sync"

	"claudio/internal/model"
)

// Hub is safe for concurrent use.
type Hub struct {
	mu      sync.Mutex
	changed chan struct{}
	subs    map[chan model.Event]struct{}
}

// New returns an empty hub.
func New() *Hub {
	return &Hub{changed: make(chan struct{}), subs: map[chan model.Event]struct{}{}}
}

// Changed returns a channel that is closed at the next Publish. Take it before reading
// state, then wait on it, so no change is missed in between.
func (h *Hub) Changed() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.changed
}

// Publish wakes every waiter and sends e to every subscriber. A subscriber whose buffer is
// full is dropped (its channel closed); the app refetches everything when it reconnects.
func (h *Hub) Publish(e model.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.changed)
	h.changed = make(chan struct{})
	for c := range h.subs {
		select {
		case c <- e:
		default:
			delete(h.subs, c)
			close(c)
		}
	}
}

// Subscribe returns a channel of events and a function that ends the subscription.
func (h *Hub) Subscribe() (<-chan model.Event, func()) {
	c := make(chan model.Event, 64)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[c]; ok {
			delete(h.subs, c)
			close(c)
		}
	}
}
```

- [ ] **Step 4: Run the tests**

```bash
go test ./internal/hub/...
```

Expected: `ok  claudio/internal/hub`.

- [ ] **Commit**

```bash
git add internal/hub
git commit -m "Add hub that wakes long-polls and fans out events"
```

---

### Task 4: HTTP API and WebSocket (TDD)

**Files:**
- Create: `internal/api/api_test.go`, `internal/api/api.go`

Routes:
- `GET /health`
- `POST /api/sessions/heartbeat`
- `POST /api/questions` (ask, returns every card)
- `GET /api/questions?status=open|answered` or `?machine=&cwd=`
- `POST /api/questions/{id}/answer`: 200, or 409 with the stored card, 404, or 422
- `GET /api/wait?ids=1,2&timeout=30` returns `{"done":bool,"questions":[...]}`
- `GET /ws` streams `model.Event` as JSON

- [ ] **Step 1: Write the failing tests**

```go
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

var askBody = model.AskRequest{
	Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/c/claudio"},
	Summary:   "testing",
	Questions: []model.QuestionInput{{Question: "Which color?", Header: "Color", Options: []model.Option{{Label: "Red"}, {Label: "Blue"}}}},
}

func askOne(t *testing.T, srv *httptest.Server) model.Question {
	t.Helper()
	resp := post(t, srv.URL+"/api/questions", askBody)
	defer resp.Body.Close()
	var qs []model.Question
	json.NewDecoder(resp.Body).Decode(&qs)
	if resp.StatusCode != 200 || len(qs) != 1 {
		t.Fatalf("ask: status %d, %d questions", resp.StatusCode, len(qs))
	}
	return qs[0]
}

func TestWaitReturnsWhenAnswered(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	type waitResult struct {
		Done      bool             `json:"done"`
		Questions []model.Question `json:"questions"`
	}
	got := make(chan waitResult, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("%s/api/wait?ids=%d&timeout=5", srv.URL, q.ID))
		if err != nil {
			return
		}
		defer resp.Body.Close()
		var wr waitResult
		json.NewDecoder(resp.Body).Decode(&wr)
		got <- wr
	}()
	time.Sleep(100 * time.Millisecond)
	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Blue"}, Source: "app"})
	if resp.StatusCode != 200 {
		t.Fatalf("answer: %d", resp.StatusCode)
	}
	select {
	case wr := <-got:
		if !wr.Done || wr.Questions[0].Answer.Selected[0] != "Blue" {
			t.Fatalf("got %+v", wr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not return after the answer")
	}
}

func TestWaitTimesOutNotDone(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	resp, err := http.Get(fmt.Sprintf("%s/api/wait?ids=%d&timeout=1", srv.URL, q.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var wr struct{ Done bool }
	json.NewDecoder(resp.Body).Decode(&wr)
	if wr.Done {
		t.Fatal("want done=false on timeout")
	}
}

func TestSecondAnswerGets409(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	url := fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID)
	post(t, url, model.Answer{Selected: []string{"Red"}, Source: "terminal"})
	resp := post(t, url, model.Answer{Selected: []string{"Blue"}, Source: "app"})
	if resp.StatusCode != 409 {
		t.Fatalf("want 409, got %d", resp.StatusCode)
	}
}

func TestInvalidAnswerGets422(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Green"}, Source: "app"})
	if resp.StatusCode != 422 {
		t.Fatalf("want 422, got %d", resp.StatusCode)
	}
}

func TestWebSocketGetsCreatedEvent(t *testing.T) {
	srv := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	time.Sleep(50 * time.Millisecond) // let the server subscribe
	askOne(t, srv)
	var e model.Event
	if err := wsjson.Read(ctx, c, &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "question.created" || e.Question.Question != "Which color?" {
		t.Fatalf("got %+v", e)
	}
}

func TestListOpen(t *testing.T) {
	srv := newServer(t)
	askOne(t, srv)
	resp, err := http.Get(srv.URL + "/api/questions?status=open")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var qs []model.Question
	json.NewDecoder(resp.Body).Decode(&qs)
	if len(qs) != 1 || qs[0].Project != "claudio" {
		t.Fatalf("got %+v", qs)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
go test ./internal/api/...
```

Expected: build failure, `undefined: Server`.

- [ ] **Step 3: Add the WebSocket library**

```bash
go get github.com/coder/websocket@v1.8.17
```

- [ ] **Step 4: Write `internal/api/api.go`**

```go
// Package api is the HTTP and WebSocket interface of claudio-server.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Server holds the handlers' dependencies.
type Server struct {
	Store *store.Store
	Hub   *hub.Hub
	// MaxWait caps one long-poll on /api/wait.
	MaxWait time.Duration
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
	mux.HandleFunc("POST /api/sessions/heartbeat", s.heartbeat)
	mux.HandleFunc("POST /api/questions", s.ask)
	mux.HandleFunc("GET /api/questions", s.list)
	mux.HandleFunc("POST /api/questions/{id}/answer", s.answer)
	mux.HandleFunc("GET /api/wait", s.wait)
	mux.HandleFunc("GET /ws", s.ws)
	return mux
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request) {
	var sess model.Session
	if !readJSON(w, r, &sess) {
		return
	}
	if sess.ID == "" {
		writeErr(w, 400, "session id required")
		return
	}
	if err := s.Store.Heartbeat(sess); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	var req model.AskRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Session.ID == "" || len(req.Questions) == 0 {
		writeErr(w, 400, "session.id and at least one question required")
		return
	}
	all, created, err := s.Store.Ask(req)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range created {
		s.Hub.Publish(model.Event{Type: "question.created", Question: &created[i]})
	}
	writeJSON(w, 200, all)
}

// list: ?status=open|answered (default open), or ?machine=&cwd= for a session's own cards.
func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var (
		qs  []model.Question
		err error
	)
	if m := q.Get("machine"); m != "" {
		qs, err = s.Store.ForSession(m, q.Get("cwd"))
	} else {
		qs, err = s.Store.List(q.Get("status"), 200)
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if qs == nil {
		qs = []model.Question{}
	}
	writeJSON(w, 200, qs)
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var a model.Answer
	if !readJSON(w, r, &a) {
		return
	}
	q, err := s.Store.Answer(id, a)
	switch {
	case errors.Is(err, store.ErrAlreadyAnswered):
		writeJSON(w, 409, q)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 422, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "question.updated", Question: &q})
		writeJSON(w, 200, q)
	}
}

// wait: GET /api/wait?ids=1,2&timeout=30 returns {"done":bool,"questions":[...]} as soon as
// every id is answered, or with done=false when the timeout (seconds, capped at MaxWait) passes.
func (s *Server) wait(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, part := range strings.Split(r.URL.Query().Get("ids"), ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil {
			writeErr(w, 400, "ids must be comma-separated integers")
			return
		}
		ids = append(ids, id)
	}
	timeout := s.MaxWait
	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && time.Duration(secs)*time.Second < timeout {
		timeout = time.Duration(secs) * time.Second
	}
	deadline := time.After(timeout)
	for {
		changed := s.Hub.Changed()
		qs, err := s.Store.Get(ids)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		done := len(qs) == len(ids)
		for _, q := range qs {
			done = done && q.Status == model.StatusAnswered
		}
		if done {
			writeJSON(w, 200, map[string]any{"done": true, "questions": qs})
			return
		}
		select {
		case <-changed:
		case <-deadline:
			writeJSON(w, 200, map[string]any{"done": false, "questions": qs})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// ws streams model.Event values as JSON text messages, with a ping every 30 s.
func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // LAN-only, no browser clients
	if err != nil {
		return
	}
	defer c.CloseNow()
	events, cancel := s.Hub.Subscribe()
	defer cancel()
	ctx := c.CloseRead(context.Background()) // we never read; this handles control frames and close
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case e, ok := <-events:
			if !ok {
				c.Close(websocket.StatusTryAgainLater, "too slow; reconnect")
				return
			}
			wctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, c, e)
			done()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			done()
			if err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, 400, "bad json: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
```

- [ ] **Step 5: Run the tests**

```bash
go test -race ./internal/api/...
```

Expected: `ok  claudio/internal/api`.

- [ ] **Commit**

```bash
git add go.mod go.sum internal/api
git commit -m "Add HTTP API, long-poll wait and WebSocket events"
```

---

### Task 5: Server binary

**Files:**
- Create: `cmd/claudio-server/main.go`

- [ ] **Step 1: Write `cmd/claudio-server/main.go`**

```go
// claudio-server holds the inbox: questions from Claude Code sessions, answered from the app.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/store"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:4610", "listen address")
	dbPath := flag.String("db", "data/claudio.db", "SQLite database path")
	flag.Parse()

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open %s: %v", *dbPath, err)
	}
	defer st.Close()
	srv := &api.Server{Store: st, Hub: hub.New(), MaxWait: 60 * time.Second}
	log.Printf("claudio-server listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, srv.Handler()))
}
```

- [ ] **Step 2: Smoke-test it locally**

```bash
go build -o bin/claudio-server ./cmd/claudio-server
mkdir -p data && (./bin/claudio-server -addr 127.0.0.1:4610 -db data/smoke.db &) && sleep 1
curl -s localhost:4610/health
curl -s -XPOST localhost:4610/api/questions -d '{"session":{"id":"smoke","machine":"pc","cwd":"/tmp/x"},"summary":"s","questions":[{"question":"Q?","header":"H","options":[{"label":"A"},{"label":"B"}]}]}'
curl -s -XPOST localhost:4610/api/questions/1/answer -d '{"selected":["A"],"source":"app"}'
curl -s 'localhost:4610/api/wait?ids=1&timeout=1'
pkill -f 'claudio-server -addr 127.0.0.1:4610'; rm -f data/smoke.db*
```

Expected:
1. `{"ok":true}`
2. a one-card array with `"status":"open"`
3. the card with `"status":"answered"`
4. `{"done":true,...}`

- [ ] **Commit**

```bash
git add cmd/claudio-server
git commit -m "Add claudio-server binary"
```

---

### Task 6: Proxy client and MCP tools (TDD)

**Files:**
- Create: `internal/proxy/proxy_test.go`, `internal/proxy/client.go`, `internal/proxy/tools.go`

The tests run the real API in-process and talk to the proxy over the SDK's in-memory MCP transport. They check:
- `ask_question` blocks until every card is answered
- it sends progress pings while it waits
- it returns `pending` after `MaxBlock`
- asking again after an answer returns at once (reattach)
- `record_answer` is first-wins
- `open_questions` lists this session's cards
- the client retries through a 503

- [ ] **Step 1: Write the failing tests**

```go
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// harness runs a real claudio-server API in-process and an MCP client connected to the proxy.
type harness struct {
	srv      *httptest.Server
	session  *mcp.ClientSession
	progress chan float64
}

func newHarness(t *testing.T, opt Options) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "proxy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 100 * time.Millisecond,
		Session: model.Session{ID: "test-session", Machine: "pc", Cwd: "/c/claudio"}}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, c, opt)

	h := &harness{srv: srv, progress: make(chan float64, 100)}
	ct, st2 := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st2, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { h.progress <- r.Params.Progress },
	})
	h.session, err = client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.session.Close() })
	return h
}

func (h *harness) answer(t *testing.T, id int64, a model.Answer) int {
	t.Helper()
	b, _ := json.Marshal(a)
	resp, err := http.Post(fmt.Sprintf("%s/api/questions/%d/answer", h.srv.URL, id), "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (h *harness) openIDs(t *testing.T) []int64 {
	t.Helper()
	resp, err := http.Get(h.srv.URL + "/api/questions?status=open")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var qs []model.Question
	json.NewDecoder(resp.Body).Decode(&qs)
	var ids []int64
	for _, q := range qs {
		ids = append(ids, q.ID)
	}
	return ids
}

var twoQuestions = map[string]any{
	"summary": "Picking a color and a size.",
	"questions": []map[string]any{
		{"question": "Which color?", "header": "Color", "options": []map[string]string{{"label": "Red"}, {"label": "Blue"}}, "multiSelect": false},
		{"question": "Which sizes?", "header": "Size", "options": []map[string]string{{"label": "S"}, {"label": "M"}, {"label": "L"}}, "multiSelect": true},
	},
}

func callAsk(ctx context.Context, h *harness, args any) (AskOutput, error) {
	params := &mcp.CallToolParams{Name: "ask_question", Arguments: args}
	params.SetProgressToken("tok")
	res, err := h.session.CallTool(ctx, params)
	if err != nil {
		return AskOutput{}, err
	}
	if res.IsError {
		return AskOutput{}, fmt.Errorf("tool error: %v", res.Content)
	}
	var out AskOutput
	b, _ := json.Marshal(res.StructuredContent)
	err = json.Unmarshal(b, &out)
	return out, err
}

func waitForOpen(t *testing.T, h *harness, n int) []int64 {
	t.Helper()
	for i := 0; i < 50; i++ {
		if ids := h.openIDs(t); len(ids) == n {
			return ids
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never saw %d open cards", n)
	return nil
}

func TestAskBlocksUntilEveryCardIsAnswered(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: time.Hour})
	type result struct {
		out AskOutput
		err error
	}
	got := make(chan result, 1)
	go func() {
		out, err := callAsk(context.Background(), h, twoQuestions)
		got <- result{out, err}
	}()
	ids := waitForOpen(t, h, 2)
	h.answer(t, ids[0], model.Answer{Selected: []string{"Blue"}, Note: "darker if possible", Source: "app"})
	select {
	case <-got:
		t.Fatal("returned with one card still open")
	case <-time.After(300 * time.Millisecond):
	}
	h.answer(t, ids[1], model.Answer{Selected: []string{"S", "L"}, Source: "app"})
	select {
	case r := <-got:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if len(r.out.Answers) != 2 || r.out.Answers[0].Note != "darker if possible" || len(r.out.Answers[1].Selected) != 2 {
			t.Fatalf("got %+v", r.out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ask_question did not return after both answers")
	}
}

func TestAskSendsProgressWhileWaiting(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go callAsk(ctx, h, twoQuestions)
	select {
	case p := <-h.progress:
		if p < 1 {
			t.Fatalf("progress %v", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no progress notification")
	}
}

func TestAskReturnsPendingAfterMaxBlock(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	out, err := callAsk(context.Background(), h, twoQuestions)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Pending {
		t.Fatalf("want pending, got %+v", out)
	}
	if ids := h.openIDs(t); len(ids) != 2 {
		t.Fatalf("cards should stay open, got %v", ids)
	}
}

func TestReaskAfterAnswerReturnsAtOnce(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	callAsk(context.Background(), h, twoQuestions) // pending
	for _, id := range h.openIDs(t) {
		h.answer(t, id, model.Answer{Text: "whatever you think", Source: "app"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := callAsk(ctx, h, twoQuestions)
	if err != nil || out.Pending || len(out.Answers) != 2 {
		t.Fatalf("want both stored answers at once, got %+v, %v", out, err)
	}
}

func TestRecordAnswerFirstWins(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	callAsk(context.Background(), h, twoQuestions)
	ids := h.openIDs(t)
	h.answer(t, ids[0], model.Answer{Selected: []string{"Red"}, Source: "app"})
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "record_answer",
		Arguments: map[string]any{"question_id": ids[0], "selected": []string{"Blue"}}})
	if err != nil {
		t.Fatal(err)
	}
	var out RecordOutput
	b, _ := json.Marshal(res.StructuredContent)
	json.Unmarshal(b, &out)
	if !out.Conflict || out.Answer.Selected[0] != "Red" || out.Answer.Source != "app" {
		t.Fatalf("got %+v", out)
	}
	res, _ = h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "record_answer",
		Arguments: map[string]any{"question_id": ids[1], "text": "medium only"}})
	b, _ = json.Marshal(res.StructuredContent)
	out = RecordOutput{}
	json.Unmarshal(b, &out)
	if !out.Recorded || out.Answer.Source != "terminal" {
		t.Fatalf("got %+v", out)
	}
}

func TestOpenQuestions(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	callAsk(context.Background(), h, twoQuestions)
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "open_questions", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	var out OpenOutput
	b, _ := json.Marshal(res.StructuredContent)
	json.Unmarshal(b, &out)
	if len(out.Questions) != 2 {
		t.Fatalf("got %+v", out)
	}
}

func TestClientRetriesUntilServerIsUp(t *testing.T) {
	var up bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			up = true
			http.Error(w, "restarting", 503)
			return
		}
		w.Write([]byte("[]"))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 50 * time.Millisecond, Session: model.Session{ID: "s"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Mine(ctx); err != nil {
		t.Fatalf("want success after a retry, got %v", err)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
go test ./internal/proxy/...
```

Expected: build failure, `undefined: Options` and similar.

- [ ] **Step 3: Add the MCP SDK**

```bash
go get github.com/modelcontextprotocol/go-sdk@v1.9.1
```

- [ ] **Step 4: Write `internal/proxy/client.go`**

```go
// Package proxy is the per-session MCP server that sessions use to reach claudio-server.
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// Client talks to claudio-server. Every call retries network errors and 5xx answers
// with backoff until ctx ends, so a server restart only delays the session.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	Session model.Session
	// MaxBackoff caps the delay between retries.
	MaxBackoff time.Duration
}

// errPermanent marks a failure that retrying cannot fix (a 4xx answer).
type errPermanent struct{ msg string }

func (e errPermanent) Error() string { return e.msg }

func (c *Client) do(ctx context.Context, method, path string, body, out any, okCodes ...int) (int, error) {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	backoff := time.Second
	for {
		code, err := c.once(ctx, method, path, payload, out, okCodes)
		if err == nil || errors.As(err, new(errPermanent)) {
			return code, err
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("%w (last error: %v)", ctx.Err(), err)
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, c.MaxBackoff)
	}
}

func (c *Client) once(ctx context.Context, method, path string, payload []byte, out any, okCodes []int) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return 0, errPermanent{err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	ok := resp.StatusCode/100 == 2
	for _, code := range okCodes {
		ok = ok || resp.StatusCode == code
	}
	switch {
	case ok:
		if out != nil && len(data) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return resp.StatusCode, errPermanent{"bad response: " + err.Error()}
			}
		}
		return resp.StatusCode, nil
	case resp.StatusCode >= 500:
		return resp.StatusCode, fmt.Errorf("server: %d %s", resp.StatusCode, strings.TrimSpace(string(data)))
	default:
		return resp.StatusCode, errPermanent{fmt.Sprintf("%d %s", resp.StatusCode, strings.TrimSpace(string(data)))}
	}
}

// Heartbeat tells the server this session is alive. It does not retry.
func (c *Client) Heartbeat(ctx context.Context) error {
	b, _ := json.Marshal(c.Session)
	_, err := c.once(ctx, "POST", "/api/sessions/heartbeat", b, nil, nil)
	return err
}

// Ask creates (or reattaches) one card per question.
func (c *Client) Ask(ctx context.Context, summary, attention string, qs []model.QuestionInput) ([]model.Question, error) {
	var out []model.Question
	_, err := c.do(ctx, "POST", "/api/questions", model.AskRequest{Session: c.Session, Summary: summary, Attention: attention, Questions: qs}, &out)
	return out, err
}

// Wait long-polls until every id is answered or the server's poll ends.
func (c *Client) Wait(ctx context.Context, ids []int64, timeout time.Duration) (bool, []model.Question, error) {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	var out struct {
		Done      bool             `json:"done"`
		Questions []model.Question `json:"questions"`
	}
	path := fmt.Sprintf("/api/wait?ids=%s&timeout=%d", strings.Join(parts, ","), int(timeout.Seconds()))
	_, err := c.do(ctx, "GET", path, nil, &out)
	return out.Done, out.Questions, err
}

// Answer records a terminal answer. conflict is true when the question was already
// answered; q then holds the earlier answer.
func (c *Client) Answer(ctx context.Context, id int64, a model.Answer) (q model.Question, conflict bool, err error) {
	code, err := c.do(ctx, "POST", fmt.Sprintf("/api/questions/%d/answer", id), a, &q, http.StatusConflict)
	return q, code == http.StatusConflict, err
}

// Mine lists this machine and cwd's open and recently answered cards.
func (c *Client) Mine(ctx context.Context) ([]model.Question, error) {
	var out []model.Question
	path := "/api/questions?machine=" + url.QueryEscape(c.Session.Machine) + "&cwd=" + url.QueryEscape(c.Session.Cwd)
	_, err := c.do(ctx, "GET", path, nil, &out)
	return out, err
}
```

- [ ] **Step 5: Write `internal/proxy/tools.go`**

```go
package proxy

import (
	"context"
	"fmt"
	"time"

	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options tune the ask_question wait loop.
type Options struct {
	// PollEvery is how long each long-poll lasts; a progress ping follows each one.
	PollEvery time.Duration
	// MaxBlock is how long one ask_question call may block before it returns
	// pending=true. It must stay under Claude Code's MCP_TOOL_TIMEOUT (about 28 h by default).
	MaxBlock time.Duration
}

// AskInput is the ask_question argument.
type AskInput struct {
	Questions []model.QuestionInput `json:"questions" jsonschema:"1 to 4 questions; each becomes its own inbox card"`
	Summary   string                `json:"summary" jsonschema:"2-4 sentences on the current step only, so the user can answer without the terminal"`
	Attention string                `json:"attention,omitempty" jsonschema:"silent (default), badge or buzz"`
}

// AnswerOut is one answered question as Claude sees it.
type AnswerOut struct {
	ID       int64    `json:"id"`
	Question string   `json:"question"`
	Selected []string `json:"selected,omitempty"`
	Note     string   `json:"note,omitempty"`
	Text     string   `json:"text,omitempty"`
	Source   string   `json:"source"`
}

// AskOutput is the ask_question result.
type AskOutput struct {
	Answers []AnswerOut `json:"answers"`
	Pending bool        `json:"pending"`
	Message string      `json:"message,omitempty"`
}

// RecordInput is the record_answer argument.
type RecordInput struct {
	QuestionID int64    `json:"question_id" jsonschema:"the inbox card id shown when the question was asked"`
	Selected   []string `json:"selected,omitempty" jsonschema:"option labels the user chose"`
	Note       string   `json:"note,omitempty" jsonschema:"comment added to the chosen option"`
	Text       string   `json:"text,omitempty" jsonschema:"free-text answer when no option fits"`
}

// RecordOutput is the record_answer result.
type RecordOutput struct {
	Recorded bool      `json:"recorded"`
	Conflict bool      `json:"conflict"`
	Answer   AnswerOut `json:"answer"`
	Message  string    `json:"message,omitempty"`
}

// OpenOutput is the open_questions result.
type OpenOutput struct {
	Questions []model.Question `json:"questions"`
}

const askDescription = `Ask the user one or more questions through their Claudio inbox (phone and Mac app) and wait for the answers. Use this instead of AskUserQuestion for every question to the user.
Before calling, print each question with its options in the terminal and say you are waiting on the inbox. The call blocks until the user answers every question, from the app or the terminal. Do not continue the task until it returns.
If the user types an answer in the terminal while you wait, call record_answer with that card's id.
Each answer has selected option labels, an optional note, or free text instead of an option; follow it exactly. Never answer for the user.
If the result has pending=true, call ask_question again with exactly the same questions: it reattaches to the same cards.
After a restart or resume, if an earlier ask_question has no result, call it again with the same questions: answered cards come back at once.`

// Register adds ask_question, record_answer and open_questions to s.
func Register(s *mcp.Server, c *Client, opt Options) {
	mcp.AddTool(s, &mcp.Tool{Name: "ask_question", Description: askDescription}, func(ctx context.Context, req *mcp.CallToolRequest, in AskInput) (*mcp.CallToolResult, AskOutput, error) {
		out, err := ask(ctx, req, c, opt, in)
		return nil, out, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "record_answer", Description: "Record an answer the user typed in the terminal for an open inbox card. The first answer wins: if the app answered first, the result has conflict=true and the app's answer, which is the one to follow."},
		func(ctx context.Context, req *mcp.CallToolRequest, in RecordInput) (*mcp.CallToolResult, RecordOutput, error) {
			q, conflict, err := c.Answer(ctx, in.QuestionID, model.Answer{Selected: in.Selected, Note: in.Note, Text: in.Text, Source: "terminal"})
			if err != nil {
				return nil, RecordOutput{}, err
			}
			out := RecordOutput{Recorded: !conflict, Conflict: conflict, Answer: answerOut(q)}
			if conflict {
				out.Message = "The user already answered this card in the app; use that answer."
			}
			return nil, out, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "open_questions", Description: "List this project's open inbox cards and those answered in the last 24 hours, for this machine. Use after a resume to find questions you were waiting on."},
		func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, OpenOutput, error) {
			qs, err := c.Mine(ctx)
			if qs == nil {
				qs = []model.Question{}
			}
			return nil, OpenOutput{Questions: qs}, err
		})
}

func ask(ctx context.Context, req *mcp.CallToolRequest, c *Client, opt Options, in AskInput) (AskOutput, error) {
	if len(in.Questions) == 0 {
		return AskOutput{}, fmt.Errorf("at least one question is required")
	}
	qs, err := c.Ask(ctx, in.Summary, in.Attention, in.Questions)
	if err != nil {
		return AskOutput{}, err
	}
	ids := make([]int64, len(qs))
	for i, q := range qs {
		ids[i] = q.ID
	}
	token := req.Params.GetProgressToken()
	deadline := time.Now().Add(opt.MaxBlock)
	for n := 1; ; n++ {
		done, answered, err := c.Wait(ctx, ids, opt.PollEvery)
		if err != nil {
			return AskOutput{}, err
		}
		if done {
			out := AskOutput{}
			for _, q := range answered {
				out.Answers = append(out.Answers, answerOut(q))
			}
			return out, nil
		}
		if time.Now().After(deadline) {
			return AskOutput{Pending: true, Message: fmt.Sprintf("Still waiting on inbox cards %v. Call ask_question again with the same questions to keep waiting.", ids)}, nil
		}
		if token != nil {
			req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
				ProgressToken: token, Progress: float64(n), Message: fmt.Sprintf("waiting on inbox cards %v", ids),
			})
		}
	}
}

func answerOut(q model.Question) AnswerOut {
	out := AnswerOut{ID: q.ID, Question: q.Question}
	if q.Answer != nil {
		out.Selected, out.Note, out.Text, out.Source = q.Answer.Selected, q.Answer.Note, q.Answer.Text, q.Answer.Source
	}
	return out
}
```

- [ ] **Step 6: Run every Go test**

```bash
go vet ./... && go test -race ./...
```

Expected: `ok` for api, hub, proxy and store (the proxy tests take about 8 s).

- [ ] **Commit**

```bash
git add go.mod go.sum internal/proxy
git commit -m "Add proxy MCP tools: ask_question, record_answer, open_questions"
```

---

### Task 7: Proxy binary and deploy scripts

**Files:**
- Create: `cmd/claudio-proxy/main.go`, `serve`, `activate`

- [ ] **Step 1: Write `cmd/claudio-proxy/main.go`**

```go
// claudio-proxy is the stdio MCP server Claude Code starts in every session. It forwards
// ask_question, record_answer and open_questions to claudio-server and keeps a heartbeat.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/proxy"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	log.SetOutput(os.Stderr) // stdout carries the MCP protocol
	cwd, _ := os.Getwd()
	machine := os.Getenv("CLAUDIO_MACHINE")
	if machine == "" {
		host, _ := os.Hostname()
		machine = strings.ToLower(strings.Split(host, ".")[0])
	}
	baseURL := os.Getenv("CLAUDIO_URL")
	if baseURL == "" {
		baseURL = "http://192.168.1.1:4610"
	}
	id := make([]byte, 8)
	rand.Read(id)

	c := &proxy.Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		HTTP:       &http.Client{Timeout: 90 * time.Second}, // above the server's 60 s long-poll
		Session:    model.Session{ID: hex.EncodeToString(id), Machine: machine, Cwd: cwd},
		MaxBackoff: 30 * time.Second,
	}
	ctx := context.Background()
	go func() {
		for {
			if err := c.Heartbeat(ctx); err != nil {
				log.Printf("heartbeat: %v", err)
			}
			time.Sleep(30 * time.Second)
		}
	}()

	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "0.1.0"}, nil)
	proxy.Register(server, c, proxy.Options{PollEvery: 30 * time.Second, MaxBlock: 20 * time.Hour})
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
```

- [ ] **Step 2: Write `serve`** (mode 755)

```bash
#!/usr/bin/env bash
# (Re)start claudio-server in tmux session "claudio", in place, and return.
# Run by ../server/after-reboot.sh at boot and by ./activate after git-sync
# lands new code, on the Mac mini only. Caddy's LAN door http://192.168.1.1:4610
# proxies to it (home LAN and the WARP tunnel; no public route).
# Stop it with: tmux kill-session -t claudio
set -euo pipefail
APP_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$APP_DIR"
# shellcheck disable=SC2034 # read by serve-in-place.sh
SESSION=claudio
# shellcheck source=/dev/null
. "$HOME/c/server/serve-in-place.sh"
export PATH="/usr/local/go/bin:$PATH"
serve_require_clean_main
PORT=4610

echo "==> go build"
mkdir -p bin data
go build -o bin/claudio-server ./cmd/claudio-server

serve_pane web "$PORT" "./bin/claudio-server -addr 127.0.0.1:$PORT -db data/claudio.db" /health
serve_record_deploy
serve_attach
```

- [ ] **Step 3: Write `activate`** (mode 755)

```sh
#!/bin/sh
# Run by git-sync after it lands new commits here, on every machine:
# 1. Rebuild claudio-proxy into ~/.local/bin, since every machine runs sessions.
# 2. Restart claudio-server, but only where it already runs (the Mac mini).
# No login shell under git-sync, and tmux lives in Homebrew.
export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$HOME/.local/bin:$PATH"
cd "$(dirname "$0")" || exit 1
if command -v go >/dev/null 2>&1; then
	mkdir -p "$HOME/.local/bin"
	go build -o "$HOME/.local/bin/claudio-proxy.new" ./cmd/claudio-proxy &&
		mv "$HOME/.local/bin/claudio-proxy.new" "$HOME/.local/bin/claudio-proxy"
fi
tmux has-session -t "=claudio" 2>/dev/null || exit 0
exec ./serve
```

- [ ] **Step 4: Check the scripts and build the proxy**

```bash
chmod +x serve activate
shellcheck serve activate
go build ./... && ./activate && ls -l ~/.local/bin/claudio-proxy
```

Expected:
- shellcheck prints nothing.
- `./activate` builds the proxy. On the PC it then exits 0, because there is no `claudio` tmux session.
- `~/.local/bin/claudio-proxy` exists.

- [ ] **Step 5: Run the proxy against a local server**

```bash
mkdir -p data && (./bin/claudio-server -addr 127.0.0.1:4610 -db data/smoke.db &) && sleep 1
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}' '{"jsonrpc":"2.0","method":"notifications/initialized"}' '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | CLAUDIO_URL=http://127.0.0.1:4610 timeout 3 ~/.local/bin/claudio-proxy | grep -o '"name":"[a-z_]*"'
pkill -f 'claudio-server -addr 127.0.0.1:4610'; rm -f data/smoke.db*
```

Expected: `"name":"claudio"`, then the three tool names `ask_question`, `open_questions` and `record_answer`.

- [ ] **Commit**

```bash
git add cmd/claudio-proxy serve activate
git commit -m "Add claudio-proxy binary, serve and activate scripts"
```

---

### Task 8: Run the server on the Mac Mini

**Files (repo `~/c/server`, a production config: commit only after the checks pass):**
- Modify: `~/c/server/Caddyfile` (add a line to the "LAN doors" list)
- Modify: `~/c/server/after-reboot.sh` (`SERVICES` array)
- Modify: `~/c/server/backup-sqlite.list`

Read `~/c/agents-configs/reference/my-machines.md` first. Use `command ssh`, and put `export PATH=/opt/homebrew/bin:$PATH;` in front of remote commands.

- [ ] **Step 1: Get the claudio repo onto the Mac Mini.**
  - After git-sync carries the commits over, `command ssh macmini 'git -C ~/c/claudio log -1 --oneline'` should show the Task 7 commit.
  - If the repo isn't on the Mac Mini, stop and ask the user how they enroll a new repo in git-sync. Don't push by hand.

- [ ] **Step 2: Add the LAN door.** In `~/c/server/Caddyfile`, in the "LAN doors" list, add this line just above the last address, `http://192.168.1.1:5173 { # torlink`. That line opens the block, so the list stays one site block:

```caddyfile
http://192.168.1.1:4610, # claudio (inbox; LAN + WARP only, no tunnel)
```

- [ ] **Step 3: Add the service to boot and backups.** Add `"claudio"` to the end of the `SERVICES=(` array in `~/c/server/after-reboot.sh`. Then add this line to `~/c/server/backup-sqlite.list`:

```text
claudio/data/claudio.db
```

- [ ] **Step 4: Start the server and reload Caddy on the Mac Mini** (after git-sync has carried the `~/c/server` edits over, or make the same edits there):

```bash
command ssh macmini 'export PATH=/opt/homebrew/bin:$PATH; cd ~/c/claudio && ./serve && cd ~/c/server && ./reload'
```

Expected: `==> web up (HTTP 200 on /health)`, then a successful reload.

- [ ] **Step 5: Check it from the PC**

```bash
curl -s http://192.168.1.1:4610/health; curl -s "http://192.168.1.1:4610/api/questions?status=open"
```

Expected: `{"ok":true}` and `[]`.

- [ ] **Step 6: Commit in `~/c/server`** (validated by Steps 4 and 5)

```bash
cd ~/c/server
git add Caddyfile after-reboot.sh backup-sqlite.list
git commit -m "Serve claudio inbox on a LAN door at :4610"
```

---

### Task 9: End-to-end with real Claude Code sessions

The proxy isn't registered globally yet. These runs use a throwaway MCP config. Use the binary directly (`~/.local/share/mise/installs/claude/*/claude`, the newest one), because `claude` in an interactive zsh is a wrapper function. Use `--model haiku` to keep it cheap.

**Files:**
- Create: `docs/e2e.md` (results log)

- [ ] **Step 1: Set up the run**

```bash
mkdir -p /tmp/claudio-e2e && cp ~/.local/bin/claudio-proxy /tmp/claudio-e2e/
CLAUDE_BIN=$(ls -d ~/.local/share/mise/installs/claude/*/claude | sort -V | tail -1); echo "$CLAUDE_BIN"
```

Write `/tmp/claudio-e2e/mcp.json`:

```json
{
  "mcpServers": {
    "claudio": {
      "command": "/tmp/claudio-e2e/claudio-proxy",
      "env": { "CLAUDIO_URL": "http://192.168.1.1:4610", "CLAUDIO_MACHINE": "pc-e2e" }
    }
  }
}
```

- [ ] **Step 2: Headless round trip** (answer from a second shell while it waits)

```bash
cd /tmp/claudio-e2e && "$CLAUDE_BIN" -p --model haiku --mcp-config mcp.json --strict-mcp-config --allowedTools mcp__claudio__ask_question --disallowedTools AskUserQuestion "Ask me, with the claudio ask_question tool, which color I prefer (options Red, Blue), with a one-sentence summary. Then print exactly the answer you got." | tee run1.txt
```

In a second shell, once a card is open:

```bash
ID=$(curl -s "http://192.168.1.1:4610/api/questions?status=open" | jq '.[] | select(.machine=="pc-e2e") | .id' | tail -1)
sleep 150
curl -s -XPOST "http://192.168.1.1:4610/api/questions/$ID/answer" -d '{"selected":["Blue"],"note":"navy","source":"app"}'
```

Expected: `run1.txt` names Blue and the note "navy". The 150 s sleep checks that the call outlives the 2-minute mark.

- [ ] **Step 3: Kill and resume.**
  1. Start the Step 2 command again with a new question ("which size?" with options S and L) and kill `claude` while it waits.
  2. Answer the card with `curl`.
  3. Run `"$CLAUDE_BIN" -p --resume <session id> --model haiku --mcp-config mcp.json --strict-mcp-config --allowedTools mcp__claudio__ask_question "Continue."`. Get the session id from the JSONL file under `~/.claude/projects/-tmp-claudio-e2e/`.

  Expected: Claude calls `ask_question` again, gets the stored answer at once, and `/api/questions?status=open` shows no duplicate card. If Claude doesn't call it again by itself, record that in `docs/e2e.md`. It means the skill text (Task 12) has to say it explicitly.

- [ ] **Step 4: Interactive session and a terminal answer.**
  1. In tmux, run `tmux new-session -d -s claudio-e2e -c /tmp/claudio-e2e`, then start `"$CLAUDE_BIN" --model haiku --mcp-config mcp.json --strict-mcp-config` in it with `send-keys`.
  2. Ask it the same color question.
  3. After 3 minutes, type into the pane "I answer in the terminal: Red", and watch with `tmux capture-pane -p`.

  Expected: Claude calls `record_answer`, the card shows `source: terminal`, and the pending `ask_question` resolves with Red.

  If the pane shows "Login expired", ask the user to run `/login` in that pane. Don't log in for them.

- [ ] **Step 5: Record the results** in `docs/e2e.md`: the date, the `claude --version`, and what each of Steps 2–4 printed. Clean up with `tmux kill-session -t claudio-e2e`.

- [ ] **Commit**

```bash
git add docs/e2e.md
git commit -m "Record M1 end-to-end results with real Claude Code sessions"
```

---

### Task 10: iOS app package, core tests and xtool build

**Files:**
- Create: `ios/Package.swift`, `ios/xtool.yml`, `ios/Info.plist`, `ios/build.sh`, `ios/README.md`
- Create: `ios/Sources/ClaudioCore/Models.swift`, `AnswerDraft.swift`, `AnswerSummary.swift`
- Create: `ios/Sources/Claudio/APIClient.swift`, `InboxStore.swift`, `ClaudioApp.swift`, `AppEntry.swift`, `InboxView.swift`, `QuestionDetailView.swift`, `SettingsView.swift`
- Test: `ios/Tests/ClaudioCoreTests/ClaudioCoreTests.swift`

- [ ] **Step 1: Write the package files**

`ios/Package.swift`:

```swift
// swift-tools-version: 6.0
// Claudio's iOS app as a Swift package, built on the PC with xtool (see ios/README.md).
// ClaudioCore is plain Foundation (models, answer rules). Its tests run anywhere:
// on Linux, `CLAUDIO_CORE_ONLY=1 swift test` leaves out the SwiftUI target.
import PackageDescription

let coreOnly = Context.environment["CLAUDIO_CORE_ONLY"] != nil

var products: [Product] = []
var targets: [Target] = [
    .target(name: "ClaudioCore"),
    .testTarget(name: "ClaudioCoreTests", dependencies: ["ClaudioCore"]),
]
if !coreOnly {
    products.append(.library(name: "Claudio", targets: ["Claudio"]))
    targets.append(.target(name: "Claudio", dependencies: ["ClaudioCore"]))
}

let package = Package(
    name: "Claudio",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: products,
    targets: targets
)
```

`ios/xtool.yml`:

```yaml
version: 1
bundleID: com.grillermo.claudio
infoPath: Info.plist
```

`ios/Info.plist`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDisplayName</key>
	<string>Claudio</string>
	<key>CFBundleShortVersionString</key>
	<string>0.1.0</string>
	<key>CFBundleVersion</key>
	<string>1</string>
	<key>NSLocalNetworkUsageDescription</key>
	<string>Claudio talks to your inbox server on the home network.</string>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsLocalNetworking</key>
		<true/>
		<key>NSAllowsArbitraryLoads</key>
		<true/>
	</dict>
	<key>UILaunchScreen</key>
	<dict/>
</dict>
</plist>
```

`ios/build.sh` (mode 755):

```bash
#!/usr/bin/env bash
# Build Claudio for iOS with xtool (works on Linux). Writes xtool/Claudio.app.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=/dev/null
[ -f "$HOME/.local/share/swiftly/env.sh" ] && . "$HOME/.local/share/swiftly/env.sh"
export PATH="$HOME/.local/bin:$PATH"
cd "$here"
xtool dev build "$@"
```

`ios/README.md`:

```markdown
# Claudio iOS app

The code is a Swift package (`Package.swift`):

- `Sources/ClaudioCore`: models and answer rules, plain Foundation.
- `Sources/Claudio`: the SwiftUI app, `@main` included.

## Build and test

- **Core tests, any machine** (on Linux, the env var leaves the SwiftUI target out):

  ```bash
  CLAUDIO_CORE_ONLY=1 swift test
  ```

- **iOS build check on the PC:** `./build.sh` runs `xtool dev build` and writes `xtool/Claudio.app`.
- **Release install on the phone** (Mac only): `./deploy` from the repo root.
  - It needs `project.yml`, generated with `xcodegen`.
  - It needs `Config/Local.xcconfig`, which holds `DEVELOPMENT_TEAM` and is gitignored.
  - Set up from the `ios-ota-deploy` skill.

The server URL is set on the app's Settings tab (default `http://192.168.1.1:4610`).
```

- [ ] **Step 2: Write the failing core tests** in `ios/Tests/ClaudioCoreTests/ClaudioCoreTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Test func decodesServerQuestion() throws {
    let json = """
    {"id":3,"session_id":"ab","machine":"pc","cwd":"/home/u/c/claudio","project":"claudio",
     "question":"Which color?","header":"Color","options":[{"label":"Red"},{"label":"Blue","description":"calm"}],
     "multi_select":false,"summary":"s","attention":"silent","status":"answered","stale":false,
     "answer":{"selected":["Blue"],"source":"terminal"},
     "created_at":"2026-12-20T12:00:00.123456789-06:00","answered_at":"2026-12-20T12:05:00Z"}
    """
    let q = try JSON.decoder.decode(Question.self, from: Data(json.utf8))
    #expect(q.label == "claudio · pc")
    #expect(q.answer?.selected == ["Blue"])
    #expect(q.options[1].description == "calm")
    #expect(q.answeredAt != nil)
}

@Test func singleSelectReplacesChoice() {
    var d = AnswerDraft()
    d.toggle("Red", multiSelect: false)
    d.toggle("Blue", multiSelect: false)
    #expect(d.selected == ["Blue"])
}

@Test func multiSelectKeepsCardOrderAndTrims() {
    let q = Question(id: 1, sessionId: "s", machine: "pc", cwd: "/c/x", project: "x", question: "?", header: "H",
                     options: [.init(label: "S"), .init(label: "M"), .init(label: "L")], multiSelect: true,
                     summary: "", attention: "silent", status: "open", stale: false, answer: nil,
                     createdAt: .now, answeredAt: nil)
    var d = AnswerDraft()
    d.toggle("L", multiSelect: true)
    d.toggle("S", multiSelect: true)
    d.note = "  "
    let a = d.answer(for: q)
    #expect(a.selected == ["S", "L"])
    #expect(a.note == nil)
    #expect(a.source == "app")
}

@Test func needsAnOptionOrText() {
    var d = AnswerDraft()
    #expect(!d.canSend)
    d.text = "   "
    #expect(!d.canSend)
    d.text = "green"
    #expect(d.canSend)
}

@Test func encodesAnswerSnakeCase() throws {
    let data = try JSON.encoder.encode(Answer(selected: ["A"], note: nil, text: nil, source: "app"))
    let s = String(decoding: data, as: UTF8.self)
    #expect(s.contains("\"selected\""))
    #expect(!s.contains("note"))
}
```

- [ ] **Step 3: Run them to see them fail**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: a build error, `no such module 'ClaudioCore'` or missing types.

- [ ] **Step 4: Write the core**

`ios/Sources/ClaudioCore/Models.swift`:

```swift
import Foundation

/// Mirrors claudio-server's JSON (internal/model/model.go). Keys are snake_case on the wire.
public struct Option: Codable, Hashable, Sendable {
    public var label: String
    public var description: String?

    public init(label: String, description: String? = nil) {
        self.label = label
        self.description = description
    }
}

public struct Answer: Codable, Hashable, Sendable {
    public var selected: [String]?
    public var note: String?
    public var text: String?
    public var source: String

    public init(selected: [String]?, note: String?, text: String?, source: String) {
        self.selected = selected
        self.note = note
        self.text = text
        self.source = source
    }
}

public struct Question: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var sessionId: String
    public var machine: String
    public var cwd: String
    public var project: String
    public var question: String
    public var header: String
    public var options: [Option]
    public var multiSelect: Bool
    public var summary: String
    public var attention: String
    public var status: String
    public var stale: Bool
    public var answer: Answer?
    public var createdAt: Date
    public var answeredAt: Date?

    public init(id: Int64, sessionId: String, machine: String, cwd: String, project: String, question: String,
                header: String, options: [Option], multiSelect: Bool, summary: String, attention: String,
                status: String, stale: Bool, answer: Answer?, createdAt: Date, answeredAt: Date?) {
        self.id = id; self.sessionId = sessionId; self.machine = machine; self.cwd = cwd; self.project = project
        self.question = question; self.header = header; self.options = options; self.multiSelect = multiSelect
        self.summary = summary; self.attention = attention; self.status = status; self.stale = stale
        self.answer = answer; self.createdAt = createdAt; self.answeredAt = answeredAt
    }

    public var isOpen: Bool { status == "open" }
    /// "claudio · pc"
    public var label: String { "\(project) · \(machine)" }
}

public struct ServerEvent: Codable, Sendable {
    public var type: String
    public var question: Question
}

public enum JSON {
    public static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            if let date = parseDate(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "bad date \(s)"))
        }
        return d
    }()

    public static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        return e
    }()

    /// Go writes RFC 3339 with nanoseconds ("2026-12-20T12:00:00.123456789Z") or without.
    public static func parseDate(_ s: String) -> Date? {
        let withFraction = ISO8601DateFormatter()
        withFraction.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = withFraction.date(from: s) { return d }
        return ISO8601DateFormatter().date(from: s)
    }
}
```

`ios/Sources/ClaudioCore/AnswerDraft.swift`:

```swift
import Foundation

/// What the user is composing on a card, and the rules for sending it.
/// Matches the server's validation in internal/store/store.go.
public struct AnswerDraft: Equatable {
    public var selected: Set<String> = []
    public var note = ""
    public var text = ""

    public init() {}

    public mutating func toggle(_ label: String, multiSelect: Bool) {
        if selected.contains(label) {
            selected.remove(label)
        } else if multiSelect {
            selected.insert(label)
        } else {
            selected = [label]
        }
    }

    public var canSend: Bool {
        !selected.isEmpty || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// The answer to POST, with options in the card's order.
    public func answer(for question: Question) -> Answer {
        let ordered = question.options.map(\.label).filter(selected.contains)
        func clean(_ s: String) -> String? {
            let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? nil : t
        }
        return Answer(selected: ordered.isEmpty ? nil : ordered, note: clean(note), text: clean(text), source: "app")
    }
}
```

`ios/Sources/ClaudioCore/AnswerSummary.swift`:

```swift
import Foundation

public enum AnswerSummary {
    /// One line for lists: "Blue · note: darker · via app".
    public static func text(_ a: Answer) -> String {
        var parts: [String] = []
        if let s = a.selected, !s.isEmpty { parts.append(s.joined(separator: ", ")) }
        if let t = a.text { parts.append("“\(t)”") }
        if let n = a.note { parts.append("note: \(n)") }
        parts.append("via \(a.source)")
        return parts.joined(separator: " · ")
    }
}
```

- [ ] **Step 5: Run the core tests**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: `Test run with 5 tests in 0 suites passed`.

- [ ] **Step 6: Write the app.**

`ios/Sources/Claudio/APIClient.swift`:

```swift
import Foundation
import ClaudioCore

enum AnswerResult: Sendable {
    case saved(Question)
    /// Someone answered first (usually the terminal); this is the stored answer.
    case alreadyAnswered(Question)
}

struct APIError: LocalizedError {
    var message: String
    var errorDescription: String? { message }
}

/// HTTP and WebSocket access to claudio-server.
struct APIClient: Sendable {
    var baseURL: URL

    func questions(status: String) async throws -> [Question] {
        var comps = URLComponents(url: baseURL.appending(path: "api/questions"), resolvingAgainstBaseURL: false)!
        comps.queryItems = [URLQueryItem(name: "status", value: status)]
        let (data, response) = try await URLSession.shared.data(from: comps.url!)
        try check(response, data)
        return try JSON.decoder.decode([Question].self, from: data)
    }

    func answer(_ id: Int64, _ answer: Answer) async throws -> AnswerResult {
        var req = URLRequest(url: baseURL.appending(path: "api/questions/\(id)/answer"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(answer)
        let (data, response) = try await URLSession.shared.data(for: req)
        if (response as? HTTPURLResponse)?.statusCode == 409 {
            return .alreadyAnswered(try JSON.decoder.decode(Question.self, from: data))
        }
        try check(response, data)
        return .saved(try JSON.decoder.decode(Question.self, from: data))
    }

    /// Streams server events until the socket closes or fails.
    func events() -> AsyncThrowingStream<ServerEvent, Error> {
        var comps = URLComponents(url: baseURL.appending(path: "ws"), resolvingAgainstBaseURL: false)!
        comps.scheme = comps.scheme == "https" ? "wss" : "ws"
        let task = URLSession.shared.webSocketTask(with: comps.url!)
        return AsyncThrowingStream { continuation in
            task.resume()
            let reader = Task {
                do {
                    while true {
                        let message = try await task.receive()
                        let data: Data
                        switch message {
                        case .string(let s): data = Data(s.utf8)
                        case .data(let d): data = d
                        @unknown default: continue
                        }
                        continuation.yield(try JSON.decoder.decode(ServerEvent.self, from: data))
                    }
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in
                reader.cancel()
                task.cancel(with: .goingAway, reason: nil)
            }
        }
    }

    private func check(_ response: URLResponse, _ data: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw APIError(message: "no HTTP response") }
        guard (200..<300).contains(http.statusCode) else {
            let body = String(data: data, encoding: .utf8) ?? ""
            throw APIError(message: "server \(http.statusCode): \(body)")
        }
    }
}
```

`ios/Sources/Claudio/InboxStore.swift`:

```swift
import Foundation
import ClaudioCore
import Observation

/// The app's state: open and answered cards, kept in sync over the WebSocket.
/// Everything is refetched on every (re)connect, so a missed event heals itself.
@MainActor @Observable
final class InboxStore {
    var open: [Question] = []
    var answered: [Question] = []
    var connected = false
    var lastError: String?
    var serverURL: URL

    init(serverURL: URL) {
        self.serverURL = serverURL
    }

    private var client: APIClient { APIClient(baseURL: serverURL) }

    /// Runs until the task is cancelled: fetch everything, follow events, reconnect after 2 s.
    func run() async {
        while !Task.isCancelled {
            do {
                try await refresh()
                connected = true
                for try await event in client.events() {
                    apply(event.question)
                }
            } catch {
                lastError = error.localizedDescription
            }
            connected = false
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func refresh() async throws {
        async let o = client.questions(status: "open")
        async let a = client.questions(status: "answered")
        (open, answered) = try await (o, a)
        lastError = nil
    }

    func send(_ draft: AnswerDraft, for question: Question) async throws -> AnswerResult {
        let result = try await client.answer(question.id, draft.answer(for: question))
        switch result {
        case .saved(let q), .alreadyAnswered(let q): apply(q)
        }
        return result
    }

    /// Puts a card in the right list.
    func apply(_ q: Question) {
        open.removeAll { $0.id == q.id }
        answered.removeAll { $0.id == q.id }
        if q.isOpen {
            open.append(q)
            open.sort { $0.id < $1.id }
        } else {
            answered.insert(q, at: 0)
            answered.sort { ($0.answeredAt ?? .distantPast) > ($1.answeredAt ?? .distantPast) }
        }
    }
}
```

`ios/Sources/Claudio/ClaudioApp.swift`:

```swift
import SwiftUI
import ClaudioCore

public struct ClaudioRootView: View {
    @AppStorage("serverURL") private var serverURL = "http://192.168.1.1:4610"
    @State private var store: InboxStore?

    public init() {}

    public var body: some View {
        Group {
            if let store {
                InboxView().environment(store)
                    .task(id: serverURL) { await store.run() }
            } else {
                ProgressView()
            }
        }
        .onAppear { makeStore() }
        .onChange(of: serverURL) { makeStore() }
    }

    private func makeStore() {
        guard let url = URL(string: serverURL) else { return }
        if let store {
            store.serverURL = url
        } else {
            store = InboxStore(serverURL: url)
        }
    }
}
```

`ios/Sources/Claudio/AppEntry.swift`:

```swift
import SwiftUI

// xtool builds the app from the library product; this is its entry point.
@main
struct ClaudioApp: App {
    var body: some Scene {
        WindowGroup { ClaudioRootView() }
    }
}
```

`ios/Sources/Claudio/InboxView.swift`:

```swift
import SwiftUI
import ClaudioCore

struct InboxView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        TabView {
            Tab("Open", systemImage: "tray") {
                NavigationStack {
                    QuestionList(questions: store.open, empty: "No open questions")
                        .navigationTitle("Inbox")
                        .toolbar { ConnectionBadge(connected: store.connected) }
                }
            }
            .badge(store.open.count)
            Tab("Answered", systemImage: "checkmark.circle") {
                NavigationStack {
                    QuestionList(questions: store.answered, empty: "Nothing answered yet")
                        .navigationTitle("Answered")
                }
            }
            Tab("Settings", systemImage: "gear") {
                NavigationStack { SettingsView() }
            }
        }
        .onChange(of: scenePhase) {
            if scenePhase == .active { Task { try? await store.refresh() } }
        }
    }
}

struct QuestionList: View {
    var questions: [Question]
    var empty: String

    var body: some View {
        List(questions) { q in
            NavigationLink(value: q) { QuestionRow(question: q) }
        }
        .overlay { if questions.isEmpty { ContentUnavailableView(empty, systemImage: "tray") } }
        .navigationDestination(for: Question.self) { QuestionDetailView(question: $0) }
    }
}

struct QuestionRow: View {
    var question: Question

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(question.header).font(.caption.bold())
                Text(question.label).font(.caption).foregroundStyle(.secondary)
                if question.stale {
                    Text("session gone").font(.caption2).padding(.horizontal, 4)
                        .background(.orange.opacity(0.2), in: .capsule)
                }
            }
            Text(question.question).lineLimit(2)
            if let a = question.answer {
                Text(AnswerSummary.text(a)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }
}

struct ConnectionBadge: View {
    var connected: Bool
    var body: some View {
        Image(systemName: connected ? "wifi" : "wifi.slash")
            .foregroundStyle(connected ? .green : .red)
            .accessibilityLabel(connected ? "Connected" : "Disconnected")
    }
}

```

`ios/Sources/Claudio/QuestionDetailView.swift`:

```swift
import SwiftUI
import ClaudioCore

struct QuestionDetailView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    var question: Question
    @State private var draft = AnswerDraft()
    @State private var sending = false
    @State private var alert: String?

    /// The live copy, so an answer from the terminal shows up while this screen is open.
    private var current: Question {
        store.open.first { $0.id == question.id } ?? store.answered.first { $0.id == question.id } ?? question
    }

    var body: some View {
        Form {
            Section {
                Text(current.question).font(.headline)
                Text(current.label).font(.caption).foregroundStyle(.secondary)
                if current.stale {
                    Label("The asking session stopped sending heartbeats. You can still answer; it gets the answer if resumed.", systemImage: "exclamationmark.triangle")
                        .font(.caption).foregroundStyle(.orange)
                }
            }
            if !current.summary.isEmpty {
                Section("Context") { Text(current.summary) }
            }
            if let a = current.answer {
                Section("Answer") { Text(AnswerSummary.text(a)) }
            } else {
                if !current.options.isEmpty {
                    Section(current.multiSelect ? "Choose any" : "Choose one") {
                        ForEach(current.options, id: \.label) { option in
                            Button {
                                draft.toggle(option.label, multiSelect: current.multiSelect)
                            } label: {
                                HStack {
                                    VStack(alignment: .leading) {
                                        Text(option.label)
                                        if let d = option.description {
                                            Text(d).font(.caption).foregroundStyle(.secondary)
                                        }
                                    }
                                    Spacer()
                                    if draft.selected.contains(option.label) {
                                        Image(systemName: "checkmark").foregroundStyle(.tint)
                                    }
                                }
                            }
                            .foregroundStyle(.primary)
                        }
                    }
                    Section("Note (optional)") {
                        TextField("Add a comment to your choice", text: $draft.note, axis: .vertical)
                    }
                }
                Section(current.options.isEmpty ? "Your answer" : "Or answer in your own words") {
                    TextField("Free text", text: $draft.text, axis: .vertical)
                }
                Section {
                    Button(sending ? "Sending…" : "Send answer") { Task { await send() } }
                        .disabled(!draft.canSend || sending)
                }
            }
        }
        .navigationTitle(current.header)
        .alert(alert ?? "", isPresented: Binding(get: { alert != nil }, set: { if !$0 { alert = nil } })) {
            Button("OK") { dismiss() }
        }
    }

    private func send() async {
        sending = true
        defer { sending = false }
        do {
            switch try await store.send(draft, for: current) {
            case .saved: dismiss()
            case .alreadyAnswered(let q):
                alert = "Already answered (\(q.answer.map(AnswerSummary.text) ?? "")). Your answer was not sent."
            }
        } catch {
            alert = error.localizedDescription
        }
    }
}
```

`ios/Sources/Claudio/SettingsView.swift`:

```swift
import SwiftUI
import ClaudioCore

struct SettingsView: View {
    @AppStorage("serverURL") private var serverURL = "http://192.168.1.1:4610"
    @Environment(InboxStore.self) private var store

    var body: some View {
        Form {
            Section("Server") {
                TextField("Server URL", text: $serverURL)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    .keyboardType(.URL)
                    #endif
                LabeledContent("Status", value: store.connected ? "Connected" : "Disconnected")
                if let e = store.lastError {
                    Text(e).font(.caption).foregroundStyle(.red)
                }
            }
        }
        .navigationTitle("Settings")
    }
}
```

- [ ] **Step 7: Build for iOS on the PC**

```bash
chmod +x ios/build.sh && shellcheck ios/build.sh && ios/build.sh
```

Expected: `Build complete!` and `Wrote to .../ios/xtool/Claudio.app`.

- [ ] **Commit**

```bash
git add ios/Package.swift ios/xtool.yml ios/Info.plist ios/build.sh ios/README.md ios/Sources ios/Tests
git commit -m "Add Claudio iOS app: inbox, answer screen, settings"
```

---

### Task 11: Xcode project, `./deploy`, and the first round trip on the phone

**Prerequisite (user, on developer.apple.com):**
- Register the App ID `com.grillermo.claudio` for team Q3WS4MWCW3.
- Enable Push Notifications on it now, so M2 doesn't need a new profile.

Ask the user to do this and wait for their confirmation; agents can't do it.

**Files:**
- Create: `ios/project.yml`, `ios/App/Linked.swift`, `ios/Config/Claudio.xcconfig`
- Create, from the skill's templates: `deploy` and `scripts/deploy/*.rb`, at the repo root

- [ ] **Step 1: Write the Xcode project spec**

`ios/project.yml`:

```yaml
# Xcode project for ./deploy (ad hoc builds on a Mac) and, in M4, the macOS app.
# Generated: run `xcodegen` in ios/ after editing; Claudio.xcodeproj is not tracked.
# The code lives in the Swift package next to this file (Package.swift), which the
# PC builds with xtool. The app target only links the package's Claudio library,
# whose AppEntry.swift holds @main. The target is named ClaudioiOS so its module
# doesn't clash with the package's Claudio module; the app is still Claudio.app.
name: Claudio
options:
  deploymentTarget:
    iOS: "18.0"
packages:
  ClaudioPackage:
    path: .
targets:
  ClaudioiOS:
    type: application
    platform: iOS
    deploymentTarget: "18.0"
    sources:
      - App
    configFiles:
      Debug: Config/Claudio.xcconfig
      Release: Config/Claudio.xcconfig
    info:
      path: App/Info.plist
      properties:
        CFBundleDisplayName: Claudio
        CFBundleShortVersionString: $(MARKETING_VERSION)
        CFBundleVersion: $(CURRENT_PROJECT_VERSION)
        UILaunchScreen: {}
        NSLocalNetworkUsageDescription: Claudio talks to your inbox server on the home network.
        NSAppTransportSecurity:
          NSAllowsLocalNetworking: true
          NSAllowsArbitraryLoads: true
        ClaudioOTAManifestURL: $(CLAUDIO_OTA_MANIFEST_URL)
    dependencies:
      - package: ClaudioPackage
        product: Claudio
    settings:
      base:
        CODE_SIGN_STYLE: Automatic
        PRODUCT_NAME: Claudio
        PRODUCT_MODULE_NAME: ClaudioiOS
        MARKETING_VERSION: "0.1.0"
        CURRENT_PROJECT_VERSION: "1"
        TARGETED_DEVICE_FAMILY: "1,2"
        SWIFT_VERSION: "6.0"
schemes:
  Claudio:
    build:
      targets:
        ClaudioiOS: all
    archive:
      config: Release
```

`ios/App/Linked.swift`:

```swift
// The app's code, @main included, is in the Claudio library of the Swift package
// (Sources/Claudio). This file exists because an Xcode target needs a source file.
import Claudio
```

`ios/Config/Claudio.xcconfig`:

```text
// Settings that identify whoever builds and signs the app. These defaults keep a
// fresh clone building; Config/Local.xcconfig (gitignored) overrides them.
CLAUDIO_BUNDLE_ID = com.grillermo.claudio
DEVELOPMENT_TEAM =
PRODUCT_BUNDLE_IDENTIFIER = $(CLAUDIO_BUNDLE_ID)

// ./deploy passes the OTA manifest URL on the xcodebuild command line (an xcconfig
// reads the // in a URL as a comment). Other builds leave it empty.
CLAUDIO_OTA_MANIFEST_URL =

#include? "Local.xcconfig"
```

`ios/App/Info.plist` is generated by XcodeGen from `info.properties`. Run `xcodegen` once on immunemac and commit the generated plist.

- [ ] **Step 2: Build check on immunemac**

```bash
command ssh immunemac 'export PATH=/opt/homebrew/bin:$PATH; cd ~/c/claudio/ios && xcodegen -q && xcodebuild -project Claudio.xcodeproj -scheme Claudio -destination generic/platform=iOS CODE_SIGNING_ALLOWED=NO build 2>&1 | tail -1'
```

Expected: `** BUILD SUCCEEDED **`.

- [ ] **Step 3: Set up `./deploy`** by following the `ios-ota-deploy` skill (`~/.claude/skills/ios-ota-deploy/SKILL.md`) with these values:
  - `App=Claudio`, `app=claudio`, `APP=CLAUDIO`
  - `SCHEME=Claudio`, `PROJECT=ios/Claudio.xcodeproj`
  - `GIT_REMOTE=github`
  - `Config/Local.xcconfig` → `ios/Config/Local.xcconfig`, with `DEVELOPMENT_TEAM = Q3WS4MWCW3`
  - The project is generated, so `build` runs `xcodegen` in `ios/` first, and the version bump edits `ios/project.yml` (`MARKETING_VERSION`, `CURRENT_PROJECT_VERSION`).
  - Wire the quick-action Swift files into `ios/Sources/Claudio`.
  - Skip `ICON_SOURCE` until an icon exists, or render one with `rsvg-convert` from a simple SVG.
  - Run the skill's step 8 checks.
- [ ] **Step 4: Ask the user before the one real `./deploy`** (it commits, tags, pushes and publishes). Once they approve, run it on immunemac and send the ntfy install notification the skill describes.
- [ ] **Step 5: Manual round trip on the phone.**
  1. Install from the install page, open the app, and allow local network access.
  2. Run the Task 9 Step 2 command on the PC.
  3. On the phone: the card shows `claudio-e2e · pc-e2e` (folder · machine) with the summary.
  4. Pick Blue, add a note, and send.
  5. The PC run prints the answer, and the card moves to the Answered tab.
  6. Repeat with a free-text answer, then once while the phone is on cellular with WARP on.

  Record the results in `docs/e2e.md`.

- [ ] **Commit**

```bash
git add ios/project.yml ios/App ios/Config/Claudio.xcconfig deploy scripts/deploy docs/e2e.md .gitignore
git commit -m "Add Xcode project and OTA deploy for the Claudio app"
```

---

### Task 12: Register the proxy everywhere, then switch sessions to the inbox

Only start this after Tasks 9 and 11 pass. It changes every Claude Code session on every machine.

**Files (repo `~/c/agents-configs`):**
- Modify: `install.sh` (MCP registration plus the AskUserQuestion deny)
- Modify: `skills/brainstorming/SKILL.md` (lines 85–87)
- Modify: `skills/compound-refresh/SKILL.md` (lines 36 and 322)
- Modify: `CLAUDE.md` (document it)

- [ ] **Step 1: Register the MCP server.** In `install.sh`, next to `add_mcp file_server ...` (around line 871), add:

```bash
# claudio: the inbox proxy, built into ~/.local/bin by ~/c/claudio/activate.
# Skipped on machines where it hasn't been built yet.
if [ -x "$HOME/.local/bin/claudio-proxy" ]; then
  add_mcp claudio --scope user claudio -- "$HOME/.local/bin/claudio-proxy"
else
  echo "claudio: skipped (no ~/.local/bin/claudio-proxy; run ~/c/claudio/activate)"
fi
```

`add_mcp` (line 860) takes the name first, then the arguments for `claude mcp add`, and skips a server that's already registered.

- [ ] **Step 2: Deny AskUserQuestion.** Add this function after `register_env_guard` (around line 471), and call it right after the `register_env_guard` call at the bottom of the file:

```bash
# Send session questions to the claudio inbox: deny the built-in AskUserQuestion,
# but only where claudio-proxy is built, so other machines keep terminal questions.
# Merged into settings.json; re-running adds nothing twice.
register_claudio_inbox() {
  local settings="$claude_dir/settings.json"
  if [ ! -x "$HOME/.local/bin/claudio-proxy" ]; then
    echo "claudio inbox: skipped (no ~/.local/bin/claudio-proxy)"
    return 0
  fi
  if ! command -v jq >/dev/null 2>&1; then
    echo "claudio inbox: skipped (jq not installed)"
    return 0
  fi
  [ -f "$settings" ] || echo '{}' >"$settings"
  local tmp
  tmp=$(mktemp)
  jq '.permissions.deny = ((.permissions.deny // []) + (["AskUserQuestion"] - (.permissions.deny // [])))' \
    "$settings" >"$tmp"
  if cmp -s <(jq -S . "$tmp") <(jq -S . "$settings"); then
    rm "$tmp"
    echo "claudio inbox: already set in settings.json"
  else
    mv "$tmp" "$settings"
    echo "claudio inbox: AskUserQuestion denied in settings.json"
  fi
}
```

Then add a case to `tests/install.test.sh`, in the same style as its env-guard case:
- With a fake `$HOME/.local/bin/claudio-proxy` present, running `install.sh` twice leaves `"AskUserQuestion"` in `.permissions.deny` exactly once.
- With the proxy absent, it isn't added.

- [ ] **Step 3: Point the skills at the inbox.**
  - In `skills/brainstorming/SKILL.md`, replace "Where the AskUserQuestion tool is available, use it to render the options." with:

    "Ask with the `ask_question` tool (claudio inbox). Pass a 2–4 sentence summary of the current step and `attention: silent` unless told otherwise. Fall back to AskUserQuestion only when `ask_question` isn't available."

    Replace "batch up to 4 multiple-choice questions in a single AskUserQuestion call" with "batch up to 4 multiple-choice questions in a single `ask_question` call".
  - In `skills/compound-refresh/SKILL.md`, both places: replace "(`AskUserQuestion` in Claude Code, …)" with "(`ask_question` from the claudio inbox in Claude Code, `AskUserQuestion` if that tool is missing, …)".

- [ ] **Step 4: Test and apply on the PC**

```bash
cd ~/c/agents-configs && sh tests/install.test.sh && ./activate
claude mcp list | grep claudio
jq '.permissions.deny' ~/.claude/settings.json | grep AskUserQuestion
```

Expected: the tests pass, `claudio: ... claudio-proxy - ✓ Connected`, and the deny is listed once.

- [ ] **Step 5: Live check.**
  1. Start a new interactive session in any repo and ask it to brainstorm something trivial.
  2. Its first question shows up as a card in the app.
  3. Answer it there, and the session continues.
  4. Do the same on the MacBook Pro after git-sync and `./activate` have run there.

- [ ] **Step 6: Commit in `~/c/agents-configs`**

```bash
cd ~/c/agents-configs
git add install.sh tests/install.test.sh skills/brainstorming/SKILL.md skills/compound-refresh/SKILL.md CLAUDE.md
git commit -m "Route session questions to the claudio inbox"
```

**Rollback:** remove `AskUserQuestion` from `.permissions.deny` in `~/.claude/settings.json`, run `claude mcp remove claudio -s user`, and revert this commit with a new commit.

---

### Task 13: Final verification

- [ ] **Step 1: Run every check**

```bash
cd ~/c/claudio && go vet ./... && go test -race ./...
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
ios/build.sh
curl -s http://192.168.1.1:4610/health
```

Expected: everything passes, and the health check returns `{"ok":true}`.

- [ ] **Step 2: Check the M1 definition of done** against the spec:
  - A question from a PC session shows up on the phone, and answering it unblocks the session. (Task 9 Step 2 and Task 11 Step 5)
  - A terminal answer races the app, and the first answer wins. (Task 9 Step 4, plus the store and proxy tests)
  - After a session is killed, asking again picks up the stored answer. (Task 9 Step 3)
  - A card shows "session gone" after 2 minutes without a heartbeat, and you can still answer it. (Store test, plus the app badge)
  - Every session on the PC and the MacBook Pro uses the inbox. (Task 12 Step 5)
- [ ] **Step 3: Update the spec.** In `docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md`, add a short "M1 delivered" note that lists this plan's four deviations, then commit it.

- [ ] **Commit**

```bash
git add docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md
git commit -m "Note M1 delivery and deviations in the inbox spec"
```
