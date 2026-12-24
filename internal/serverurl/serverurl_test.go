package serverurl

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestResolve(t *testing.T) {
	server := func(status int) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				t.Errorf("probed %s, want /health", r.URL.Path)
			}
			w.WriteHeader(status)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	up, alsoUp, broken := server(200), server(200), server(502)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	down := gone.URL

	for _, tc := range []struct{ name, explicit, def, prev, want string }{
		{"explicit URL wins, unprobed", " http://h:1/ ", up, alsoUp, "http://h:1"},
		{"the default when it answers", "", up, alsoUp, up},
		{"the old server until the move", "", down, up, up},
		{"a default that answers with an error is not the server", "", broken, up, up},
		{"the default when neither answers", "", down, down, down},
		{"a broken old server is no fallback", "", down, broken, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolve(tc.explicit, tc.def, tc.prev, time.Second); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestResolveGivesUpOnASilentDefault(t *testing.T) {
	release := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer silent.Close()
	defer close(release)
	old := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer old.Close()
	if got := resolve("", silent.URL, old.URL, 50*time.Millisecond); got != old.URL {
		t.Errorf("got %s, want the old server %s", got, old.URL)
	}
}
