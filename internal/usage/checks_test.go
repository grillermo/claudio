package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// ranChecks runs checksOf on one call and formats each check as "kind label result".
func ranChecks(command string, exit exitStatus, output string) []string {
	out := []string{}
	for _, r := range checksOf(&bashCall{command: command, exit: exit, output: output}) {
		out = append(out, r.kind+" | "+r.label+" | "+r.result)
	}
	return out
}

var (
	exit0  = exitStatus{known: true}
	exit1  = exitStatus{known: true, code: 1}
	noExit = exitStatus{}
)

func TestCheckResults(t *testing.T) {
	const goFail = "--- FAIL: TestX (0.00s)\n    x_test.go:3: no\nFAIL\nFAIL\tdemo/a\t0.1s\nFAIL\n"
	for _, c := range []struct {
		name, command string
		exit          exitStatus
		output        string
		want          []string
	}{
		{"pass", "go test ./...", exit0, "ok", []string{"test | go test ./... | passed"}},
		{"fail", "go test ./...", exit1, "", []string{"test | go test ./... | failed"}},
		{"cd first", "cd ios && export A=1 && swift test", exit1, "", []string{"test | swift test | failed"}},
		{"both pass", "go vet ./... && go test ./...", exit0, "", []string{"typecheck | go vet ./... | passed", "test | go test ./... | passed"}},
		{"second fails", "go vet ./... && go test ./...", exit1, goFail, []string{"typecheck | go vet ./... | passed", "test | go test ./... | failed"}},
		{"first fails", "go vet ./... && go test ./...", exit1, "# demo\nvet: a/x.go:3:2: undefined: y\n", []string{"typecheck | go vet ./... | failed"}},
		{"either fails", "go vet ./... && go test ./...", exit1, "", []string{"typecheck | go vet ./... | unknown", "test | go test ./... | unknown"}},

		{"pipe hides a pass", "go test ./... 2>&1 | tail -5", exit0, "ok  \tdemo\t0.1s", []string{"test | go test ./... | unknown"}},
		{"pipe hides a failure", "go test ./... 2>&1 | tail -5", exit0, goFail, []string{"test | go test ./... | failed"}},
		{"swift failure behind a pipe", "swift test 2>&1 | tail -3", exit0, "✘ Test run with 5 tests in 1 suite failed after 0.1 seconds with 1 issue.", []string{"test | swift test | failed"}},
		{"swift does not compile", "swift build 2>&1 | tail", exit0, "/w/A.swift:3:4: error: cannot find 'x' in scope", []string{"build | swift build | failed"}},
		{"pipefail shows a pass", "set -o pipefail; go test ./... | tail -5", exit0, "", []string{"test | go test ./... | passed"}},
		{"pipefail and a failing pipe", "set -o pipefail; go test ./... | grep x", exit1, "", []string{"test | go test ./... | unknown"}},
		{"semicolon", "go test ./...; git status", exit0, "", []string{"test | go test ./... | unknown"}},
		{"set -e", "set -e; go test ./...; git status", exit0, "", []string{"test | go test ./... | passed"}},
		{"or true", "go test ./... || true", exit0, "", []string{"test | go test ./... | unknown"}},
		{"or exit", "go test ./... || { echo no; exit 1; }", exit1, "", []string{"test | go test ./... | failed"}},
		{"background", "go test ./... > log &", exit0, "", []string{"test | go test ./... | unknown"}},
		{"negated", "! go vet ./...", exit0, "", []string{"typecheck | go vet ./... | failed"}},
		{"killed", "go test ./...", exitStatus{known: true, code: 137}, "", []string{"test | go test ./... | unknown"}},
		{"not installed", "shellcheck x.sh", exitStatus{known: true, code: 127}, "", []string{}},
		{"no exit", "go test ./...", noExit, "", []string{"test | go test ./... | unknown"}},

		{"echoed status", `go test ./... > log 2>&1; echo "exit $?"; tail log`, exit0, "exit 0\nok", []string{"test | go test ./... | passed"}},
		{"echoed failure", "go test ./... > log 2>&1; echo rc=$?", exit0, "rc=2", []string{"test | go test ./... | failed"}},
		{"echoed status of tail", "go test ./... | tail; echo $?", exit0, "0", []string{"test | go test ./... | unknown"}},
		{"zsh pipestatus", "go test ./... | tail; echo ${pipestatus[1]}", exit0, "1", []string{"test | go test ./... | failed"}},
		{"bash PIPESTATUS", `cd x && go test ./... | tail; echo "rc ${PIPESTATUS[0]}"`, exit0, "rc 0", []string{"test | go test ./... | passed"}},
		{"ambiguous echo", "go vet ./...; echo $?; go test ./...; echo $?", exit0, "0\n1", []string{"typecheck | go vet ./... | unknown", "test | go test ./... | unknown"}},

		{"marker of either test", "go test ./a | tail; go test ./b | tail", exit0, goFail, []string{"test | go test ./a | unknown", "test | go test ./b | unknown"}},
		{"earlier build failure is not vet's", "go test ./a | head; go vet ./... && go test ./b; git status", exit0,
			"a/x.go:1:2: undefined: y\nFAIL\tdemo/a [build failed]\nFAIL\n",
			[]string{"test | go test ./a | unknown", "typecheck | go vet ./... | unknown", "test | go test ./b | unknown"}},
		{"piped first check", "go test ./a | tail && go vet ./...", exit0, goFail, []string{"test | go test ./a | failed", "typecheck | go vet ./... | passed"}},

		{"gofmt clean", "gofmt -l .", exit0, "", []string{"lint | gofmt -l | passed"}},
		{"gofmt lists files", "gofmt -l .", exit0, "internal/a.go", []string{"lint | gofmt -l | failed"}},
		{"gofmt with another lister", "gofmt -l . && git diff --name-only", exit0, "internal/a.go", []string{"lint | gofmt -l | unknown"}},
		{"gofmt to a file", "gofmt -l . > out", exit0, "", []string{"lint | gofmt -l | unknown"}},

		{"bash -c", `bash -c 'cd x && go test ./... '`, exit1, "", []string{"test | go test ./... | failed"}},
		{"ssh", "ssh -o BatchMode=yes mac 'xcodebuild test -scheme App'", exit0, "", []string{"test | xcodebuild test -scheme App | passed"}},
		{"substitution", "out=$(go test ./... 2>&1)", exit1, "", []string{"test | go test ./... | failed"}},
		{"if", "if go vet ./...; then echo ok; fi", exit0, "", []string{"typecheck | go vet ./... | unknown"}},
		{"subshell and time", "(time go test ./...)", exit0, "", []string{"test | go test ./... | passed"}},
	} {
		if got := ranChecks(c.command, c.exit, c.output); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %s\n got %q\nwant %q", c.name, c.command, got, c.want)
		}
	}
}

