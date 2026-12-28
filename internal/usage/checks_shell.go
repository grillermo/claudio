package usage

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"claudio/internal/model"
)

// exitStatus is the exit status of a command, when the transcript shows it.
type exitStatus struct {
	known bool
	code  int
}

func (e exitStatus) ok() bool     { return e.known && e.code == 0 }
func (e exitStatus) failed() bool { return e.known && e.code != 0 }

// checkRun is one executed check.
type checkRun struct {
	check
	result string
}

// checksOf lists the checks a Bash call executed, in order, with the result of each. It parses
// the command as the shell does, so a check named in an echo, a grep pattern, a heredoc or a
// commit message is not one.
func checksOf(c *bashCall) []checkRun {
	w := &checkWalker{call: c, found: failureMarkers(c.output)}
	if len(w.found) > 0 {
		probe := &checkWalker{call: c, found: w.found, probe: true}
		probe.script(c.command, exitStatus{}, shellOpts{})
		w.printers = probe.countPrinters()
	}
	w.script(c.command, c.exit, shellOpts{})
	w.applyMarkers()
	return w.runs
}

// shellOpts are the options that decide which exit statuses are visible.
type shellOpts struct{ errexit, pipefail bool }

type checkWalker struct {
	call     *bashCall
	found    []string       // failure markers the output holds
	printers map[string]int // how many checks of the whole call can have printed each of them
	probe    bool           // only lists the checks; no result is derived
	runs     []checkRun
	foreign  bool // also runs commands that are neither checks nor silent
	depth    int  // of nested bash -c scripts
}

// script walks a whole shell script whose exit status is exit.
func (w *checkWalker) script(src string, exit exitStatus, opts shellOpts) {
	if w.depth > 4 {
		return
	}
	w.depth++
	defer func() { w.depth-- }()
	if f := parseShell(src); f != nil {
		w.stmts(f.Stmts, exit, &opts)
	}
}

// parseShell parses src as Bash or, failing that, Zsh (the Bash tool runs the user's shell).
// nil when it is neither.
func parseShell(src string) *syntax.File {
	for _, lang := range []syntax.LangVariant{syntax.LangBash, syntax.LangZsh} {
		if f, err := syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(src), ""); err == nil {
			return f
		}
	}
	return nil
}

// stmts walks a list of statements; exit is the status of the last one.
func (w *checkWalker) stmts(list []*syntax.Stmt, exit exitStatus, opts *shellOpts) {
	busy := 0 // statements that can fail
	for _, s := range list {
		if !silent(s) {
			busy++
		}
	}
	for i, s := range list {
		st := exitStatus{}
		switch {
		case i == len(list)-1:
			st = exit
		case opts.errexit && (exit.ok() || busy == 1):
			st = exit // it went on to the end, or stopped at the only thing that can fail
		}
		if i+1 < len(list) {
			if e, first := w.echoedStatus(list[i+1]); e.known {
				if first {
					w.stmtPipeFirst(s, e, opts)
					continue
				}
				st = e
			}
		}
		w.stmt(s, st, opts)
	}
}

func (w *checkWalker) stmt(s *syntax.Stmt, exit exitStatus, opts *shellOpts) {
	if s.Background || s.Disown || s.Coprocess {
		exit = exitStatus{}
	}
	if s.Negated && exit.known {
		if exit.code == 0 {
			exit.code = 1
		} else {
			exit.code = 0
		}
	}
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		w.callExpr(c, len(s.Redirs) > 0, exit, opts)
	case *syntax.BinaryCmd:
		w.binary(c, exit, opts)
	case *syntax.Subshell:
		sub := *opts
		w.stmts(c.Stmts, exit, &sub)
	case *syntax.Block:
		w.stmts(c.Stmts, exit, opts)
	case *syntax.TimeClause:
		if c.Stmt != nil {
			w.stmt(c.Stmt, exit, opts)
		}
	case *syntax.IfClause:
		// Which branch ran is not known, but the first condition always does.
		w.stmts(c.Cond, exitStatus{}, opts)
		for b := c; b != nil; b = b.Else {
			if b != c {
				w.stmts(b.Cond, exitStatus{}, opts)
			}
			w.stmts(b.Then, exitStatus{}, opts)
		}
	case *syntax.WhileClause:
		w.stmts(c.Cond, exitStatus{}, opts)
		w.stmts(c.Do, exitStatus{}, opts)
	case *syntax.ForClause:
		w.stmts(c.Do, exitStatus{}, opts)
	case *syntax.CaseClause:
		for _, item := range c.Items {
			w.stmts(item.Stmts, exitStatus{}, opts)
		}
	case *syntax.DeclClause:
		for _, a := range c.Args {
			w.substitutions(a.Value, opts)
		}
	}
}

