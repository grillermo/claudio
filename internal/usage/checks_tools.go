package usage

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"claudio/internal/model"
)

// check is a recognised test, type check, lint or build command.
type check struct {
	kind    string
	label   string
	markers []string // the failureMarkers it can print
	// listsFailures is set for tools that exit 0 and list what is wrong (gofmt -l); markers[0]
	// is then such a list.
	listsFailures bool
}

// Failure marker names. Each says that a kind of tool failed, whatever its exit status.
const (
	markGoTest     = "go-test"
	markGoCompile  = "go-compile" // go vet, go build and the Go linters
	markGofmt      = "gofmt"
	markAppleTest  = "apple-test"
	markAppleBuild = "apple-build"
	markJSTest     = "js-test"
	markTSC        = "tsc"
	markESLint     = "eslint"
	markNPM        = "npm"
	markPytest     = "pytest"
	markMypy       = "mypy"
	markCargo      = "cargo"
	markRuby       = "ruby"
	markShellcheck = "shellcheck"
)

// markerPatterns match whole-line output that a tool prints only when it fails.
var markerPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{markGoTest, regexp.MustCompile(`(?m)^(\s*--- FAIL: \S|FAIL(\t\S.*)?$)`)},
	{markGoCompile, regexp.MustCompile(`(?m)^(vet: )?[\w./~-]+\.go:\d+:\d+: `)},
	{markGofmt, regexp.MustCompile(`(?m)^([\w./~-]+\.go|diff \S+\.go\.orig \S+\.go)$`)},
	{markAppleTest, regexp.MustCompile(`(?m)(^✘ |^. Test run with .* failed after |^\*\* TEST FAILED \*\*|^\s*Executed \d+ tests?, with (\d+ tests? skipped and )?[1-9]\d* failure)`)},
	{markAppleBuild, regexp.MustCompile(`(?m)(^\S.*\.swift:\d+:\d+: (fatal )?error: |^error: |^\*\* (BUILD|TEST BUILD|ARCHIVE) FAILED \*\*)`)},
	{markJSTest, regexp.MustCompile(`(?m)^(# fail [1-9]|ℹ fail [1-9]|Tests:\s+[1-9]\d* failed|\s*Tests\s+[1-9]\d* failed|\s*Test Files\s+[1-9]\d* failed)`)},
	{markTSC, regexp.MustCompile(`(?m)^\S.*(\(\d+,\d+\): | - )error TS\d+: `)},
	{markESLint, regexp.MustCompile(`(?m)^✖ \d+ problems? \([1-9]\d* errors?`)},
	{markNPM, regexp.MustCompile(`(?m)^(npm (ERR!|error) |\s*ELIFECYCLE\s)`)},
	{markPytest, regexp.MustCompile(`(?m)^(FAILED \S|=+ .*\b[1-9]\d* (failed|errors?)\b.* =+$|FAILED \((failures|errors)=)`)},
	{markMypy, regexp.MustCompile(`(?m)^Found [1-9]\d* errors? in \d+ files?`)},
	{markCargo, regexp.MustCompile(`(?m)^(test result: FAILED|error(\[E\d+\])?: |error: could not compile)`)},
	{markRuby, regexp.MustCompile(`(?m)^\d+ (runs|tests|examples?), .*\b[1-9]\d* (failures?|errors?)\b`)},
	{markShellcheck, regexp.MustCompile(`(?m)^In \S.* line \d+:$`)},
}

// anyMarker is for scripts, which can run any of the tools.
var anyMarker = func() []string {
	out := make([]string, len(markerPatterns))
	for i, p := range markerPatterns {
		out[i] = p.name
	}
	return slices.DeleteFunc(out, func(m string) bool { return m == markGofmt })
}()

// failureMarkers names the markers found in the output.
func failureMarkers(output string) []string {
	var out []string
	for _, p := range markerPatterns {
		if p.re.MatchString(output) {
			out = append(out, p.name)
		}
	}
	return out
}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)

