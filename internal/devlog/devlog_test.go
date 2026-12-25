package devlog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newReceiver(t *testing.T) *Receiver {
	t.Helper()
	return &Receiver{File: filepath.Join(t.TempDir(), "sub", "devlog.log")}
}

// do sends a request as if from peer (a "host:port" remote address).
func do(t *testing.T, h http.Handler, method, target, peer string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	req.RemoteAddr = peer
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const lan = "192.168.1.20:51000"

// A batch exactly as DevLog.swift's flush() builds it.
func swiftBatch(kinds ...string) []byte {
	var records []map[string]any
	for _, k := range kinds {
		records = append(records, map[string]any{
			"t":       "2026-12-23T10:00:00.123Z",
			"kind":    k,
			"meta":    map[string]string{"app": "claudio", "task": "12"},
			"session": "5C1A-UUID",
			"build":   "0.34.0 (53)",
		})
	}
	b, _ := json.Marshal(map[string]any{"records": records})
	return b
}

func TestPostRecordsAppendsOneLineEach(t *testing.T) {
	r := newReceiver(t)
	h := r.Handler()
	if rec := do(t, h, "POST", "/api/devlog", lan, swiftBatch("graph.tap", "graph.focusSet")); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "POST", "/api/devlog", lan, swiftBatch("graph.appear")); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	data, err := os.ReadFile(r.File)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines: %q", len(lines), data)
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first["kind"] != "graph.tap" || first["meta"].(map[string]any)["task"] != "12" {
		t.Fatalf("first record = %v", first)
	}
}

func TestPostRecordsSkipsNonObjects(t *testing.T) {
	r := newReceiver(t)
	body := []byte(`{"records":[{"kind":"a"}, 3, "x", null, {"kind":"b"}]}`)
	if rec := do(t, r.Handler(), "POST", "/api/devlog", lan, body); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	lines, _ := r.Tail(10)
	if len(lines) != 2 || lines[0] != `{"kind":"a"}` || lines[1] != `{"kind":"b"}` {
		t.Fatalf("lines = %q", lines)
	}
}

