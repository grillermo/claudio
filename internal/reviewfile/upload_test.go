package reviewfile

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// uploadServer answers each PUT with the next code, the last one for the rest.
func uploadServer(t *testing.T, codes ...int) (*httptest.Server, *[]string) {
	t.Helper()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		code := codes[min(len(got), len(codes))-1]
		w.WriteHeader(code)
		if code >= 400 {
			io.WriteString(w, `{"error":"no"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

var twoFiles = []ImageFile{{Ref: "a.png", SHA256: "aa", Data: []byte("A")}, {Ref: "b.png", SHA256: "bb", Data: []byte("B")}}

func TestUpload(t *testing.T) {
	up := func(ctx context.Context, srv *httptest.Server) error {
		return Upload(ctx, srv.Client(), srv.URL+"/", twoFiles, time.Millisecond)
	}
	// A 5xx is retried for that file alone.
	srv, got := uploadServer(t, 200, 502, 200)
	if err := up(context.Background(), srv); err != nil {
		t.Fatal(err)
	}
	want := []string{"PUT /api/review-images/aa A", "PUT /api/review-images/bb B", "PUT /api/review-images/bb B"}
	if !slices.Equal(*got, want) {
		t.Fatalf("requests %v", *got)
	}

	srv, got = uploadServer(t, 404)
	if err := up(context.Background(), srv); !errors.Is(err, ErrNoImageStore) || len(*got) != 1 {
		t.Fatalf("old server: %v %v", err, *got)
	}
	srv, got = uploadServer(t, 422)
	if err := up(context.Background(), srv); err == nil || err.Error() != `upload a.png: 422 {"error":"no"}` || len(*got) != 1 {
		t.Fatalf("a refusal is not retried: %v %v", err, *got)
	}
	srv, _ = uploadServer(t, 500)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := up(ctx, srv); !errors.Is(err, context.DeadlineExceeded) || !strings.HasPrefix(err.Error(), "upload a.png: ") {
		t.Fatalf("server down: %v", err)
	}
}
