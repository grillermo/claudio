package main

import (
	"testing"
	"time"
)

func TestMaxAgentsFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env     string
		want    int
		wantErr bool
	}{
		{"", 0, false},
		{"6", 6, false},
		{" 2 ", 2, false},
		{"1", 1, false},
		{"0", 0, true},
		{"-3", 0, true},
		{"four", 0, true},
	} {
		got, err := maxAgentsFromEnv(func(k string) string {
			if k == "CLAUDIO_MAX_AGENTS" {
				return tc.env
			}
			return ""
		})
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("CLAUDIO_MAX_AGENTS=%q: got %d, %v; want %d, error %v", tc.env, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestPruneLoopRunsImmediatelyAndStops(t *testing.T) {
	calls := make(chan struct{}, 4)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		pruneEvery(time.Hour, stop, func() (int, error) { calls <- struct{}{}; return 0, nil })
		close(done)
	}()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("prune did not run at start")
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loop did not stop")
	}
}
