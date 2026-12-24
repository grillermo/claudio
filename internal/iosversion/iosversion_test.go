package iosversion

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// manifest has the shape xcodebuild exports: "string" assets come before the metadata.
func manifest(version string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>items</key>
	<array>
		<dict>
			<key>assets</key>
			<array>
				<dict>
					<key>kind</key>
					<string>software-package</string>
					<key>url</key>
					<string>https://files.example.com/files/Claudio.ipa?a=1&amp;b=2</string>
				</dict>
			</array>
			<key>metadata</key>
			<dict>
				<key>bundle-identifier</key>
				<string>com.example.claudio</string>
				<key>bundle-version</key>
				<string>%s</string>
				<key>title</key>
				<string>Claudio</string>
			</dict>
		</dict>
	</array>
</dict>
</plist>`, version)
}

func TestParseManifest(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"exported manifest", manifest("0.47.0"), "0.47.0"},
		{"trims", manifest("\n 1.2 "), "1.2"},
		{"empty version", manifest(" "), ""},
		{"empty body", "", ""},
		{"truncated", manifest("0.47.0")[:600], ""},
		{"html login page", "<!doctype html><html><body>Sign in</body></html>", ""},
		{"empty plist", `<plist version="1.0"></plist>`, ""},
		{"no items", `<plist><dict><key>items</key><array/></dict></plist>`, ""},
		{"items is not an array", `<plist><dict><key>items</key><string>x</string></dict></plist>`, ""},
		{"key without value", `<plist><dict><key>items</key></dict></plist>`, ""},
		{"version at the wrong level", `<plist><dict><key>bundle-version</key><string>1.0</string></dict></plist>`, ""},
		{"version is not a string", `<plist><dict><key>items</key><array><dict><key>metadata</key><dict><key>bundle-version</key><integer>1</integer></dict></dict></array></dict></plist>`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseManifest([]byte(tc.in))
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestPollerReportsChangesOnly(t *testing.T) {
	var version atomic.Value
	version.Store("0.1.0")
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cache-Control") != "no-cache" || r.URL.Query().Get("t") == "" || r.URL.Query().Get("k") != "v" {
			t.Errorf("request does not bypass caches or lost its query: %s %v", r.URL, r.Header)
		}
		fmt.Fprint(w, manifest(version.Load().(string)))
		hits.Add(1)
	}))
	defer srv.Close()

	changes := make(chan string, 10)
	p := &Poller{URL: srv.URL + "/m.plist?k=v", Interval: 5 * time.Millisecond}
	p.OnChange = func(v string) {
		if p.Latest() != v {
			t.Errorf("OnChange(%q) while Latest is %q", v, p.Latest())
		}
		changes <- v
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { p.Run(ctx); close(stopped) }()

	next := func(want string) {
		t.Helper()
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("no change to %q", want)
		}
	}
	next("0.1.0")
	for start := hits.Load(); hits.Load() < start+3; { // unchanged polls
		time.Sleep(time.Millisecond)
	}
	version.Store("0.2.0")
	next("0.2.0")
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
	if len(changes) != 0 {
		t.Fatalf("extra change %q", <-changes)
	}
}

func TestPollerKeepsLastGoodVersionOnErrors(t *testing.T) {
	var handler atomic.Value
	handler.Store(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, manifest("0.1.0")) }))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.Load().(http.HandlerFunc)(w, r)
	}))
	defer srv.Close()
	changes := 0
	p := &Poller{URL: srv.URL, Timeout: 50 * time.Millisecond, OnChange: func(string) { changes++ }}
	if err := p.poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]http.HandlerFunc{
		"status":  func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502); fmt.Fprint(w, manifest("9.9.9")) },
		"garbage": func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>") },
		"timeout": func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
	} {
		handler.Store(h)
		if err := p.poll(t.Context()); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if p.Latest() != "0.1.0" || changes != 1 {
			t.Errorf("%s: latest %q after %d changes", name, p.Latest(), changes)
		}
	}
}

func TestPollerOffWhenUnset(t *testing.T) {
	for _, p := range []*Poller{nil, {OnChange: func(string) { t.Error("unexpected change") }}} {
		p.Run(t.Context()) // returns at once
		if v := p.Latest(); v != "" {
			t.Fatalf("latest %q", v)
		}
	}
}
