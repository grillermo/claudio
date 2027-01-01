package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"claudio/internal/model"
)

// explainerPrompt wraps an explainer task's composed prompt with the reader's profile and the
// steps that deliver the explanation as a web page. It is built for one launch and never stored,
// so the profile stays out of Task.Prompt. The steps name only tools both agents have: agy
// loads none of the user's skills, and a Claude fallback gets the same text.
func explainerPrompt(taskID int64, prompt, profile string) string {
	var b strings.Builder
	if profile = strings.TrimSpace(profile); profile != "" {
		b.WriteString("## About the person you're explaining this to\n")
		b.WriteString(profile)
		b.WriteString("\n\nUse this to choose the depth, the vocabulary and the comparisons. It is private: never quote or mention it in the page, the notification or the summary.\n\n")
	}
	b.WriteString("## What to explain\n")
	b.WriteString(strings.TrimSpace(prompt))
	fmt.Fprintf(&b, `

## How to deliver the explanation
Your only job is to explain. Do not change anything in the repository: there is nothing to commit, merge or deploy, whatever the other sections say. Read whatever code, documents and history you need, check your claims against them, and then:
1. Make a directory outside the repository with `+"`mktemp -d`"+` and write the explanation there as one self-contained HTML page: inline CSS, no external assets, a viewport meta tag, a comfortable line length, clear headings, styled tables and code blocks, readable on a phone, in light and dark mode. Start with the short answer, then build it up. Use inline SVG for a diagram where one helps.
2. Publish the page with the file_server MCP server's upload_file tool: path is the page's absolute path, name is explainer-%d-<two or three words>.html, ensure_unique_name is true. Leave public out. The tool returns the page's https URL.
3. Send that URL to the user's phone, once, with this shell command: `+"`~/.local/bin/claudio notify --title \"<title>\" --link \"<url>\" --label \"Open\" \"<one line on what it explains>\"`"+`
4. Call the claudio MCP server's complete_task tool with a Markdown summary: the page as a Markdown link on the first line, then the explanation's main points as a short bullet list, then a Tests line that says none were needed.
Do these steps yourself, without the report or overexplain skill, which would send a second notification. If the upload fails, put the whole explanation in the complete_task summary, with the error, and send no link. If only the notification fails, say so in the summary with its error.
`, taskID)
	return b.String()
}

// composeExplainer fetches the profile and builds an explainer task's launch prompt. Without a
// reachable server the task still runs, untailored.
func (r *Runner) composeExplainer(ctx context.Context, taskID int64, prompt string) string {
	var profile string
	if r.Client != nil {
		s, err := r.Client.ExplainerSettings(ctx)
		if err != nil {
			log.Printf("task #%d: fetch the explainer profile failed (explaining without it): %v", taskID, err)
		}
		profile = s.Profile
	}
	return explainerPrompt(taskID, prompt, profile)
}

const (
	// agyUsageTimeout bounds the `agy usage` check before an explainer launch (it takes about 2 s).
	agyUsageTimeout = 10 * time.Second
	// defaultAgyStartWait is how long an explainer launch watches agy's pane for a failed start.
	defaultAgyStartWait = 20 * time.Second
	agyStartPoll        = time.Second
)

// launchExplainer starts an explainer task on agy whatever -agent-cmd says. When agy cannot run
// it (not installed, not set up, signed out, out of quota, or failing as it starts), the task
// runs on Claude instead and the reason is recorded as a model warning.
func (r *Runner) launchExplainer(ctx context.Context, worktreePath, branch string, taskID int64, taskEffort, prompt string, overrides model.ModelSettings) (launched, error) {
	fallback, cfg := mergeAgyConfig(r.AgyTaskModel, r.AgyTaskModels, overrides)
	mdl, _ := agyConfigForKind(model.TaskKindExplainer, fallback, cfg)
	// The quota that counts is that of the model agy will get; the launch records a rejection.
	flagModel, _ := agyConfigForKind(model.TaskKindExplainer, r.AgyTaskModel, r.AgyTaskModels)
	mdl, _ = r.chooseModel(ctx, model.AgentAgy, mdl, flagModel)

	why := r.agyUnavailable(ctx, mdl)
	if why == "" {
		log.Printf("task #%d: launching on agy (explainer)", taskID)
		l, err := r.launchAgyWithOverrides(ctx, worktreePath, branch, taskID, model.TaskKindExplainer, taskEffort, prompt, overrides)
		if err != nil {
			why = err.Error()
		} else if why = r.agyStartFailure(ctx, l.Session, prompt); why == "" {
			return l, nil
		} else {
			r.tmuxKillSession(ctx, l.Session)
		}
	}
	if err := ctx.Err(); err != nil {
		return launched{}, err // the runner is stopping: agy is not to blame
	}
	msg := fmt.Sprintf("Explainer task #%d ran on Claude because agy could not run it: %s.", taskID, strings.TrimRight(why, "."))
	log.Print(msg)
	r.recordModelWarning(ctx, model.ModelWarning{
		Agent: model.AgentAgy, Model: cmp.Or(mdl, "default"), Fallback: "Claude", TaskID: taskID, Message: msg,
	})
	return r.launchClautonWithOverrides(ctx, worktreePath, taskID, model.TaskKindExplainer, "", taskEffort, prompt, overrides)
}