func TestPostRecordsRejectsBadPayloads(t *testing.T) {
	r := newReceiver(t)
	h := r.Handler()
	cases := map[string][]byte{
		"not json":   []byte("nope"),
		"no records": []byte(`{"x":[]}`),
		"not a list": []byte(`{"records":{}}`),
		"too many":   []byte(`{"records":[` + strings.Repeat(`{},`, maxRecordsPerRequest) + `{}]}`),
	}
	for name, body := range cases {
		if rec := do(t, h, "POST", "/api/devlog", lan, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
	if rec := do(t, h, "POST", "/api/devlog", lan, bytes.Repeat([]byte("x"), maxRequestBytes+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: status %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/api/devlog", lan, []byte{}); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("empty: status %d", rec.Code)
	}
}

func TestRefusesNonPrivateAndTunnelledPeers(t *testing.T) {
	r := newReceiver(t)
	h := r.Handler()
	for _, peer := range []string{
		"8.8.8.8:1234",
		"100.63.255.255:1234", // just before 100.64.0.0/10
		"100.128.0.0:1234",    // just past 100.64.0.0/10
		"100.128.0.1:1234",
		"[2001:db8::1]:1234",
		"",
	} {
		if rec := do(t, h, "GET", "/api/devlog/health", peer, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d", peer, rec.Code)
		}
		if rec := do(t, h, "POST", "/api/devlog", peer, swiftBatch("x")); rec.Code != http.StatusForbidden {
			t.Errorf("%s POST: status %d", peer, rec.Code)
		}
	}
	for _, peer := range []string{
		"127.0.0.1:1",
		"[::1]:1",
		"10.0.0.5:1",
		"172.16.3.4:1",
		"192.168.1.3:1",
		"[fe80::1]:1",
		"[::ffff:192.168.1.9]:1",
		"100.64.0.1:1",
		"100.88.253.119:1234",
		"100.108.139.62:1234",
		"100.127.255.254:1",
		"[::ffff:100.88.253.119]:1",
		"[fd7a:115c:a1e0::7630:fd78]:1",
	} {
		if rec := do(t, h, "GET", "/api/devlog/health", peer, nil); rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
			t.Errorf("%s: status %d %q", peer, rec.Code, rec.Body)
		}
		if rec := do(t, h, "POST", "/api/devlog", peer, swiftBatch("x")); rec.Code != http.StatusNoContent {
			t.Errorf("%s POST: status %d", peer, rec.Code)
		}
	}
	for _, header := range []string{"CF-Ray", "CF-Connecting-IP"} {
		for _, peer := range []string{"127.0.0.1:1", "[::1]:1"} {
			req := httptest.NewRequest("GET", "/api/devlog/health", nil)
			req.RemoteAddr = peer
			req.Header.Set(header, "x")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s with %s: status %d, want 403", peer, header, rec.Code)
			}
		}
	}
}

func TestRotatesAtCap(t *testing.T) {
	r := newReceiver(t)
	r.MaxLogBytes = 100
	for i := range 6 {
		if _, err := r.Append([]json.RawMessage{json.RawMessage(fmt.Sprintf(`{"kind":"k%d","pad":"%s"}`, i, strings.Repeat("x", 20)))}); err != nil {
			t.Fatal(err)
		}
	}
	cur, _ := os.Stat(r.File)
	if cur.Size() > 100+50 {
		t.Fatalf("current log %d bytes, want it rotated", cur.Size())
	}
	if _, err := os.Stat(r.File + ".1"); err != nil {
		t.Fatalf("no rotated generation: %v", err)
	}
	// Tail reaches back into the rotated file, oldest first.
	lines, err := r.Tail(4)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 4 || !strings.Contains(lines[3], `"k5"`) || !strings.Contains(lines[0], `"k2"`) {
		t.Fatalf("tail = %q", lines)
	}
}

func TestTailEndpoint(t *testing.T) {
	r := newReceiver(t)
	h := r.Handler()
	if rec := do(t, h, "GET", "/api/devlog/tail", lan, nil); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("empty tail: %d %q", rec.Code, rec.Body)
	}
	var kinds []string
	for i := range 300 {
		kinds = append(kinds, fmt.Sprintf("k%d", i))
	}
	do(t, h, "POST", "/api/devlog", lan, swiftBatch(kinds...))
	rec := do(t, h, "GET", "/api/devlog/tail?n=3", lan, nil)
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"k297"`) || !strings.Contains(lines[2], `"k299"`) {
		t.Fatalf("tail n=3 = %q", lines)
	}
	rec = do(t, h, "GET", "/api/devlog/tail", lan, nil)
	if got := strings.Count(rec.Body.String(), "\n"); got != defaultTailLines {
		t.Fatalf("default tail has %d lines", got)
	}
	if rec := do(t, h, "GET", "/api/devlog/tail?n=-1", lan, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad n: %d", rec.Code)
	}
}

func TestLastLinesAcrossChunks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.log")
	var b strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&b, `{"i":%d,"pad":"%s"}`+"\n", i, strings.Repeat("y", 40))
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := lastLines(path, 2500)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2500 || !strings.HasPrefix(lines[0], `{"i":2500,`) || !strings.HasPrefix(lines[2499], `{"i":4999,`) {
		t.Fatalf("got %d lines, first %q", len(lines), lines[0])
	}
}

func TestScreenUpload(t *testing.T) {
	r := newReceiver(t)
	h := r.Handler()
	if rec := do(t, h, "POST", "/api/devlog/screen?name=shot-1.png", lan, []byte("PNGDATA")); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got, err := os.ReadFile(filepath.Join(r.ScreensDir(), "shot-1.png"))
	if err != nil || string(got) != "PNGDATA" {
		t.Fatalf("screen = %q, %v", got, err)
	}
	for _, name := range []string{"", "../x", ".hidden", "a/b"} {
		if rec := do(t, h, "POST", "/api/devlog/screen?name="+name, lan, []byte("x")); rec.Code != http.StatusBadRequest {
			t.Errorf("name %q: status %d", name, rec.Code)
		}
	}
	r.MaxScreensBytes = 10
	if rec := do(t, h, "POST", "/api/devlog/screen?name=big.png", lan, []byte("0123456789")); rec.Code != http.StatusBadRequest {
		t.Errorf("over cap: status %d", rec.Code)
	}
}

func TestUnknownRoute(t *testing.T) {
	r := newReceiver(t)
	if rec := do(t, r.Handler(), "GET", "/api/other", lan, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestServeOverTCP(t *testing.T) {
	r := newReceiver(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Serve(ctx, addr) }()
	var resp *http.Response
	for range 50 {
		resp, err = http.Post("http://"+addr+"/api/devlog", "application/json", bytes.NewReader(swiftBatch("live")))
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	resp, err = http.Get("http://" + addr + "/api/devlog/tail?n=1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `"kind":"live"`) {
		t.Fatalf("tail = %q", body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}
