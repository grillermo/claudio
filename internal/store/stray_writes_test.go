package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// setClause captures the SET clause of an UPDATE of the tasks table: it ends at WHERE, at the
// end of the statement or of the Go string, so a status= in the WHERE clause is not a write.
var setClause = regexp.MustCompile("(?is)UPDATE\\s+tasks\\s+SET\\b(.*?)(?:\\bWHERE\\b|;|`|$)")

// setsStatus matches the status column in a SET clause. The boundary keeps prev_status and
// approval_status out.
var setsStatus = regexp.MustCompile("(?i)(?:^|[\\s,])status\\s*=")

// writesStatus returns the first UPDATE of tasks in src whose SET clause writes status.
func writesStatus(src string) string {
	for _, m := range setClause.FindAllStringSubmatch(src, -1) {
		if setsStatus.MatchString(m[1]) {
			return m[0]
		}
	}
	return ""
}

func TestOnlyFireWritesTaskStatus(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "fire.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := writesStatus(string(src)); m != "" {
			t.Errorf("%s writes tasks.status outside fire.go: %q", f, m)
		}
		if f != "tasks.go" && strings.Contains(string(src), "INSERT INTO tasks") {
			t.Errorf("%s inserts into tasks; only insertTask in tasks.go may", f)
		}
	}
}