// unwrap drops the commands that only run another one (`timeout 60 go test` is `go test`),
// with their options and environment assignments.
func unwrap(args []string) []string {
	for len(args) > 0 {
		switch name := baseName(args[0]); name {
		case "command", "builtin", "exec", "nohup", "time", "noglob", "xcrun", "caffeinate":
			if name == "command" && len(args) > 1 && strings.EqualFold(args[1], "-v") {
				return nil // only asks where a command is
			}
			args = skipOptions(args[1:], "")
		case "env", "sudo", "nice", "stdbuf", "arch":
			args = skipOptions(args[1:], "nuCSioe")
			for len(args) > 0 && envAssignment.MatchString(args[0]) {
				args = args[1:]
			}
		case "timeout", "gtimeout":
			args = skipOptions(args[1:], "ks")
			if len(args) > 0 {
				args = args[1:] // the duration
			}
		case "npx", "bunx", "pnpx":
			args = skipOptions(args[1:], "pc")
		case "bundle", "poetry", "uv", "pnpm", "yarn", "npm":
			if len(args) > 2 && (args[1] == "exec" || (args[1] == "run" && (name == "poetry" || name == "uv"))) {
				args = skipOptions(args[2:], "")
				continue
			}
			return args
		default:
			return args
		}
	}
	return args
}

// skipOptions drops leading options; valued lists the one-letter ones that take a value.
func skipOptions(args []string, valued string) []string {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		a := args[0]
		args = args[1:]
		if a == "--" {
			break
		}
		if len(a) == 2 && strings.Contains(valued, a[1:]) && len(args) > 0 {
			args = args[1:]
		}
	}
	return args
}

func baseName(arg string) string { return path.Base(arg) }

