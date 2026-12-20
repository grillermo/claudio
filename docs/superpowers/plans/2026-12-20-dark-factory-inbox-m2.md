# Dark Factory Inbox — M2 (APNs Notifications) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Questions sent to Claudio trigger real APNs pushes to the user's iPhone matching each question's `attention` level (`silent`, `badge`, or `buzz`), keep the Home Screen icon badge synced with the open count, and deep-link straight to the tapped question card.

**Architecture:**
- **claudio-server** stores iOS device tokens (`token`, `environment`, `platform`) in SQLite and sends pushes directly to Apple APNs over HTTP/2 using `sideshow/apns2` and a single `.p8` team key, routing each device to APNs sandbox or production according to its registered `environment`.
- **Attention mapping:**
  - `silent` (default): no push notification (card appears over WebSocket / on refresh).
  - `badge`: silent badge-only push (`aps.badge = openCount`, no alert or sound) to update the Home Screen icon badge.
  - `buzz`: full alert push (`title = header`, `subtitle = "project · machine"`, `body = question`, `badge = openCount`, `sound = "default"`, custom `question_id = id`).
  - On answer (`POST /api/questions/{id}/answer`): silent badge-update push so the Home Screen badge drops when answered from the terminal or another device.
- **Claudio iOS app** adds the `aps-environment` entitlement (`development` for Debug, `production` for Release/OTA), requests notification permission, registers its hex device token with `POST /api/devices`, keeps the app icon badge synced with `store.open.count`, and deep-links to `QuestionDetailView` when a notification is tapped.

**Tech Stack:**
- Go 1.27: `github.com/sideshow/apns2` v0.25.0, `modernc.org/sqlite`, `net/http`.
- Swift 6 / SwiftUI / `UserNotifications` on iOS 18, with Swift Testing (`ClaudioCoreTests` runnable on Linux via `CLAUDIO_CORE_ONLY=1 swift test`).
- XcodeGen + `./deploy` on `immunemac`; `xtool` build check on PC.

**Spec:** `docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md` (approved 2026-12-20, M1 delivered 2026-12-20).

---

## File Map

| Path | Responsibility |
|---|---|
| `internal/model/model.go` | Add `Device` struct (`Token`, `Environment`, `Platform`) |
| `internal/store/store.go`, `store_test.go` | `devices` table, `RegisterDevice`, `ListDevices`, `DeleteDevice`, `OpenCount` |
| `internal/push/apns.go`, `apns_test.go` | APNs payload builder, dual sandbox/production sender, invalid-token pruning |
| `internal/api/api.go`, `api_test.go` | `POST /api/devices`, `DELETE /api/devices/{token}`, async push hooks on ask & answer |
| `cmd/claudio-server/main.go`, `serve` | Load APNs config from env (`.env` on Mac Mini), wire `push.Service` into `api.Server` |
| `ios/Sources/ClaudioCore/PushPayload.swift`, `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift` | Foundation-only `question_id` parser + `DeviceRegistration` wire model |
| `ios/App/Claudio.entitlements`, `ios/project.yml` | `aps-environment` entitlement (`development` in Debug, `production` in Release) |
| `ios/Sources/Claudio/APIClient.swift` | `registerDevice(_:)` HTTP client method |
| `ios/Sources/Claudio/PushManager.swift` | Notification permission, APNs token registration, `UNUserNotificationCenterDelegate` |
| `ios/Sources/Claudio/InboxStore.swift`, `ClaudioApp.swift`, `InboxView.swift`, `SettingsView.swift`, `AppEntry.swift` | Token sync on URL change, badge sync, notification deep-link navigation, push status in Settings |

Run all Go commands from the repo root.

---

### Task 1: Device model and SQLite `devices` store (TDD)

**Files:**
- Modify: `internal/model/model.go`
- Modify: `internal/store/store.go`
- Modify: `internal/store/store_test.go`

- [ ] **Step 1: Add `Device` to `internal/model/model.go`**

Append to `internal/model/model.go`:

```go
// Device is an APNs-registered client device.
type Device struct {
	Token       string `json:"token"`
	Environment string `json:"environment"` // "sandbox" or "production"
	Platform    string `json:"platform"`    // "ios" or "macos"
}
```

- [ ] **Step 2: Write failing store tests in `internal/store/store_test.go`**

Append to `internal/store/store_test.go`:

```go
func TestRegisterListAndDeleteDevices(t *testing.T) {
	s, _ := newStore(t)
	d := model.Device{Token: "deadbeef01", Environment: "production", Platform: "ios"}
	if err := s.RegisterDevice(d); err != nil {
		t.Fatal(err)
	}
	// Upsert updates environment without duplicating the token.
	d.Environment = "sandbox"
	if err := s.RegisterDevice(d); err != nil {
		t.Fatal(err)
	}
	devs, err := s.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].Token != "deadbeef01" || devs[0].Environment != "sandbox" || devs[0].Platform != "ios" {
		t.Fatalf("got %+v", devs)
	}
	if err := s.DeleteDevice("deadbeef01"); err != nil {
		t.Fatal(err)
	}
	devs, err = s.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 0 {
		t.Fatalf("want 0 devices after delete, got %+v", devs)
	}
}

func TestRegisterDeviceValidation(t *testing.T) {
	s, _ := newStore(t)
	bad := []model.Device{
		{Token: "", Environment: "production", Platform: "ios"},
		{Token: "abc", Environment: "staging", Platform: "ios"},
		{Token: "abc", Environment: "production", Platform: "android"},
	}
	for _, d := range bad {
		if err := s.RegisterDevice(d); !errors.Is(err, ErrInvalidDevice) {
			t.Errorf("device %+v: want ErrInvalidDevice, got %v", d, err)
		}
	}
}

func TestOpenCount(t *testing.T) {
	s, _ := newStore(t)
	n, err := s.OpenCount()
	if err != nil || n != 0 {
		t.Fatalf("want 0, got %d (%v)", n, err)
	}
	q1, _, _ := s.Ask(ask("s1", "Q1"))
	s.Ask(ask("s1", "Q2"))
	if n, err = s.OpenCount(); err != nil || n != 2 {
		t.Fatalf("want 2, got %d (%v)", n, err)
	}
	if _, err := s.Answer(q1[0].ID, model.Answer{Selected: []string{"Red"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if n, err = s.OpenCount(); err != nil || n != 1 {
		t.Fatalf("want 1, got %d (%v)", n, err)
	}
}
```

- [ ] **Step 3: Run tests to verify they fail**

```bash
go test ./internal/store/...
```

Expected: compile error (`undefined: ErrInvalidDevice`, `s.RegisterDevice`, `s.OpenCount`).

- [ ] **Step 4: Implement `devices` table and methods in `internal/store/store.go`**

1. Export `var ErrInvalidDevice = errors.New("invalid device")` next to `ErrInvalidAnswer`.
2. Add the `devices` table to `schema`:

```sql
CREATE TABLE IF NOT EXISTS devices (
	token TEXT PRIMARY KEY,
	environment TEXT NOT NULL,
	platform TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
```

3. Add methods to `*Store`:

```go
// RegisterDevice upserts a push device token.
func (s *Store) RegisterDevice(d model.Device) error {
	d.Token = strings.TrimSpace(d.Token)
	if d.Token == "" {
		return fmt.Errorf("%w: token required", ErrInvalidDevice)
	}
	if d.Environment != "sandbox" && d.Environment != "production" {
		return fmt.Errorf("%w: environment must be sandbox or production", ErrInvalidDevice)
	}
	if d.Platform != "ios" && d.Platform != "macos" {
		return fmt.Errorf("%w: platform must be ios or macos", ErrInvalidDevice)
	}
	now := s.Now().UnixMilli()
	_, err := s.db.Exec(`INSERT INTO devices(token, environment, platform, created_at, updated_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(token) DO UPDATE SET environment=excluded.environment, platform=excluded.platform, updated_at=excluded.updated_at`,
		d.Token, d.Environment, d.Platform, now, now)
	return err
}

// ListDevices returns all registered push devices.
func (s *Store) ListDevices() ([]model.Device, error) {
	rows, err := s.db.Query(`SELECT token, environment, platform FROM devices ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Device
	for rows.Next() {
		var d model.Device
		if err := rows.Scan(&d.Token, &d.Environment, &d.Platform); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDevice removes a push device token (e.g. when APNs reports it invalid).
func (s *Store) DeleteDevice(token string) error {
	_, err := s.db.Exec(`DELETE FROM devices WHERE token=?`, token)
	return err
}

// OpenCount returns the number of currently open questions.
func (s *Store) OpenCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM questions WHERE status='open'`).Scan(&n)
	return n, err
}
```

- [ ] **Step 5: Run tests**

```bash
go vet ./... && go test -count=1 -race ./internal/store/...
```

Expected: `ok claudio/internal/store` (all 10 tests pass).

- [ ] **Step 6: Commit**

```bash
git add internal/model/model.go internal/store/store.go internal/store/store_test.go
git commit -m "Add devices table and OpenCount to SQLite store"
```

---

### Task 2: APNs push sender package (TDD)

**Files:**
- Create: `internal/push/apns_test.go`
- Create: `internal/push/apns.go`

- [ ] **Step 1: Add `sideshow/apns2`**

```bash
go get github.com/sideshow/apns2@v0.25.0
```

- [ ] **Step 2: Write failing tests in `internal/push/apns_test.go`**

```go
package push

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/sideshow/apns2"
)

type recordedPush struct {
	env string
	n   *apns2.Notification
}

type fakeSender struct {
	sent      []recordedPush
	responses map[string]*apns2.Response // keyed by device token
}

func (f *fakeSender) Push(_ context.Context, env string, n *apns2.Notification) (*apns2.Response, error) {
	f.sent = append(f.sent, recordedPush{env: env, n: n})
	if r, ok := f.responses[n.DeviceToken]; ok {
		return r, nil
	}
	return &apns2.Response{StatusCode: http.StatusOK}, nil
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "push.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestBuildNotificationByAttention(t *testing.T) {
	q := model.Question{
		ID:        42,
		Project:   "claudio",
		Machine:   "pc",
		Header:    "Color",
		Question:  "Which color?",
		Attention: "silent",
	}
	if n := BuildQuestionNotification(q, 3, "com.grillermo.claudio"); n != nil {
		t.Fatalf("silent should produce nil notification, got %+v", n)
	}

	q.Attention = "badge"
	n := BuildQuestionNotification(q, 3, "com.grillermo.claudio")
	if n == nil || n.PushType != apns2.PushTypeAlert || n.Priority != apns2.PriorityLow {
		t.Fatalf("unexpected badge notification: %+v", n)
	}
	var body map[string]any
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps := body["aps"].(map[string]any)
	if int(aps["badge"].(float64)) != 3 || aps["alert"] != nil || aps["sound"] != nil {
		t.Fatalf("badge aps mismatch: %+v", aps)
	}

	q.Attention = "buzz"
	n = BuildQuestionNotification(q, 3, "com.grillermo.claudio")
	if n == nil || n.PushType != apns2.PushTypeAlert || n.Priority != apns2.PriorityHigh {
		t.Fatalf("unexpected buzz notification: %+v", n)
	}
	body = nil
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps = body["aps"].(map[string]any)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "Color" || alert["subtitle"] != "claudio · pc" || alert["body"] != "Which color?" {
		t.Fatalf("unexpected alert: %+v", alert)
	}
	if aps["sound"] != "default" || int(body["question_id"].(float64)) != 42 {
		t.Fatalf("unexpected buzz payload: %+v", body)
	}
}

func TestServiceRoutesByEnvironmentAndPrunesInvalidTokens(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-ok", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "sand-dead", Environment: "sandbox", Platform: "ios"})

	fake := &fakeSender{
		responses: map[string]*apns2.Response{
			"sand-dead": {StatusCode: http.StatusGone, Reason: apns2.ReasonUnregistered},
		},
	}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyCreated(context.Background(), []model.Question{{
		ID: 7, Project: "claudio", Machine: "pc", Header: "Deploy", Question: "Ship it?", Attention: "buzz",
	}}, 1)

	if len(fake.sent) != 2 {
		t.Fatalf("want 2 pushes, got %d", len(fake.sent))
	}
	devs, err := st.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].Token != "prod-ok" {
		t.Fatalf("want sand-dead pruned, remaining: %+v", devs)
	}
}

func TestServiceNotifyBadgeSendsQuietBadgeUpdate(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-ok", Environment: "production", Platform: "ios"})
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyBadge(context.Background(), 0)

	if len(fake.sent) != 1 {
		t.Fatalf("want 1 badge push, got %d", len(fake.sent))
	}
	var body map[string]any
	if err := json.Unmarshal(fake.sent[0].n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps := body["aps"].(map[string]any)
	if int(aps["badge"].(float64)) != 0 || aps["alert"] != nil {
		t.Fatalf("unexpected badge update aps: %+v", aps)
	}
}
```

- [ ] **Step 3: Run tests to verify they fail**

```bash
go test ./internal/push/...
```

Expected: compile error (`undefined: Service`, `BuildQuestionNotification`).

- [ ] **Step 4: Write `internal/push/apns.go`**

```go
// Package push sends APNs notifications for Claudio inbox cards.
package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/sideshow/apns2"
	"github.com/sideshow/apns2/token"
)

// Sender delivers one APNs notification to either the "production" or "sandbox" gateway.
type Sender interface {
	Push(ctx context.Context, env string, n *apns2.Notification) (*apns2.Response, error)
}

// APNsSender holds both production and development APNs HTTP/2 clients backed by one .p8 key.
type APNsSender struct {
	prod *apns2.Client
	dev  *apns2.Client
}

// NewAPNsSender loads a .p8 AuthKey and creates both production and sandbox APNs clients.
func NewAPNsSender(keyPath, keyID, teamID string) (*APNsSender, error) {
	authKey, err := token.AuthKeyFromFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("load apns key %s: %w", keyPath, err)
	}
	tok := &token.Token{AuthKey: authKey, KeyID: keyID, TeamID: teamID}
	return &APNsSender{
		prod: apns2.NewTokenClient(tok).Production(),
		dev:  apns2.NewTokenClient(tok).Development(),
	}, nil
}

// Push sends n to APNs production or sandbox.
func (a *APNsSender) Push(ctx context.Context, env string, n *apns2.Notification) (*apns2.Response, error) {
	if env == "sandbox" {
		return a.dev.PushWithContext(ctx, n)
	}
	return a.prod.PushWithContext(ctx, n)
}

// Service fans inbox notifications out to all registered devices and prunes dead tokens.
type Service struct {
	Store  *store.Store
	Sender Sender
	Topic  string // Bundle ID, e.g. "com.grillermo.claudio"
}

// NotifyCreated sends pushes for each newly created card according to its attention level.
func (s *Service) NotifyCreated(ctx context.Context, created []model.Question, openCount int) {
	if s == nil || s.Sender == nil || len(created) == 0 {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	if len(devices) == 0 {
		return
	}
	for _, q := range created {
		base := BuildQuestionNotification(q, openCount, s.Topic)
		if base == nil {
			continue
		}
		s.sendAll(ctx, devices, base)
	}
}

// NotifyBadge pushes a quiet badge-count update (e.g. after a card is answered).
func (s *Service) NotifyBadge(ctx context.Context, openCount int) {
	if s == nil || s.Sender == nil {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	if len(devices) == 0 {
		return
	}
	s.sendAll(ctx, devices, BuildBadgeUpdate(openCount, s.Topic))
}

func (s *Service) sendAll(ctx context.Context, devices []model.Device, base *apns2.Notification) {
	for _, d := range devices {
		n := *base
		n.DeviceToken = d.Token
		resp, err := s.Sender.Push(ctx, d.Environment, &n)
		if err != nil {
			log.Printf("apns push (%s %s): %v", d.Environment, shortToken(d.Token), err)
			continue
		}
		if !resp.Sent() {
			log.Printf("apns rejected (%s %s): %d %s", d.Environment, shortToken(d.Token), resp.StatusCode, resp.Reason)
			if isDeadToken(resp) {
				if err := s.Store.DeleteDevice(d.Token); err != nil {
					log.Printf("apns delete dead token %s: %v", shortToken(d.Token), err)
				}
			}
		}
	}
}

// BuildQuestionNotification builds the APNs notification for a newly created card,
// or nil when attention is "silent".
func BuildQuestionNotification(q model.Question, openCount int, topic string) *apns2.Notification {
	switch q.Attention {
	case "badge":
		return BuildBadgeUpdate(openCount, topic)
	case "buzz":
		payload, _ := json.Marshal(map[string]any{
			"aps": map[string]any{
				"alert": map[string]string{
					"title":    q.Header,
					"subtitle": q.Project + " · " + q.Machine,
					"body":     q.Question,
				},
				"badge": openCount,
				"sound": "default",
			},
			"question_id": q.ID,
		})
		return &apns2.Notification{
			Topic:    topic,
			PushType: apns2.PushTypeAlert,
			Priority: apns2.PriorityHigh,
			Payload:  payload,
		}
	default:
		return nil
	}
}

// BuildBadgeUpdate builds a quiet badge-only APNs notification.
func BuildBadgeUpdate(openCount int, topic string) *apns2.Notification {
	payload, _ := json.Marshal(map[string]any{
		"aps": map[string]any{
			"badge": openCount,
		},
	})
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityLow,
		Payload:  payload,
	}
}

func isDeadToken(resp *apns2.Response) bool {
	if resp.StatusCode == http.StatusGone {
		return true
	}
	return resp.Reason == apns2.ReasonBadDeviceToken ||
		resp.Reason == apns2.ReasonUnregistered ||
		resp.Reason == apns2.ReasonDeviceTokenNotForTopic
}

func shortToken(t string) string {
	if len(t) <= 8 {
		return t
	}
	return t[:8] + "…"
}
```

- [ ] **Step 5: Run tests**

```bash
go mod tidy && go vet ./... && go test -count=1 -race ./internal/push/...
```

Expected: `ok claudio/internal/push`.

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum internal/push
git commit -m "Add APNs push service with sandbox/production routing and token pruning"
```

---

### Task 3: Device API routes and push hooks in `internal/api` (TDD)

**Files:**
- Modify: `internal/api/api.go`
- Modify: `internal/api/api_test.go`

- [ ] **Step 1: Write failing API tests in `internal/api/api_test.go`**

Add a `fakeNotifier` and tests for `POST /api/devices`, `DELETE /api/devices/{token}`, and push dispatch on ask/answer:

```go
type fakeNotifier struct {
	created chan int
	badges  chan int
}

func (f *fakeNotifier) NotifyCreated(_ context.Context, created []model.Question, openCount int) {
	f.created <- openCount
}

func (f *fakeNotifier) NotifyBadge(_ context.Context, openCount int) {
	f.badges <- openCount
}

func TestRegisterAndDeleteDevice(t *testing.T) {
	srv := newServer(t)
	resp := post(t, srv.URL+"/api/devices", model.Device{Token: "tok123", Environment: "production", Platform: "ios"})
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("want 204, got %d", resp.StatusCode)
	}
	bad := post(t, srv.URL+"/api/devices", model.Device{Token: "tok123", Environment: "bogus", Platform: "ios"})
	bad.Body.Close()
	if bad.StatusCode != 422 {
		t.Fatalf("want 422, got %d", bad.StatusCode)
	}
	req, _ := http.NewRequest("DELETE", srv.URL+"/api/devices/tok123", nil)
	del, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != 204 {
		t.Fatalf("want 204, got %d", del.StatusCode)
	}
}

func TestAskAndAnswerTriggerNotifier(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	n := &fakeNotifier{created: make(chan int, 4), badges: make(chan int, 4)}
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), Notifier: n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	q := askOne(t, srv)
	select {
	case count := <-n.created:
		if count != 1 {
			t.Fatalf("want openCount=1, got %d", count)
		}
	case <-time.After(time.Second):
		t.Fatal("Notifier.NotifyCreated not called")
	}

	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Red"}, Source: "terminal"})
	resp.Body.Close()
	select {
	case count := <-n.badges:
		if count != 0 {
			t.Fatalf("want openCount=0, got %d", count)
		}
	case <-time.After(time.Second):
		t.Fatal("Notifier.NotifyBadge not called")
	}
}
```

- [ ] **Step 2: Run tests to see them fail**

```bash
go test ./internal/api/...
```

Expected: compile failure (`unknown field Notifier in struct literal of type Server`).

- [ ] **Step 3: Wire `Notifier` and device routes into `internal/api/api.go`**

1. Define the `Notifier` interface and add `Notifier Notifier` to `Server`:

```go
// Notifier sends push notifications asynchronously after state changes.
type Notifier interface {
	NotifyCreated(ctx context.Context, created []model.Question, openCount int)
	NotifyBadge(ctx context.Context, openCount int)
}
```

2. Register two routes in `Handler()`:

```go
	mux.HandleFunc("POST /api/devices", s.registerDevice)
	mux.HandleFunc("DELETE /api/devices/{token}", s.deleteDevice)