func (w *checkWalker) binary(c *syntax.BinaryCmd, exit exitStatus, opts *shellOpts) {
	switch c.Op {
	case syntax.AndStmt:
		w.and(c, exit, opts)
	case syntax.OrStmt:
		switch {
		case exit.failed(): // both failed
			w.stmt(c.X, exitStatus{known: true, code: 1}, opts)
			w.stmt(c.Y, exit, opts)
		case alwaysFails(c.Y): // `check || exit 1` keeps the status
			w.stmt(c.X, exit, opts)
		default:
			w.stmt(c.X, exitStatus{}, opts)
			w.stmt(c.Y, exitStatus{}, opts)
		}
	default: // a pipe: its status is that of the last command
		x := exitStatus{}
		if opts.pipefail && exit.ok() {
			x = exit
		}
		sub := *opts // every part of a pipe runs in a subshell
		w.stmt(c.X, x, &sub)
		w.stmt(c.Y, exit, &sub)
	}
}

// and walks X && Y. Its status tells both results on success; on failure one of them failed,
// and the output may tell which.
func (w *checkWalker) and(c *syntax.BinaryCmd, exit exitStatus, opts *shellOpts) {
	switch {
	case exit.ok():
		w.stmt(c.X, exit, opts)
		w.stmt(c.Y, exit, opts)
		return
	case silent(c.X) || !opts.pipefail && endsInFilter(c.X):
		w.stmt(c.X, exitStatus{known: true}, opts)
		w.stmt(c.Y, exit, opts)
		return
	case silent(c.Y):
		w.stmt(c.X, exit, opts)
		return
	}
	ownsX, ownsY := w.owns(c.X, *opts), w.owns(c.Y, *opts)
	switch {
	case ownsY: // Y ran, so X passed
		w.stmt(c.X, exitStatus{known: true}, opts)
		w.stmt(c.Y, exit, opts)
	case ownsX && !endsInPipe(c.X): // X failed, so Y did not run
		if !exit.known {
			exit = exitStatus{known: true, code: 1}
		}
		w.stmt(c.X, exit, opts)
	default:
		w.stmt(c.X, exitStatus{}, opts)
		w.stmt(c.Y, exitStatus{}, opts)
	}
}

// endsInPipe reports whether the status of s is that of the last command of a pipe, which says
// nothing about the check before it.
func endsInPipe(s *syntax.Stmt) bool {
	b, ok := s.Cmd.(*syntax.BinaryCmd)
	switch {
	case !ok:
		return false
	case b.Op == syntax.AndStmt || b.Op == syntax.OrStmt:
		return endsInPipe(b.Y)
	}
	return true
}

// endsInFilter reports whether s is a pipe into tail or head, which always succeeds.
func endsInFilter(s *syntax.Stmt) bool {
	b, ok := s.Cmd.(*syntax.BinaryCmd)
	if !ok || b.Op == syntax.AndStmt || b.Op == syntax.OrStmt {
		return false
	}
	last, ok := b.Y.Cmd.(*syntax.CallExpr)
	return ok && len(last.Args) > 0 && quietFilter[last.Args[0].Lit()]
}

// owns reports whether the output holds a failure marker that only a check inside s can have
// printed.
func (w *checkWalker) owns(s *syntax.Stmt, opts shellOpts) bool {
	if w.probe || len(w.found) == 0 {
		return false
	}
	probe := &checkWalker{call: w.call, found: w.found, depth: w.depth, probe: true}
	probe.stmt(s, exitStatus{}, &opts)
	for m, n := range probe.countPrinters() {
		if n == w.printers[m] {
			return true
		}
	}
	return false
}