// classify recognises a check from its command and arguments. The label is made of the tool,
// its subcommand and the plain files or packages it checks: options and anything unusual are
// left out, so runs that differ only in those count as one check and nothing secret is kept.
func classify(args []string) (check, bool) {
	name, rest := baseName(args[0]), args[1:]
	for _, a := range rest {
		if a == "--help" || a == "--version" || a == "-version" || a == "-help" {
			return check{}, false
		}
	}
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	tool := func(kind, label string, targets []string, markers ...string) (check, bool) {
		return check{kind: kind, label: makeLabel(label, targets), markers: markers}, true
	}
	switch name {
	case "go":
		if len(rest) > 2 && sub == "-C" {
			return classify(append([]string{"go"}, rest[2:]...))
		}
		switch sub {
		case "test":
			if hasFlag(rest, "-list") {
				return check{}, false
			}
			label := "go test"
			if hasFlag(rest, "-c") {
				return tool(model.CheckKindBuild, "go test -c", targets(rest[1:], goBool), markGoCompile)
			}
			return selected(hasFlag(rest, "-run", "-bench", "-fuzz", "-skip"))(tool(model.CheckKindTest, label, targets(rest[1:], goBool), markGoTest))
		case "vet":
			return tool(model.CheckKindTypecheck, "go vet", targets(rest[1:], goBool), markGoCompile)
		case "build":
			return tool(model.CheckKindBuild, "go build", targets(rest[1:], goBool), markGoCompile)
		}
	case "gofmt", "goimports", "gofumpt":
		listing := false
		for _, a := range rest {
			if a == "-w" {
				return check{}, false
			}
			listing = listing || a == "-l" || a == "-d"
		}
		if !listing {
			return check{}, false
		}
		// No files in the label: agents run it on whatever they just edited.
		return check{kind: model.CheckKindLint, label: name + " -l", markers: []string{markGofmt}, listsFailures: true}, true
	case "golangci-lint":
		if sub == "run" {
			return tool(model.CheckKindLint, "golangci-lint run", targets(rest[1:], nil), markGoCompile)
		}
	case "staticcheck":
		return tool(model.CheckKindLint, name, targets(rest, nil), markGoCompile)
	case "swift":
		if hasFlag(rest, "--show-bin-path", "--show-codecov-path") {
			return check{}, false
		}
		switch sub {
		case "test":
			if len(rest) > 1 && rest[1] == "list" {
				return check{}, false
			}
			return selected(hasFlag(rest, "--filter", "--skip"))(tool(model.CheckKindTest, "swift test", nil, markAppleTest, markAppleBuild))
		case "build":
			return tool(model.CheckKindBuild, "swift build", nil, markAppleBuild)
		}
	case "swiftlint":
		if sub == "" || sub == "lint" || strings.HasPrefix(sub, "-") {
			return tool(model.CheckKindLint, "swiftlint", nil)
		}
	case "xcodebuild":
		return classifyXcodebuild(rest)
	case "npm", "pnpm", "yarn", "bun":
		return classifyNPM(name, rest)
	case "node", "tsx":
		if slices.Contains(rest, "--test") {
			return selected(hasFlag(rest, "--test-name-pattern"))(tool(model.CheckKindTest, name+" --test", targets(rest, []string{"--test"}), markJSTest))
		}
		if name == "node" && (sub == "--check" || sub == "-c") {
			return tool(model.CheckKindLint, "node --check", targets(rest[1:], nil))
		}
		return classifyScriptRun(name, rest)
	case "vitest", "jest", "mocha", "ava":
		if name == "vitest" && len(rest) > 0 && (sub == "run" || sub == "related") {
			rest = rest[1:]
		}
		return selected(hasFlag(rest, "-t", "--testNamePattern", "--grep", "-g"))(tool(model.CheckKindTest, name, targets(rest, nil), markJSTest))
	case "playwright", "cypress":
		if sub == "test" || sub == "run" {
			return selected(hasFlag(rest, "-g", "--grep", "--spec"))(tool(model.CheckKindTest, name+" "+sub, targets(rest[1:], nil), markJSTest))
		}
	case "tsc", "vue-tsc":
		label := name
		for i, a := range rest {
			if (a == "-p" || a == "--project") && i+1 < len(rest) && plainArg(rest[i+1]) {
				label += " -p " + shortPath(rest[i+1])
			}
		}
		return tool(model.CheckKindTypecheck, label, nil, markTSC)
	case "svelte-check", "pyright":
		return tool(model.CheckKindTypecheck, name, targets(rest, nil))
	case "mypy":
		return tool(model.CheckKindTypecheck, name, targets(rest, nil), markMypy)
	case "eslint", "oxlint", "stylelint", "flake8", "pylint", "rubocop", "yamllint", "actionlint":
		return tool(model.CheckKindLint, name, targets(rest, nil), markESLint)
	case "prettier", "black", "isort":
		if hasFlag(rest, "--check", "-c", "--list-different") || name == "prettier" && hasFlag(rest, "-l") {
			return tool(model.CheckKindLint, name+" --check", targets(rest, []string{"--check", "-c", "--list-different", "-l"}))
		}
	case "biome", "ruff":
		if sub == "check" || sub == "lint" || sub == "ci" || sub == "format" && hasFlag(rest, "--check") {
			return tool(model.CheckKindLint, name+" "+sub, targets(rest[1:], []string{"--check"}))
		}
	case "vite", "next", "webpack":
		if sub == "build" || name == "webpack" {
			return tool(model.CheckKindBuild, strings.TrimSpace(name+" "+map[bool]string{true: "build"}[sub == "build"]), nil)
		}
	case "shellcheck":
		return tool(model.CheckKindLint, name, targets(rest, nil), markShellcheck)
	case "bash", "sh", "zsh":
		if sub == "-n" {
			return tool(model.CheckKindLint, name+" -n", targets(rest[1:], nil))
		}
		return classifyScriptRun(name, rest)
	case "pytest", "py.test":
		return classifyPytest(rest)
	case "python", "python3":
		if sub == "-m" && len(rest) > 1 {
			switch mod := rest[1]; mod {
			case "pytest":
				return classifyPytest(rest[2:])
			case "unittest":
				return tool(model.CheckKindTest, "python -m unittest", targets(rest[2:], nil), markPytest)
			case "mypy", "flake8", "ruff", "black", "pylint":
				return classify(rest[1:])
			}
			return check{}, false
		}
		return classifyScriptRun(name, rest)
	case "cargo":
		rest = slices.DeleteFunc(slices.Clone(rest), func(a string) bool { return strings.HasPrefix(a, "+") })
		if len(rest) == 0 {
			return check{}, false
		}
		switch sub = rest[0]; sub {
		case "test", "nextest":
			return tool(model.CheckKindTest, "cargo "+sub, nil, markCargo)
		case "check":
			return tool(model.CheckKindTypecheck, "cargo check", nil, markCargo)
		case "clippy":
			return tool(model.CheckKindLint, "cargo clippy", nil, markCargo)
		case "fmt":
			if hasFlag(rest, "--check") {
				return tool(model.CheckKindLint, "cargo fmt --check", nil)
			}
		case "build":
			return tool(model.CheckKindBuild, "cargo build", nil, markCargo)
		}
	case "rspec":
		return tool(model.CheckKindTest, name, targets(rest, nil), markRuby)
	case "rails", "rake":
		if sub == "test" || strings.HasPrefix(sub, "test:") || sub == "spec" {
			return tool(model.CheckKindTest, name+" "+plainOr(sub, "test"), targets(rest[1:], nil), markRuby)
		}
	case "ruby":
		return classifyScriptRun(name, rest)
	case "make", "just", "gradlew", "gradle", "mvn":
		for _, a := range rest {
			if kind := scriptKind(a); kind != "" && plainArg(a) {
				return tool(kind, name+" "+a, nil, anyMarker...)
			}
		}
	default:
		if strings.Contains(args[0], "/") {
			return classifyScript(args[0])
		}
	}
	return check{}, false
}