```

3. Add handlers:

```go
func (s *Server) registerDevice(w http.ResponseWriter, r *http.Request) {
	var d model.Device
	if !readJSON(w, r, &d) {
		return
	}
	err := s.Store.RegisterDevice(d)
	switch {
	case errors.Is(err, store.ErrInvalidDevice):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		w.WriteHeader(204)
	}
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteDevice(r.PathValue("token")); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}
```

4. In `s.ask`, right after publishing `created` to `s.Hub`:

```go
	if s.Notifier != nil && len(created) > 0 {
		if openCount, err := s.Store.OpenCount(); err == nil {
			go func(cards []model.Question, n int) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				s.Notifier.NotifyCreated(ctx, cards, n)
			}(created, openCount)
		}
	}
```

5. In `s.answer`, in the `default:` branch right after `s.Hub.Publish(...)`:

```go
		if s.Notifier != nil {
			if openCount, err := s.Store.OpenCount(); err == nil {
				go func(n int) {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					s.Notifier.NotifyBadge(ctx, n)
				}(openCount)
			}
		}
```

- [ ] **Step 4: Run all Go tests**

```bash
go vet ./... && go test -count=1 -race ./...
```

Expected: all packages (`api`, `hub`, `proxy`, `push`, `store`) pass.

- [ ] **Step 5: Commit**

```bash
git add internal/api/api.go internal/api/api_test.go
git commit -m "Add device registration endpoints and async APNs hooks"
```

---

### Task 4: Wire APNs into `cmd/claudio-server` and `serve`

**Files:**
- Modify: `cmd/claudio-server/main.go`
- Modify: `serve`

- [ ] **Step 1: Update `cmd/claudio-server/main.go`**

Read `APNS_KEY_PATH`, `APNS_KEY_ID`, `APNS_TEAM_ID`, and `APNS_TOPIC` (default `com.grillermo.claudio`) from env; if all three key vars are set, construct `push.NewAPNsSender` and attach `&push.Service{Store: st, Sender: sender, Topic: topic}` to `srv.Notifier`. Otherwise log `apns disabled (set APNS_KEY_PATH, APNS_KEY_ID, APNS_TEAM_ID to enable)` and continue cleanly.

```go
	var notifier api.Notifier
	keyPath := os.Getenv("APNS_KEY_PATH")
	keyID := os.Getenv("APNS_KEY_ID")
	teamID := os.Getenv("APNS_TEAM_ID")
	topic := os.Getenv("APNS_TOPIC")
	if topic == "" {
		topic = "com.grillermo.claudio"
	}
	if keyPath != "" && keyID != "" && teamID != "" {
		sender, err := push.NewAPNsSender(keyPath, keyID, teamID)
		if err != nil {
			log.Fatalf("apns init: %v", err)
		}
		notifier = &push.Service{Store: st, Sender: sender, Topic: topic}
		log.Printf("apns enabled (topic=%s, key=%s)", topic, keyID)
	} else {
		log.Printf("apns disabled (APNS_KEY_PATH / APNS_KEY_ID / APNS_TEAM_ID not set)")
	}
	srv := &api.Server{Store: st, Hub: hub.New(), Notifier: notifier, MaxWait: 60 * time.Second}