// agyUnavailable says why agy cannot run a task on model mdl now, or returns "". Only a definite
// no counts: when `agy usage` fails for another reason (network, a timeout), agy gets its chance.
func (r *Runner) agyUnavailable(ctx context.Context, mdl string) string {
	bin, err := exec.LookPath(r.AgyBin)
	if err != nil {
		return fmt.Sprintf("agy not found (%s)", r.AgyBin)
	}
	if r.AgyConfigDir != "" {
		if err := EnsureAgySetup(r.AgyConfigDir); err != nil {
			return "agy is not set up: " + err.Error()
		}
	}
	uctx, cancel := context.WithTimeout(ctx, agyUsageTimeout)
	defer cancel()
	cmd := exec.CommandContext(uctx, bin, "usage")
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(strings.ToLower(string(out)), "sign in") {
			return "agy is not signed in"
		}
		log.Printf("agy usage failed (%v), trying agy anyway: %s", err, tail(out, 200))
		return ""
	}
	if mdl == "" {
		mdl = r.agyDefaultModel()
	}
	return agyQuotaSpent(string(out), mdl)
}

// agyDefaultModel is the model agy starts with when it gets no --model, by its display name
// ("Claude Sonnet 5.5 (Medium)"), or "" when unknown.
func (r *Runner) agyDefaultModel() string {
	if r.AgyDir == "" {
		return ""
	}
	var s struct {
		Model string `json:"model"`
	}
	if data, err := os.ReadFile(filepath.Join(r.AgyDir, "settings.json")); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s.Model
}

// agyQuotaSpent reads `agy usage`, one tab-separated line per limit ("Gemini Models", "Five Hour
// Limit Remaining", "57%", reset time), and says which limit of mdl's group is at 0%, or "".
// When mdl's group is unknown, every group must have a spent limit.
func agyQuotaSpent(usage, mdl string) string {
	group := ""
	switch m := strings.ToLower(mdl); {
	case strings.HasPrefix(m, "gemini"):
		group = "gemini"
	case strings.HasPrefix(m, "claude"), strings.HasPrefix(m, "gpt"):
		group = "claude"
	}
	groups, spent := map[string]bool{}, map[string]bool{}
	first := ""
	for _, line := range strings.Split(usage, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 || !strings.Contains(strings.ToLower(f[0]), group) {
			continue
		}
		groups[f[0]] = true
		if strings.TrimSpace(f[2]) == "0%" {
			spent[f[0]] = true
			first = cmp.Or(first, fmt.Sprintf("agy is out of quota (%s, %s: 0%%)", f[0], f[1]))
		}
	}
	if len(groups) == 0 || len(spent) < len(groups) {
		return ""
	}
	return first
}

// agyStartFailure watches a session just started for up to AgyStartWait and says why agy failed
// in it, or returns "" when nothing went wrong in that time.
func (r *Runner) agyStartFailure(ctx context.Context, session, prompt string) string {
	wait := r.AgyStartWait
	if wait == 0 {
		wait = defaultAgyStartWait
	}
	deadline := time.Now().Add(wait)
	for {
		if why := agyPaneFailure(r.capturePane(ctx, session), prompt); why != "" {
			return why
		}
		// An agy that exits with status 0 takes its session, and the pane, with it.
		if _, alive, err := r.sessionActivity(ctx, session); err == nil && !alive {
			return "agy ended its session as it started"
		}
		if !time.Now().Add(agyStartPoll).Before(deadline) {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(agyStartPoll):
		}
	}
}

var (
	// agyExited matches agyKeepPane's line only where it ends the pane, as it does while it waits
	// for a key.
	agyExited = regexp.MustCompile(`\[agy exited with status \d+ - press any key to close\]$`)
	// agyQuotaError matches agy's 429 messages: "5-hour third-party usage limit reached. Switch
	// to Gemini models or wait for your limit to reset. Resets in 4h50m10s." and "Individual
	// quota reached. Please upgrade your subscription … Resets in 28h32m35s."
	agyQuotaError   = regexp.MustCompile(`(?:[\w-]+ ){0,3}(?:usage limit|quota) reached\. .{0,160}?Resets in \d\w*`)
	agyQuotaReached = regexp.MustCompile(`(?:usage limit|quota) reached`)
)

const (
	agyNotSignedIn = "You are currently not signed in"
	agySignInMenu  = "Select login method"
)

// squash removes all white space, so text compares however a pane wrapped it.
func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// agyPaneFailure says why the agy session showing pane cannot go on, or returns "": it waits at
// the sign-in menu, it exited, or its quota ran out. The text is matched with its line breaks
// removed, because agy wraps long lines itself. The pane also shows the task's own prompt, which
// may quote these errors, so what the prompt already says is not counted.
func agyPaneFailure(pane, prompt string) string {
	text := strings.Join(strings.Fields(pane), " ")
	asked := squash(prompt)
	quoted := func(s string) bool { return strings.Contains(asked, squash(s)) }
	switch {
	case strings.Contains(text, agyNotSignedIn) && strings.Contains(text, agySignInMenu) &&
		!(quoted(agyNotSignedIn) && quoted(agySignInMenu)):
		return "agy is not signed in"
	case agyExited.MatchString(text):
		at := agyExited.FindStringIndex(text)
		return "agy exited as it started: " + tailString(strings.TrimSpace(text[:at[0]]), 300)
	}
	for _, m := range agyQuotaError.FindAllString(text, -1) {
		// Compared from the limit on: the words before it may be the pane's own.
		if at := agyQuotaReached.FindStringIndex(m); !quoted(m[at[0]:]) {
			return "agy is out of quota: " + m
		}
	}
	return ""
}
