package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"claudio/internal/model"
)

// capture swaps stdout and stderr for one test.
func capture(t *testing.T) (out, errOut *bytes.Buffer) {
	t.Helper()
	out, errOut = &bytes.Buffer{}, &bytes.Buffer{}
	oldOut, oldErr := stdout, stderr
	stdout, stderr = out, errOut
	t.Cleanup(func() { stdout, stderr = oldOut, oldErr })
	return out, errOut
}

func TestCLINotify(t *testing.T) {
	var got model.PostNotificationRequest
	var path, contentType string
	resp := model.PostNotificationResponse{Result: "sent", Devices: 2, Notification: model.Notification{ID: 12}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, contentType = r.URL.Path, r.Header.Get("Content-Type")
		got = model.PostNotificationRequest{}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()
	t.Setenv("CLAUDIO_MACHINE", "testbox")
	out, errOut := capture(t)

	args := []string{"notify", "--title", "Daisolar", "--link", "https://x/1", "--label", "Install", "--link", "https://x/2",
		"0.9.2", "is", "ready", "--failed"}
	if err := run(srv.URL, srv.Client(), args, "867"); err != nil {
		t.Fatal(err)
	}
	links := []model.NotificationLink{{URL: "https://x/1", Label: "Install"}, {URL: "https://x/2"}}
	if path != "/api/notifications" || contentType != "application/json" || got.Title != "Daisolar" || got.Body != "0.9.2 is ready" ||
		!got.Failed || got.TaskID == nil || *got.TaskID != 867 || got.Machine != "testbox" || !reflect.DeepEqual(got.Links, links) {
		t.Fatalf("request: %s %s %+v", path, contentType, got)
	}
	if out.String() != "notification #12 sent to 2 devices\n" || errOut.Len() != 0 {
		t.Fatalf("output: %q %q", out, errOut)
	}

	for _, c := range []struct {
		result  string
		devices int
		want    string
	}{
		{"sent", 1, "notification #12 sent to 1 device\n"},
		{"attached", 0, "notification #12 attached to this task's deploy push\n"},
		{"repeat", 0, "not sent again: same as notification #12 from the last 10 minutes\n"},
		{"review_link", 0, "not sent: the link is a Claudio review page, which notifies by itself\n"},
	} {
		out.Reset()
		resp.Result, resp.Devices = c.result, c.devices
		if err := run(srv.URL, srv.Client(), []string{"notify", "--title", "T", "b"}, ""); err != nil {
			t.Fatal(err)
		}
		if out.String() != c.want || got.TaskID != nil {
			t.Errorf("%s: %q, task %v", c.result, out, got.TaskID)
		}
	}

	resp.Warning = "task #999 does not exist; sent without it"
	for _, c := range []struct {
		flag []string
		env  string
		want int64 // 0: no task
	}{
		{[]string{"--task", "999"}, "867", 999},
		{[]string{"--task", "0"}, "867", 0},
		{nil, "abc", 0},
	} {
		errOut.Reset()
		args := append([]string{"notify", "--title", "T", "b"}, c.flag...)
		if err := run(srv.URL, srv.Client(), args, c.env); err != nil {
			t.Fatal(err)
		}
		if c.want == 0 && got.TaskID != nil || c.want != 0 && (got.TaskID == nil || *got.TaskID != c.want) {
			t.Errorf("%v env %q: task %v", c.flag, c.env, got.TaskID)
		}
		if errOut.String() != "warning: task #999 does not exist; sent without it\n" {
			t.Errorf("warning: %q", errOut)
		}
	}
}

func TestCLINotifyErrors(t *testing.T) {
	capture(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"error":"no registered device"}`))
	}))
	err := run(srv.URL, srv.Client(), []string{"notify", "--title", "T", "b"}, "")
	if err == nil || err.Error() != "claudio notify: no registered device" {
		t.Fatalf("refusal: %v", err)
	}
	for _, args := range [][]string{
		{"notify", "b"},
		{"notify", "--title", "T"},
		{"notify", "--title", "T", "--label", "x", "b"},
		{"notify", "--title", "T", "--link", "https://x", "--label", "a", "--label", "b", "b"},
		{"notify", "--title", "T", "--link", "https://1", "--link", "https://2", "--link", "https://3", "--link", "https://4", "b"},
		{"notify", "--title", "T", "--task", "abc", "b"},
		{"notify", "--title", "T", "--task", "-1", "b"},
	} {
		if err := run(srv.URL, srv.Client(), args, ""); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
	for _, args := range [][]string{
		{"notify", "--title", "T", "--label", "x", "b"},
		{"notify", "--title", "T", "--nope", "b"},
		{"notify", "--help"},
	} {
		err := run(srv.URL, srv.Client(), args, "")
		if err == nil || !strings.HasPrefix(err.Error(), "claudio notify: ") && err.Error() != notifyUsage {
			t.Errorf("%v: %v", args, err)
		}
	}
	if calls != 1 {
		t.Fatalf("a bad command reached the server: %d calls", calls)
	}
	srv.Close()
	err = run(srv.URL, &http.Client{}, []string{"notify", "--title", "T", "b"}, "")
	if err == nil || !strings.HasPrefix(err.Error(), "claudio notify: no answer from "+srv.URL+": ") {
		t.Fatalf("unreachable: %v", err)
	}
}