// countPrinters counts, for each marker in the output, the checks that can have printed it.
func (w *checkWalker) countPrinters() map[string]int {
	out := map[string]int{}
	for _, m := range w.found {
		for _, r := range w.runs {
			if w.canPrint(r, m) {
				out[m]++
			}
		}
	}
	return out
}

func (w *checkWalker) canPrint(r checkRun, marker string) bool {
	if slices.Contains(r.markers, marker) {
		return true
	}
	// A go test whose build failed prints compile errors too, but always with its own FAIL.
	return marker == markGoCompile && slices.Contains(r.markers, markGoTest) && slices.Contains(w.found, markGoTest)
}

// stmtPipeFirst walks a statement of which only the status of the first command of its last
// pipe is known (${PIPESTATUS[0]}).
func (w *checkWalker) stmtPipeFirst(s *syntax.Stmt, first exitStatus, opts *shellOpts) {
	b, ok := s.Cmd.(*syntax.BinaryCmd)
	switch {
	case !ok:
		w.stmt(s, first, opts)
	case b.Op == syntax.AndStmt && silent(b.X):
		w.stmtPipeFirst(b.Y, first, opts)
	case b.Op == syntax.AndStmt || b.Op == syntax.OrStmt:
		w.stmt(s, exitStatus{}, opts)
	default:
		w.stmtPipeFirst(b.X, first, opts)
		w.stmt(b.Y, exitStatus{}, opts)
	}
}

// callExpr walks a simple command.
func (w *checkWalker) callExpr(c *syntax.CallExpr, redirected bool, exit exitStatus, opts *shellOpts) {
	if len(c.Args) == 0 {
		// `out=$(check)` has the status of the substitution.
		if len(c.Assigns) == 1 && c.Assigns[0].Value != nil {
			if cs := soleSubstitution(c.Assigns[0].Value); cs != nil {
				sub := shellOpts{pipefail: opts.pipefail}
				w.stmts(cs.Stmts, exit, &sub)
				return
			}
		}
		for _, a := range c.Assigns {
			w.substitutions(a.Value, opts)
		}
		return
	}
	for _, a := range c.Args {
		w.substitutions(a, opts)
	}
	args := make([]string, len(c.Args))
	for i, a := range c.Args {
		args[i] = wordText(a)
	}
	args = unwrap(args)
	if len(args) == 0 {
		return
	}
	switch name := baseName(args[0]); name {
	case "set", "setopt":
		setOptions(args[1:], opts)
		return
	case "bash", "sh", "zsh", "dash":
		if src, ok := inlineScript(args[1:]); ok {
			w.script(src, exit, shellOpts{})
			return
		}
	case "ssh":
		if src := remoteCommand(args[1:]); src != "" {
			w.script(src, exit, shellOpts{})
			return
		}
	}
	chk, ok := classify(args)
	if !ok {
		if !silentCommand(args) && !quietFilter[baseName(args[0])] {
			w.foreign = true
		}
		return
	}
	if exit.code == 126 || exit.code == 127 { // the tool is not installed: nothing was checked
		return
	}
	run := checkRun{check: chk, result: model.CheckUnknown}
	switch {
	case exit.ok() && chk.listsFailures:
		// Exits 0 whatever it finds: a pass is an empty list we would have seen.
		if !redirected && !slices.Contains(w.found, chk.markers[0]) {
			run.result = model.CheckPassed
		}
	case exit.ok():
		run.result = model.CheckPassed
	case exit.failed() && exit.code < 128: // from 128 on a signal ended it (timeout, kill)
		run.result = model.CheckFailed
	}
	w.runs = append(w.runs, run)
}

// substitutions walks the $(…) inside a word; their status is hidden.
func (w *checkWalker) substitutions(word *syntax.Word, opts *shellOpts) {
	if word == nil {
		return
	}
	syntax.Walk(word, func(n syntax.Node) bool {
		if cs, ok := n.(*syntax.CmdSubst); ok {
			sub := *opts
			w.stmts(cs.Stmts, exitStatus{}, &sub)
			return false
		}
		return true
	})
}