func TestClaudeCodesHiddenFailureNote(t *testing.T) {
	for _, c := range []struct{ command, hidden, want string }{
		{"go vet ./... | cat; go test ./... | tail -1", "tests", "unknown failed"},
		{"swift build | tail -1", "other", "failed"},
		{"go vet ./... | cat; go test ./... | tail -1", "other", "unknown unknown"},
	} {
		var got []string
		for _, r := range checksOf(&bashCall{command: c.command, exit: exit0, hidden: c.hidden}) {
			got = append(got, r.result)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s (%s): %q, want %q", c.command, c.hidden, got, c.want)
		}
	}
}

func TestCommandsThatAreNotChecks(t *testing.T) {
	for _, command := range []string{
		`echo "go test ./..."`,
		`grep -rn "go test ./..." docs`,
		`git commit -m "run go test ./... && swift build"`,
		"cat > x.sh <<'EOF'\ngo test ./...\nEOF",
		"git commit -F - <<EOF\ngo vet ./...\nEOF",
		"# go test ./...\nls",
		"command -v shellcheck",
		"which eslint tsc",
		"go run ./cmd/x", "go version", "go test -list . ./...", "gofmt -w .", "go mod tidy",
		"npm install", "npm run dev", "npm ci", "yarn add jest",
		"xcodebuild -version", "xcodebuild -list", "swift --version", "tsc --version", "swift build --show-bin-path",
		"python3 -c 'import pytest'", "python3 - <<E\npytest\nE", "node -e 'test()'",
		"bash /tmp/run-test.sh", "scripts/start-test-server", "./deploy patch", "test -f x", "[ -f x ]",
		"f() { go test ./...; }",
		"cat scripts/check", "ls tests/",
	} {
		if got := ranChecks(command, exit0, ""); len(got) != 0 {
			t.Errorf("%q is not a check, got %q", command, got)
		}
	}
}

