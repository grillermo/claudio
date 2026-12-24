package apppicker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func appsDir(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		if err := os.Mkdir(filepath.Join(root, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func jev(t *testing.T, choice string, conf float64, seen *jevRequest) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			http.Error(w, "no", 401)
			return
		}
		if seen != nil {
			_ = json.NewDecoder(r.Body).Decode(seen)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"app": map[string]any{"choice": choice, "confidence": conf}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFoldersSkipsDotFoldersAndFiles(t *testing.T) {
	p := &Picker{Root: appsDir(t, "yosubee", ".git", "claudio")}
	got, err := p.Folders()
	if err != nil || !slices.Equal(got, []string{"claudio", "yosubee"}) {
		t.Fatalf("Folders() = %v, %v", got, err)
	}
}

func TestPickSendsFoldersAndReturnsConfidentChoice(t *testing.T) {
	var seen jevRequest
	srv := jev(t, "yosubee", 0.9, &seen)
	p := &Picker{Root: appsDir(t, "yosubee", "claudio"), APIKey: "key", URL: srv.URL}
	got, err := p.Pick(context.Background(), "  fix the yosubee login  ")
	if err != nil || got.App != "yosubee" || got.Confidence == nil || *got.Confidence != 0.9 || got.Reason != "" {
		t.Fatalf("Pick() = %+v, %v", got, err)
	}
	if seen.State != "fix the yosubee login" || len(seen.Questions["app"].Criteria) != 3 || seen.Questions["app"].Criteria[NewAppName] != NewAppDescription || seen.Questions["app"].Type != "choice" {
		t.Fatalf("request = %+v", seen)
	}
}

func TestPickBelowThresholdIsNoMatch(t *testing.T) {
	srv := jev(t, "yosubee", 0.4, nil)
	p := &Picker{Root: appsDir(t, "yosubee"), APIKey: "key", URL: srv.URL}
	got, _ := p.Pick(context.Background(), "something")
	if got.App != "" || got.Reason != ReasonNoMatch || got.Confidence == nil {
		t.Fatalf("Pick() = %+v", got)
	}
	p.MinConfidence = 0.3
	if got, _ := p.Pick(context.Background(), "something"); got.App != "yosubee" {
		t.Fatalf("with MinConfidence 0.3: %+v", got)
	}
}

func TestPickUnknownFolderIsNoPick(t *testing.T) {
	srv := jev(t, "elsewhere", 0.99, nil)
	p := &Picker{Root: appsDir(t, "yosubee"), APIKey: "key", URL: srv.URL}
	if got, _ := p.Pick(context.Background(), "x"); got.App != "" || got.Reason != ReasonNotFolder {
		t.Fatalf("Pick() = %+v", got)
	}
}

func TestPickFailuresGiveReasons(t *testing.T) {
	root := appsDir(t, "yosubee")
	cases := map[string]struct {
		p    *Picker
		want string
	}{
		"no key":       {&Picker{Root: root}, ReasonNotSetUp},
		"no apps":      {&Picker{Root: appsDir(t), APIKey: "key"}, ReasonNoApps},
		"missing root": {&Picker{Root: filepath.Join(root, "nope"), APIKey: "key"}, ReasonNoApps},
		"bad key":      {&Picker{Root: root, APIKey: "wrong", URL: jev(t, "yosubee", 1, nil).URL}, ReasonFailed},
	}
	for name, c := range cases {
		got, err := c.p.Pick(context.Background(), "x")
		if err != nil || got.App != "" || got.Reason != c.want {
			t.Errorf("%s: Pick() = %+v, %v; want reason %q", name, got, err, c.want)
		}
	}
}

func TestPickTimesOut(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(block); srv.Close() })
	p := &Picker{Root: appsDir(t, "yosubee"), APIKey: "key", URL: srv.URL, Timeout: 50 * time.Millisecond}
	if got, _ := p.Pick(context.Background(), "x"); got.Reason != ReasonTimedOut {
		t.Fatalf("Pick() = %+v", got)
	}
}

func TestPickRejectsBadText(t *testing.T) {
	p := &Picker{Root: appsDir(t, "yosubee"), APIKey: "key"}
	for _, text := range []string{"   ", strings.Repeat("a", MaxTextRunes+1)} {
		if _, err := p.Pick(context.Background(), text); !errors.Is(err, ErrBadText) {
			t.Errorf("Pick(%d runes) err = %v", len(text), err)
		}
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{"JEV_API_KEY": " k ", "PICK_MIN_CONFIDENCE": "0.8"}
	p := FromEnv(func(k string) string { return env[k] }, "/home/me")
	if p.Root != "/home/me/c" || p.APIKey != "k" || p.MinConfidence != 0.8 {
		t.Fatalf("FromEnv = %+v", p)
	}
	env = map[string]string{"CLAUDIO_APPS_DIR": "/apps", "PICK_MIN_CONFIDENCE": "7"}
	p = FromEnv(func(k string) string { return env[k] }, "/home/me")
	if p.Root != "/apps" || p.MinConfidence != 0 {
		t.Fatalf("FromEnv = %+v", p)
	}
}