```

- [ ] **Step 2: Load optional `.env` in `serve`**

In `serve`, right before `serve_pane web ...`, load `.env` if present (gitignored, mode 600 on `macmini`):

```bash
if [ -f .env ]; then
  set -a
  # shellcheck source=/dev/null
  . ./.env
  set +a
fi
```

- [ ] **Step 3: Verify build and shellcheck**

```bash
shellcheck serve && go vet ./... && go build ./...
```

Expected: 0 warnings, exit 0.

- [ ] **Step 4: Commit**

```bash
git add cmd/claudio-server/main.go serve
git commit -m "Wire optional APNs push service into claudio-server and serve"
```

---

### Task 5: `ClaudioCore` push payload parser and device model (TDD)

**Files:**
- Create: `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift`
- Create: `ios/Sources/ClaudioCore/PushPayload.swift`

- [ ] **Step 1: Write failing tests in `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift`**

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct PushPayloadTests {
    @Test func parsesQuestionIDFromIntAndInt64AndNSNumber() {
        #expect(PushPayload.questionID(from: ["question_id": 42]) == 42)
        #expect(PushPayload.questionID(from: ["question_id": Int64(99)]) == 99)
        #expect(PushPayload.questionID(from: ["question_id": NSNumber(value: 7)]) == 7)
        #expect(PushPayload.questionID(from: ["question_id": "12"]) == 12)
        #expect(PushPayload.questionID(from: [:]) == nil)
        #expect(PushPayload.questionID(from: ["question_id": "nope"]) == nil)
    }

    @Test func formatsDeviceTokenHexLowercase() {
        let data = Data([0x0A, 0xBC, 0x00, 0xFF])
        #expect(PushPayload.hexToken(from: data) == "0abc00ff")
    }

    @Test func encodesDeviceRegistration() throws {
        let reg = DeviceRegistration(token: "0abc00ff", environment: "production", platform: "ios")
        let data = try JSON.encoder.encode(reg)
        let s = String(decoding: data, as: UTF8.self)
        #expect(s.contains("\"token\":\"0abc00ff\""))
        #expect(s.contains("\"environment\":\"production\""))
        #expect(s.contains("\"platform\":\"ios\""))
    }
}
```