// selected marks a check that ran only some of its tests, so that a pass of one test is not
// shown as a pass of the whole suite.
func selected(partial bool) func(check, bool) (check, bool) {
	return func(c check, ok bool) (check, bool) {
		if ok && partial {
			const note = " (selected tests)"
			c.label = truncate(c.label, model.MaxCheckCommand-len(note)) + note
		}
		return c, ok
	}
}

func classifyPytest(rest []string) (check, bool) {
	files := targets(rest, []string{"-s"})
	partial := hasFlag(rest, "-k", "-m", "--lf", "--last-failed")
	for i, f := range files {
		if file, _, ok := strings.Cut(f, "::"); ok {
			files[i], partial = file, true
		}
	}
	return selected(partial)(check{kind: model.CheckKindTest, label: makeLabel("pytest", files), markers: []string{markPytest}}, true)
}

func classifyXcodebuild(rest []string) (check, bool) {
	action, scheme := "", ""
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; a {
		case "-list", "-showsdks", "-showBuildSettings", "-showdestinations", "-exportArchive", "-create-xcframework",
			"-downloadPlatform", "-resolvePackageDependencies", "-runFirstLaunch", "-checkFirstLaunchStatus":
			return check{}, false
		case "test", "test-without-building":
			action = "test"
		case "build", "build-for-testing", "archive":
			if action == "" {
				action = a
			}
		case "-scheme":
			if i+1 < len(rest) && plainArg(rest[i+1]) {
				scheme = rest[i+1]
			}
			i++
		case "-project", "-workspace", "-target", "-configuration", "-destination", "-sdk", "-derivedDataPath",
			"-archivePath", "-resultBundlePath", "-xcconfig", "-testPlan", "-only-testing", "-skip-testing":
			i++
		}
	}
	kind, markers := model.CheckKindBuild, []string{markAppleBuild}
	switch action {
	case "":
		if scheme == "" {
			return check{}, false
		}
		action = "build" // xcodebuild's default
	case "test":
		kind, markers = model.CheckKindTest, []string{markAppleTest, markAppleBuild}
	}
	label := "xcodebuild " + action
	if scheme != "" {
		label += " -scheme " + scheme
	}
	partial := slices.ContainsFunc(rest, func(a string) bool {
		return strings.HasPrefix(a, "-only-testing") || strings.HasPrefix(a, "-skip-testing")
	})
	return selected(partial && kind == model.CheckKindTest)(check{kind: kind, label: makeLabel(label, nil), markers: markers}, true)
}

// classifyNPM recognises `npm test` and `npm run <script>` (and pnpm, yarn, bun).
func classifyNPM(name string, rest []string) (check, bool) {
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "-w" || a == "--workspace" || a == "--prefix" || a == "-C" || a == "--dir" || a == "--filter" || a == "-F" || a == "--cwd":
			i++
			continue
		case strings.HasPrefix(a, "-"):
			continue
		}
		run := a == "run" || a == "run-script"
		if run {
			for i++; i < len(rest) && strings.HasPrefix(rest[i], "-"); i++ {
			}
			if i >= len(rest) {
				return check{}, false
			}
			a = rest[i]
		}
		if a == "t" && name == "npm" {
			a = "test"
		}
		if !run && a != "test" && (name == "npm" || a == "install" || a == "add") {
			return check{}, false
		}
		kind := scriptKind(a)
		if kind == "" || !plainArg(a) {
			return check{}, false
		}
		label := name + " " + a
		if run {
			label = name + " run " + a
		}
		return check{kind: kind, label: makeLabel(label, nil), markers: anyMarker}, true
	}
	return check{}, false
}

// classifyScriptRun recognises a script given to an interpreter: `bash tests/install.test.sh`.
func classifyScriptRun(name string, rest []string) (check, bool) {
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "-e" || a == "-c" || a == "-" || a == "--eval" || a == "-p" || a == "-s":
			return check{}, false // inline code, not a file
		case a == "-r" || a == "-I" || a == "--import" || a == "--require" || a == "--tsconfig" || a == "-o":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return classifyScript(a)
		}
	}
	return check{}, false
}