func TestCheckLabels(t *testing.T) {
	for command, want := range map[string]string{
		"TOKEN=abc go test -race -count=1 ./...":             "test | go test ./...",
		"go test -run 'TestA|TestB' ./internal/api/":         "test | go test ./internal/api (selected tests)",
		"go test ./b ./a -timeout 60s":                       "test | go test ./a ./b",
		"go test $(go list ./...)":                           "test | go test …",
		"go test ./a ./b ./c ./d":                            "test | go test ./a ./b ./c …",
		"timeout 60 env A=b command go vet ./...":            "typecheck | go vet ./...",
		"swift test --filter FooTests":                       "test | swift test (selected tests)",
		"xcodebuild -scheme App API_KEY=s3cret build":        "build | xcodebuild build -scheme App",
		"xcodebuild test -scheme App -only-testing:AppTests": "test | xcodebuild test -scheme App (selected tests)",
		"npm test":                         "test | npm test",
		"pnpm -C web test":                 "test | pnpm test",
		"yarn test":                        "test | yarn test",
		"npm run typecheck":                "typecheck | npm run typecheck",
		"npm --prefix web run lint -- --x": "lint | npm run lint",
		"npx --yes tsc --noEmit -p server/tsconfig.json": "typecheck | tsc -p server/tsconfig.json",
		"npx eslint --token hunter2 src/":                "lint | eslint src",
		"npx vitest run":                                 "test | vitest",
		"node --test jstest/":                            "test | node --test jstest",
		"pytest tests/test_a.py::test_b":                 "test | pytest tests/test_a.py (selected tests)",
		"python3 -m pytest -q":                           "test | pytest",
		"mypy src":                                       "typecheck | mypy src",
		"cargo test":                                     "test | cargo test",
		"shellcheck -s bash deploy":                      "lint | shellcheck deploy",
		"golangci-lint run ./...":                        "lint | golangci-lint run ./...",
		"go build -o /tmp/x ./cmd/server":                "build | go build ./cmd/server",
		"./.claudio/check":                               "test | .claudio/check",
		"/home/me/c/app/.claudio/check --password x":     "test | .claudio/check",
		"bash tests/install.test.sh":                     "test | tests/install.test.sh",
		"ruby scripts/deploy/uploader_test.rb":           "test | scripts/deploy/uploader_test.rb",
		"scripts/check-macos-build":                      "build | scripts/check-macos-build",
		"scripts/check-dictation":                        "lint | scripts/check-dictation",
		"ios/build.sh":                                   "build | ios/build.sh",
	} {
		got := ranChecks(command, exit0, "")
		if len(got) != 1 || strings.TrimSuffix(got[0], " | passed") != want {
			t.Errorf("%q = %q, want %q", command, got, want)
		}
	}
	long := ranChecks("eslint "+strings.Repeat("a", 60)+" "+strings.Repeat("b", 60), exit0, "")
	if label := strings.Split(long[0], " | ")[1]; len([]rune(label)) != model.MaxCheckCommand {
		t.Errorf("long label has %d characters: %q", len([]rune(label)), label)
	}
}

// transcript builds JSONL lines in the shapes Claude Code writes.
type transcript struct {
	strings.Builder
	at time.Time
}

func (tr *transcript) line(v map[string]any) {
	tr.at = tr.at.Add(time.Minute)
	v["timestamp"] = tr.at.Format(time.RFC3339Nano)
	b, _ := json.Marshal(v)
	tr.Write(append(b, '\n'))
}