- [ ] **Step 2: Run tests to verify failure**

```bash
cd ios && . "$HOME/.local/share/swiftly/env.sh" && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: compile error (`cannot find 'PushPayload' in scope`).

- [ ] **Step 3: Write `ios/Sources/ClaudioCore/PushPayload.swift`**

```swift
import Foundation

/// Body of POST /api/devices on claudio-server.
public struct DeviceRegistration: Codable, Hashable, Sendable {
    public var token: String
    public var environment: String // "sandbox" or "production"
    public var platform: String    // "ios" or "macos"

    public init(token: String, environment: String, platform: String) {
        self.token = token
        self.environment = environment
        self.platform = platform
    }
}

/// Pure-Foundation helpers for APNs tokens and notification payloads.
public enum PushPayload {
    public static func hexToken(from data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }

    public static func questionID(from userInfo: [AnyHashable: Any]) -> Int64? {
        switch userInfo["question_id"] {
        case let id as Int64: return id
        case let id as Int: return Int64(id)
        case let num as NSNumber: return num.int64Value
        case let str as String: return Int64(str)
        default: return nil
        }
    }
}
```

- [ ] **Step 4: Run tests**

```bash
cd ios && . "$HOME/.local/share/swiftly/env.sh" && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: `Test run with 12 tests in 2 suites passed`.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/PushPayload.swift ios/Tests/ClaudioCoreTests/PushPayloadTests.swift
git commit -m "Add ClaudioCore push payload parser and DeviceRegistration model"
```

---

### Task 6: iOS entitlements, push registration, badge sync, and deep-link navigation

**Files:**
- Create: `ios/App/Claudio.entitlements`
- Modify: `ios/project.yml`
- Create: `ios/Sources/Claudio/PushManager.swift`
- Modify: `ios/Sources/Claudio/APIClient.swift`
- Modify: `ios/Sources/Claudio/InboxStore.swift`
- Modify: `ios/Sources/Claudio/AppEntry.swift`
- Modify: `ios/Sources/Claudio/ClaudioApp.swift`
- Modify: `ios/Sources/Claudio/InboxView.swift`
- Modify: `ios/Sources/Claudio/SettingsView.swift`

- [ ] **Step 1: Add `ios/App/Claudio.entitlements` and wire into `ios/project.yml`**

`ios/App/Claudio.entitlements`:
```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>aps-environment</key>
	<string>$(APS_ENVIRONMENT)</string>
