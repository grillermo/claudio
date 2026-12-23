package runner

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// legacyRoute matches a call to one of the status routes that phase 6 deletes. Runners, the proxy
// and the CLI must use POST /api/tasks/{id}/transitions/{trigger} (spec §9).
var legacyRoute = regexp.MustCompile(`/api/tasks/(%d|\{id\})/(claim|complete|merged|hold|release)\b`)

func TestNoCallerUsesALegacyStatusRoute(t *testing.T) {
	dirs := []string{".", "../proxy", "../mcpremote", "../../cmd/claudio", "../../cmd/claudio-runner", "../../cmd/claudio-proxy"}
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if loc := legacyRoute.FindIndex(src); loc != nil {
				t.Errorf("%s calls a legacy status route (%q); fire a trigger instead", f, src[loc[0]:loc[1]])
			}
		}
	}
}