func (tr *transcript) call(id, command string) {
	tr.line(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": command}}}}})
}

func (tr *transcript) result(id string, isError bool, content, extra any) {
	tr.line(map[string]any{"type": "user", "toolUseResult": extra, "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": isError, "content": content}}}})
}

func (tr *transcript) save(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(tr.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseClaudeChecks(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	main := &transcript{at: start}
	main.call("t1", "go test ./...")
	main.result("t1", true, "Exit code 1\nFAIL", "Error: Exit code 1\nFAIL")
	main.call("t2", "go test -race ./...")
	main.result("t2", false, "ok", map[string]any{"stdout": "ok"})
	main.call("refused", "go vet ./...")
	main.result("refused", true, "PreToolUse:Bash hook error: Blocked", "Error: PreToolUse:Bash hook error: Blocked")
	main.call("never finished", "go vet ./...")
	main.call("bg", "swift build")
	main.result("bg", false, "Command running in background with ID: b1.", map[string]any{"backgroundTaskId": "b1"})
	main.line(map[string]any{"type": "queue-operation", "content": "<task-notification>\n<tool-use-id>bg</tool-use-id>\n" +
		"<status>failed</status>\n<summary>Background command \"Build\" failed with exit code 1</summary>\n</task-notification>"})
	main.call("bg2", "scripts/check-macos-build")
	main.result("bg2", false, "Command running in background with ID: b2.", map[string]any{"backgroundTaskId": "b2"})
	main.call("empty content", "npm test 2>&1 | tail")
	main.result("empty content", false, "", map[string]any{"stdout": "\x1b[31mTests:       1 failed, 3 passed\x1b[0m"})
	main.call("grep", "go build ./... && grep x y")
	main.result("grep", false, "", map[string]any{"returnCodeInterpretation": "No matches found"})
	main.WriteString(`{"type":"api-request-blob","message":{"content":[{"type":"tool_use","id":"blob","name":"Bash","input":{"command":"go test ./blob"}}]}}` + "\n")
	main.WriteString(`{"type":"assistant","message":{"content":[{"type":"tool_u`) // still being written
	path := filepath.Join(dir, "s1.jsonl")
	main.save(t, path)

	sub := &transcript{at: start.Add(30 * time.Second)}
	sub.call("t1", "go test ./...") // a fork repeats its parent's lines
	sub.result("t1", true, "Exit code 1\nFAIL", nil)
	sub.call("s1", "eslint src")
	sub.result("s1", false, []any{map[string]any{"type": "text", "text": ""}}, nil)
	sub.save(t, filepath.Join(dir, "s1", "subagents", "agent-a1.jsonl"))

	// A later session of the same task.
	later := &transcript{at: start.Add(24 * time.Hour)}
	later.call("l1", "eslint src")
	later.result("l1", true, "Exit code 1", nil)
	path2 := filepath.Join(dir, "s2.jsonl")
	later.save(t, path2)

	got, err := ParseClaudeChecks(context.Background(), []string{path2, path, filepath.Join(dir, "gone.jsonl")})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, c := range got {
		lines = append(lines, fmt.Sprintf("%s | %s | %d | %s", c.Kind, c.Command, c.Runs, c.LastResult))
	}
	want := []string{
		"test | go test ./... | 2 | passed",
		"test | npm test | 1 | failed",
		"lint | eslint src | 2 | failed",
		"build | go build ./... | 1 | unknown",
		"build | scripts/check-macos-build | 1 | unknown",
		"build | swift build | 1 | failed",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("checks:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if at := start.Add(4 * time.Minute); len(got) > 0 && !got[0].LastRunAt.Equal(at) {
		t.Errorf("last run at %s, want %s", got[0].LastRunAt, at)
	}
}

func TestParseClaudeChecksWithoutChecksAndCancelled(t *testing.T) {
	got, err := ParseClaudeChecks(context.Background(), []string{fixture("costed.jsonl")})
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("checks = %#v, %v; want an empty list", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ParseClaudeChecks(ctx, []string{fixture("costed.jsonl")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