// classifyScript recognises a check script by its path. Scripts in /tmp are throwaway helpers.
func classifyScript(p string) (check, bool) {
	if strings.HasPrefix(p, "/tmp/") || !plainArg(p) {
		return check{}, false
	}
	kind := scriptKind(path.Base(p))
	if kind == "" {
		return check{}, false
	}
	return check{kind: kind, label: makeLabel(strings.TrimPrefix(shortPath(p), "./"), nil), markers: anyMarker}, true
}

var nameSeparator = regexp.MustCompile(`[-_.:]+`)

// scriptKind tells what a script checks from the words of its name; "" when it is not a check.
// Only the first or last word counts, so test-server and check-macos-build are read right.
func scriptKind(name string) string {
	name = strings.TrimPrefix(name, ".")
	words := nameSeparator.Split(strings.ToLower(name), -1)
	if n := len(words); n > 1 && slices.Contains([]string{"sh", "bash", "zsh", "py", "rb", "js", "mjs", "cjs", "ts", "mts", "swift", "ps1"}, words[n-1]) {
		words = words[:n-1]
	}
	first, last := words[0], words[len(words)-1]
	is := func(names ...string) bool { return slices.Contains(names, first) || slices.Contains(names, last) }
	switch {
	case len(words) > 1 && slices.Contains([]string{"server", "db", "data", "env", "fixtures", "setup", "watch", "ui"}, last) && first != "check":
		return ""
	case is("test", "tests", "spec", "specs"), name == "check", name == "ci":
		return model.CheckKindTest
	case is("typecheck", "tsc", "types"), strings.Contains(name, "type-check"):
		return model.CheckKindTypecheck
	case is("lint", "eslint", "shellcheck"):
		return model.CheckKindLint
	case is("build", "compile"):
		return model.CheckKindBuild
	case is("check", "verify", "validate"):
		return model.CheckKindLint
	}
	return ""
}

// goBool are the go flags without a value.
var goBool = []string{"-race", "-v", "-short", "-cover", "-failfast", "-json", "-a", "-x", "-n", "-c", "-benchmem", "-trimpath", "-work", "-msan", "-asan"}

var commonBool = []string{"-v", "-vv", "-q", "-x", "-u", "--fix", "--quiet", "--verbose", "--noEmit", "--strict", "--run", "--coverage", "-W"}

// targets returns the plain files and packages among args. The word after an option that is
// not known to stand alone is taken as its value and dropped.
func targets(args, boolFlags []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
		case strings.HasPrefix(a, "-"):
			if !strings.Contains(a, "=") && !slices.Contains(boolFlags, a) && !slices.Contains(commonBool, a) {
				i++
			}
		case plainArg(a):
			out = append(out, shortPath(a))
		case !envAssignment.MatchString(a):
			out = append(out, "…")
		}
	}
	return out
}

var plain = regexp.MustCompile(`^[\w./@*\[\]:~+-]{1,100}$`)

// plainArg reports whether a is an ordinary path or name: nothing expanded, assigned or quoted.
func plainArg(a string) bool {
	return plain.MatchString(a) && !strings.Contains(a, "://") && !strings.HasPrefix(a, "-")
}

func plainOr(a, other string) string {
	if plainArg(a) {
		return a
	}
	return other
}

// shortPath drops what differs between checkouts of the same repo: all but the last two parts
// of an absolute path.
func shortPath(p string) string {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") {
		parts := strings.Split(strings.Trim(path.Clean(p), "/"), "/")
		return strings.Join(parts[max(0, len(parts)-2):], "/")
	}
	if t := strings.TrimRight(p, "/"); t != "" {
		return t
	}
	return p
}

const maxTargets = 3

func makeLabel(tool string, files []string) string {
	files = slices.Clone(files)
	slices.Sort(files)
	files = slices.Compact(files)
	if len(files) > maxTargets {
		files = append(files[:maxTargets], "…")
	}
	files = slices.Compact(files)
	return truncate(strings.Join(append([]string{tool}, files...), " "), model.MaxCheckCommand)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// hasFlag reports whether args hold one of the flags, alone or as flag=value.
func hasFlag(args []string, flags ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		name, _, _ := strings.Cut(a, "=")
		return slices.Contains(flags, name)
	})
}
