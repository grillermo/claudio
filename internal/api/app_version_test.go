package api

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/store"

	"github.com/coder/websocket"
)

// dialVersion connects a client to a server whose latest iOS version is latest(), and returns
// a function that reads the next raw message. pings counts the protocol pings received.
func dialVersion(t *testing.T, heartbeat time.Duration, latest func() string, pings *atomic.Int64) (*hub.Hub, func() string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := hub.New()
	srv := httptest.NewServer((&Server{Store: st, Hub: h, IOSVersion: latest, HeartbeatInterval: heartbeat}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", &websocket.DialOptions{
		OnPingReceived: func(context.Context, []byte) bool { pings.Add(1); return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return h, func() string {
		t.Helper()
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
}

func TestWebSocketSendsVersionOnConnectAndChange(t *testing.T) {
	var pings atomic.Int64
	h, read := dialVersion(t, time.Hour, func() string { return "0.47.0" }, &pings)
	if got := read(); got != `{"type":"app.version","ios_version":"0.47.0"}` {
		t.Fatalf("on connect: %s", got)
	}
	h.Publish(AppVersionEvent("0.48.0"))
	if got := read(); got != `{"type":"app.version","ios_version":"0.48.0"}` {
		t.Fatalf("on change: %s", got)
	}
}

func TestWebSocketSendsVersionWithEachHeartbeat(t *testing.T) {
	var version atomic.Value
	version.Store("0.47.0")
	var pings atomic.Int64
	_, read := dialVersion(t, 20*time.Millisecond, func() string { return version.Load().(string) }, &pings)
	read() // on connect
	if got := read(); !strings.Contains(got, `"0.47.0"`) {
		t.Fatalf("heartbeat: %s", got)
	}
	version.Store("0.48.0")
	for !strings.Contains(read(), `"0.48.0"`) {
	}
	read()
	if pings.Load() == 0 {
		t.Fatal("the protocol ping is gone")
	}
}

func TestWebSocketSendsNoVersionWhenUnknown(t *testing.T) {
	for name, latest := range map[string]func() string{"off": nil, "not known yet": func() string { return "" }} {
		t.Run(name, func(t *testing.T) {
			var pings atomic.Int64
			h, read := dialVersion(t, 10*time.Millisecond, latest, &pings)
			got := make(chan string, 1)
			go func() { got <- read() }() // reading also handles the pings
			for deadline := time.Now().Add(3 * time.Second); pings.Load() < 2; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("no pings")
				}
			}
			h.Publish(AppVersionEvent("sentinel"))
			if m := <-got; !strings.Contains(m, "sentinel") {
				t.Fatalf("unexpected message %s", m)
			}
		})
	}
}