// applyMarkers settles unknown results from the failure markers in the output. A marker counts
// only when a single check can have written it.
func (w *checkWalker) applyMarkers() {
	settle := func(may func(checkRun) bool) {
		at := -1
		for i, r := range w.runs {
			if r.result == model.CheckPassed || !may(r) {
				continue
			}
			if at >= 0 {
				return
			}
			at = i
		}
		if at >= 0 {
			w.runs[at].result = model.CheckFailed
		}
	}
	for _, m := range w.found {
		settle(func(r checkRun) bool {
			// A list of files may also come from another command (git diff --name-only).
			return w.canPrint(r, m) && !(r.listsFailures && w.foreign)
		})
	}
	switch w.call.hidden {
	case "":
	case "tests":
		settle(func(r checkRun) bool { return r.kind == model.CheckKindTest })
	default:
		settle(func(checkRun) bool { return true })
	}
}

// echoedStatus reads the exit status that s prints of the statement before it, as in
// `go test; echo "exit $?"`. first is set when it is the status of the first command of a pipe.
func (w *checkWalker) echoedStatus(s *syntax.Stmt) (exit exitStatus, first bool) {
	c, ok := s.Cmd.(*syntax.CallExpr)
	if !ok || len(s.Redirs) > 0 || len(c.Args) < 2 || c.Args[0].Lit() != "echo" {
		return exitStatus{}, false
	}
	seen := false
	var pattern strings.Builder
	var add func(parts []syntax.WordPart)
	add = func(parts []syntax.WordPart) {
		for _, p := range parts {
			switch p := p.(type) {
			case *syntax.Lit:
				pattern.WriteString(regexp.QuoteMeta(p.Value))
			case *syntax.SglQuoted:
				pattern.WriteString(regexp.QuoteMeta(p.Value))
			case *syntax.DblQuoted:
				add(p.Parts)
			case *syntax.ParamExp:
				name, index := p.Param, ""
				if iw, ok := p.Index.(*syntax.Word); ok {
					index = iw.Lit()
				}
				switch {
				case name != nil && !seen && name.Value == "?":
					pattern.WriteString(`(\d{1,3})`)
					seen = true
				case name != nil && !seen && (name.Value == "PIPESTATUS" && index == "0" || name.Value == "pipestatus" && index == "1"):
					pattern.WriteString(`(\d{1,3})`)
					seen, first = true, true
				default:
					pattern.WriteString(`.*`)
				}
			default:
				pattern.WriteString(`.*`)
			}
		}
	}
	for i, a := range c.Args[1:] {
		if i > 0 {
			pattern.WriteString(" ")
		}
		add(a.Parts)
	}
	if !seen {
		return exitStatus{}, false
	}
	re, err := regexp.Compile(`(?m)^` + pattern.String() + `\r?$`)
	if err != nil {
		return exitStatus{}, false
	}
	// The output holds the text twice (content and stdout), so equal matches count as one; two
	// different ones are not attributable.
	code := ""
	for _, m := range re.FindAllStringSubmatch(w.call.output, -1) {
		if code != "" && code != m[1] {
			return exitStatus{}, false
		}
		code = m[1]
	}
	n, err := strconv.Atoi(code)
	return exitStatus{known: err == nil, code: n}, first
}

// silentNames are commands that prepare the shell or print: they do not fail in practice, so
// a failure of `cd ios && swift test` is the test's.
var silentNames = map[string]bool{
	"cd": true, "pushd": true, "popd": true, "echo": true, "printf": true, "true": true, ":": true,
	"source": true, ".": true, "set": true, "setopt": true, "unset": true, "export": true,
	"umask": true, "sleep": true, "date": true, "pwd": true, "mkdir": true,
}

// quietFilter are the pipe ends that add no lines of their own.
var quietFilter = map[string]bool{"tail": true, "head": true}

func silentCommand(args []string) bool { return silentNames[args[0]] }

