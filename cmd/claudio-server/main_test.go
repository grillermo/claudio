package main

import (
	"testing"

	"claudio/internal/api"
)

func TestMaxAgentsFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env     string
		want    int
		wantErr bool
	}{
		{"", api.DefaultMaxAgents, false},
		{"6", 6, false},
		{" 2 ", 2, false},
		{"1", 1, false},
		{"0", api.DefaultMaxAgents, true},
		{"-3", api.DefaultMaxAgents, true},
		{"four", api.DefaultMaxAgents, true},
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
