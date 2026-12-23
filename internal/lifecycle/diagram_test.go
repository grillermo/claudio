package lifecycle

import (
	"context"
	"os"
	"regexp"
	"sort"
	"testing"
	"time"
)

var edgeLine = regexp.MustCompile(`^\s*(\w+) --> (\w+): (\w+)\s*$`)

func machineEdges(t *testing.T) map[string]bool {
	t.Helper()
	edges := map[string]bool{}
	for _, status := range AllStatuses {
		for _, prev := range []Status{"", Draft, Queued} {
			if status != OnHold && prev != "" {
				continue
			}
			row := Row{Status: status, PrevStatus: prev}
			for _, trig := range AllTriggers {
				rec := &recorder{}
				if err := New(row, rec).FireCtx(context.Background(), trig, Args{Lease: time.Minute}); err != nil {
					continue
				}
				to := status // an internal transition stays put
				if rec.setCalls > 0 {
					to = rec.to
				}
				edges[string(status)+" --> "+string(to)+": "+string(trig)] = true
			}
		}
	}
	return edges
}

func TestDiagramMatchesMachine(t *testing.T) {
	raw, err := os.ReadFile("../../docs/task-lifecycle.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]bool{}
	for _, line := range regexp.MustCompile("\r?\n").Split(string(raw), -1) {
		if m := edgeLine.FindStringSubmatch(line); m != nil {
			doc[m[1]+" --> "+m[2]+": "+m[3]] = true
		}
	}
	code := machineEdges(t)
	var missing, extra []string
	for e := range code {
		if !doc[e] {
			missing = append(missing, e)
		}
	}
	for e := range doc {
		if !code[e] {
			extra = append(extra, e)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("docs/task-lifecycle.md and the machine differ.\nin the machine, not the doc: %v\nin the doc, not the machine: %v", missing, extra)
	}
}