// silent reports whether s only prepares the shell or prints.
func silent(s *syntax.Stmt) bool {
	if s.Negated {
		return false
	}
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		clean := true
		syntax.Walk(c, func(n syntax.Node) bool {
			if _, ok := n.(*syntax.CmdSubst); ok {
				clean = false
			}
			return clean
		})
		if !clean {
			return false
		}
		if len(c.Args) == 0 {
			return true
		}
		args := unwrap([]string{wordText(c.Args[0])})
		return len(args) == 1 && silentCommand(args) || len(c.Args) > 1 && c.Args[0].Lit() == "builtin" && silentNames[c.Args[1].Lit()]
	case *syntax.DeclClause:
		return true
	case *syntax.BinaryCmd:
		return c.Op == syntax.AndStmt && silent(c.X) && silent(c.Y)
	}
	return false
}

// alwaysFails reports whether s ends with a failure: `exit 1`, `false`, `{ echo no; exit 1; }`.
func alwaysFails(s *syntax.Stmt) bool {
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		if len(c.Args) == 0 {
			return false
		}
		switch c.Args[0].Lit() {
		case "false":
			return true
		case "exit", "return":
			return len(c.Args) == 2 && c.Args[1].Lit() != "0" && c.Args[1].Lit() != ""
		}
	case *syntax.Block:
		return len(c.Stmts) > 0 && alwaysFails(c.Stmts[len(c.Stmts)-1])
	case *syntax.Subshell:
		return len(c.Stmts) > 0 && alwaysFails(c.Stmts[len(c.Stmts)-1])
	}
	return false
}

func setOptions(args []string, opts *shellOpts) {
	for i, a := range args {
		on := !strings.HasPrefix(a, "+")
		switch {
		case a == "pipefail" || a == "errexit":
			if i > 0 {
				on = !strings.HasPrefix(args[i-1], "+")
			}
			if a == "pipefail" {
				opts.pipefail = on
			} else {
				opts.errexit = on
			}
		case len(a) > 1 && (a[0] == '-' || a[0] == '+') && a[1] != '-' && strings.Contains(a, "e"):
			opts.errexit = on
		}
	}
}

func soleSubstitution(w *syntax.Word) *syntax.CmdSubst {
	parts := w.Parts
	if len(parts) == 1 {
		if q, ok := parts[0].(*syntax.DblQuoted); ok {
			parts = q.Parts
		}
	}
	if len(parts) != 1 {
		return nil
	}
	cs, _ := parts[0].(*syntax.CmdSubst)
	return cs
}

// dynamic stands for the part of a word only the shell knows (a substitution or a special
// expansion). No label ever holds it: see plainArg.
const dynamic = "$_"

// wordText returns the text of a word after quote removal, with $NAME for its variables.
func wordText(w *syntax.Word) string {
	var b strings.Builder
	var add func(parts []syntax.WordPart, quoted bool)
	add = func(parts []syntax.WordPart, quoted bool) {
		for _, p := range parts {
			switch p := p.(type) {
			case *syntax.Lit:
				b.WriteString(unescape(p.Value, quoted))
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				add(p.Parts, true)
			case *syntax.ParamExp:
				if p.Param != nil && p.Index == nil && p.Exp == nil && p.Repl == nil && p.Slice == nil {
					b.WriteString("${" + p.Param.Value + "}")
				} else {
					b.WriteString(dynamic)
				}
			default:
				b.WriteString(dynamic)
			}
		}
	}
	add(w.Parts, false)
	return b.String()
}

func unescape(s string, quoted bool) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (!quoted || strings.IndexByte("\"\\$`\n", s[i+1]) >= 0) {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// inlineScript returns the script of `bash -c SCRIPT` (also -lc, -ec…).
func inlineScript(args []string) (string, bool) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			return "", false
		}
		if !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c") {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

// remoteCommand returns the command `ssh [options] host command…` runs, "" for none.
func remoteCommand(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			return strings.Join(args[i+1:], " ")
		}
		if len(a) == 2 && strings.Contains("BbcDEeFIiJLlmOoPpRSWw", a[1:]) {
			i++ // the option's value
		}
	}
	return ""
}