</dict>
</plist>
```

In `ios/project.yml` under `targets.ClaudioiOS.settings`:
```yaml
    settings:
      base:
        CODE_SIGN_ENTITLEMENTS: App/Claudio.entitlements
        ...
      configs:
        Debug:
          APS_ENVIRONMENT: development
        Release:
          APS_ENVIRONMENT: production
```

- [ ] **Step 2: Add `registerDevice` to `ios/Sources/Claudio/APIClient.swift`**

```swift
    func registerDevice(_ registration: DeviceRegistration) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/devices"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(registration)
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }
```

- [ ] **Step 3: Create `ios/Sources/Claudio/PushManager.swift`**

- `#if canImport(UIKit)` (keeps `CLAUDIO_CORE_ONLY=1 swift test` and macOS builds clean).
- `@MainActor @Observable final class PushManager: NSObject, UNUserNotificationCenterDelegate`:
  - `static let shared = PushManager()`
  - `var deviceToken: String?`
  - `var authorizationStatus: UNAuthorizationStatus = .notDetermined`
  - `var lastRegistrationError: String?`
  - `var pendingQuestionID: Int64?` (set on notification tap)
  - `var environment: String`: `"sandbox"` under `#if DEBUG`, `"production"` otherwise.
  - `func requestPermissionAndRegister()`: sets `UNUserNotificationCenter.current().delegate = self`, requests `[.alert, .badge, .sound]`, updates `authorizationStatus`, and calls `UIApplication.shared.registerForRemoteNotifications()`.
  - `func didRegister(deviceToken data: Data)`: stores `PushPayload.hexToken(from: data)` and notifies callback / triggers server sync.
  - `func syncBadge(_ count: Int)`: `Task { try? await UNUserNotificationCenter.current().setBadgeCount(count) }`.
  - `userNotificationCenter(_:willPresent:)`: returns `[.banner, .sound, .badge]`.
  - `userNotificationCenter(_:didReceive:)`: extracts `PushPayload.questionID(from: response.notification.request.content.userInfo)` and sets `pendingQuestionID`.

- [ ] **Step 4: Wire `AppEntry.swift`, `InboxStore.swift`, `ClaudioApp.swift`, `InboxView.swift`, `SettingsView.swift`**

