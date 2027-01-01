package main

import (
	"flag"
	"testing"
)

func TestAppsDirFlag(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"default", nil, nil, "/home/u/c"},
		{"env", map[string]string{"CLAUDIO_APPS_DIR": "/apps"}, nil, "/apps"},
		{"old env", map[string]string{"CLAUDIO_PROJECTS_DIR": "/old"}, nil, "/old"},
		{"new env wins over old", map[string]string{"CLAUDIO_APPS_DIR": "/apps", "CLAUDIO_PROJECTS_DIR": "/old"}, nil, "/apps"},
		{"flag wins over env", map[string]string{"CLAUDIO_APPS_DIR": "/apps"}, []string{"-apps-dir", "/flag"}, "/flag"},
		{"old flag", nil, []string{"-projects-dir", "/flag"}, "/flag"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("claudio-runner", flag.ContinueOnError)
			dir := appsDirFlag(fs, func(k string) string { return tc.env[k] }, "/home/u")
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			if *dir != tc.want {
				t.Fatalf("got %q, want %q", *dir, tc.want)
			}
		})
	}
}

// Only one runner may poll cswap, and the spec says the PC: elsewhere it is off by default.
func TestDefaultCswap(t *testing.T) {
	for goos, want := range map[string]string{"linux": "cswap", "darwin": "", "windows": ""} {
		if got := defaultCswap(goos); got != want {
			t.Errorf("defaultCswap(%q) = %q, want %q", goos, got, want)
		}
	}
}
