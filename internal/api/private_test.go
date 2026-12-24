package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPrivateOnly(t *testing.T) {
	h := PrivateOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	for _, tc := range []struct {
		peer, header string
		want         int
	}{
		{"127.0.0.1:1", "", 200},
		{"[::1]:1", "", 200},
		{"192.168.1.2:1", "", 200},
		{"[::ffff:192.168.1.2]:1", "", 200},
		{"100.108.139.62:1", "", 200},
		{"100.128.0.1:1", "", 403}, // just past the tailnet range
		{"8.8.8.8:1", "", 403},
		{"[2001:db8::1]:1", "", 403},
		{"", "", 403},
		{"127.0.0.1:1", "CF-Ray", 403},
		{"127.0.0.1:1", "CF-Connecting-IP", 403},
	} {
		r := httptest.NewRequest("GET", "/api/tasks", nil)
		r.RemoteAddr = tc.peer
		if tc.header != "" {
			r.Header.Set(tc.header, "x")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("peer %q header %q: status %d, want %d", tc.peer, tc.header, w.Code, tc.want)
		}
	}
}