- `AppEntry.swift`: in `ClaudioAppDelegate`, forward `didRegisterForRemoteNotificationsWithDeviceToken` and `didFailToRegisterForRemoteNotificationsWithError` to `PushManager.shared`, and call `PushManager.shared.requestPermissionAndRegister()` in `didFinishLaunchingWithOptions`.
- `InboxStore.swift`:
  - Add `func syncDeviceToken(_ token: String, environment: String) async` that calls `client.registerDevice(...)`.
  - Call `PushManager.shared.syncBadge(open.count)` (under `#if canImport(UIKit)`) inside `refresh()` and `apply(_:)`.
- `ClaudioApp.swift`: trigger `await store.syncDeviceToken(...)` whenever `store.serverURL` or `PushManager.shared.deviceToken` changes.
- `InboxView.swift`: bind `TabView(selection: $selectedTab)` and `NavigationStack(path: $openPath)` so when `PushManager.shared.pendingQuestionID` becomes non-nil, `InboxView` refreshes if needed, switches to the Open tab, pushes the matching `Question` onto `openPath`, and clears `pendingQuestionID`.
- `SettingsView.swift`: add a **Notifications** section showing permission status, registered token (last 8 chars) + environment (`production`/`sandbox`), and a button to re-request / open iOS Settings if denied.

- [ ] **Step 5: Verify on PC and `immunemac`**

```bash
cd ios && . "$HOME/.local/share/swiftly/env.sh" && CLAUDIO_CORE_ONLY=1 swift test
./ios/build.sh
```
And on `immunemac`:
```bash
command ssh immunemac 'export PATH=/opt/homebrew/bin:$PATH; cd ~/c/claudio/ios && xcodegen -q && xcodebuild -project Claudio.xcodeproj -scheme Claudio -destination generic/platform=iOS CODE_SIGNING_ALLOWED=NO build 2>&1 | tail -5'
```

Expected: 12/12 `ClaudioCoreTests` pass, `ios/build.sh` succeeds, `immunemac` `xcodebuild` prints `** BUILD SUCCEEDED **`.

- [ ] **Step 6: Commit**

```bash
git add ios/
git commit -m "Add iOS APNs registration, badge sync, and notification deep-linking"
```

---

### Task 7: APNs key setup on Mac Mini, OTA deploy, and end-to-end phone verification

**Prerequisite (user, on developer.apple.com):**
1. Create (or reuse) an **Apple Push Notifications service (APNs)** `.p8` key for team `Q3WS4MWCW3`.
2. Copy the `.p8` file to `macmini` at `~/.config/apns/AuthKey_<KEY_ID>.p8` (mode 600).
3. Create `~/c/claudio/.env` on `macmini` (mode 600, gitignored) with:
   ```dotenv
   APNS_KEY_PATH=/Users/grillermo/.config/apns/AuthKey_<KEY_ID>.p8
   APNS_KEY_ID=<KEY_ID>
   APNS_TEAM_ID=Q3WS4MWCW3
   APNS_TOPIC=com.grillermo.claudio
   ```

- [ ] **Step 1: Restart `claudio-server` on `macmini` and confirm APNs enabled**

```bash
command ssh macmini 'export PATH=/opt/homebrew/bin:$PATH; cd ~/c/claudio && ./serve && tmux capture-pane -pt claudio -S -10'
```

Expected: log shows `apns enabled (topic=com.grillermo.claudio, key=<KEY_ID>)`.

- [ ] **Step 2: Ask user before running `./deploy` on `immunemac`**

Once approved, run `./deploy --yes` on `immunemac` and send the `ntfy` install notification.

- [ ] **Step 3: Install on iPhone and verify all three attention levels + badge clearing**

1. Install the new build, open Claudio, allow Notifications, verify Settings shows `Connected` + registered token (`production`).
2. Verify SQLite on `macmini` has the device row (`sqlite3 ~/c/claudio/data/claudio.db 'SELECT environment, platform, substr(token,1,8) FROM devices;'`).
3. Lock the phone and trigger three test questions via `curl` (or `clauto`):
   - `attention: "silent"` → no banner, no sound, badge unchanged.
   - `attention: "badge"` → no banner, no sound, Home Screen badge increments.
   - `attention: "buzz"` → banner + vibration/sound + badge; tap the notification → Claudio opens directly to that card; answer it → Home Screen badge clears to 0.
4. Answer a remaining open card from the terminal (`curl`) → confirm the Home Screen badge drops without opening the app.

- [ ] **Step 4: Record M2 E2E results in `docs/e2e.md` and update the design spec**

Append the M2 phone verification log to `docs/e2e.md`, add an "M2 delivered" note to `docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md`, and commit:

```bash
git add docs/e2e.md docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md
git commit -m "Record M2 APNs verification and delivery"
```
