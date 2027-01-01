package runner

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// nudgePrefix starts every nudge; the transcript is searched for it to tell a session that was
// nudged before.
const nudgePrefix = "Claudio runner: nobody is reading this terminal"

// nudgeText is one line: a newline would submit half of it.
const nudgeText = nudgePrefix + ", so the user has not seen your question. Ask it again now with the claudio MCP server's " +
	"ask_question tool (or publish the document with create_review), then go on with the answer. " +
	"If you need nothing from the user, finish the work and call complete_task."

// defaultNudgePause is the wait after typing and after Enter. Claude Code takes an Enter that
// comes right behind the text for part of a paste.
const defaultNudgePause = time.Second

// nudge types nudgeText into the agent's input box and submits it. It types only when the
// screen shows an empty input box, which a permission or selection dialog replaces; the error
// says why it did not, or that the text was not taken.
func (r *Runner) nudge(ctx context.Context, session string) error {
	pause := r.NudgePause
	if pause <= 0 {
		pause = defaultNudgePause
	}
	tmux := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, r.TmuxBin, args...).Output()
		return string(out), err
	}
	// The pane's id, so that every step is about the same pane.
	out, err := tmux("display-message", "-p", "-t", "="+session+":", "#{pane_id} #{pane_in_mode}")
	f := strings.Fields(out)
	if err != nil || len(f) != 2 {
		return fmt.Errorf("cannot find its pane (%v)", err)
	}
	pane := f[0]
	box := func() (text string, shown bool, err error) {
		screen, err := tmux("capture-pane", "-p", "-e", "-J", "-t", pane)
		if err != nil {
			return "", false, fmt.Errorf("cannot read its pane: %w", err)
		}
		text, shown = inputBox(screen)
		return text, shown, nil
	}
	sleep := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
			return nil
		}
	}

	switch text, shown, err := box(); {
	case err != nil:
		return err
	case !shown:
		return errors.New("its screen shows no input box, maybe a dialog is open")
	case text != "":
		return errors.New("its input box holds unsent text")
	}
	if f[1] != "0" { // scrolled back: keys would move the view
		if _, err := tmux("send-keys", "-t", pane, "-X", "cancel"); err != nil {
			return fmt.Errorf("cannot leave copy mode: %w", err)
		}
	}
	if _, err := tmux("send-keys", "-t", pane, "-l", "--", nudgeText); err != nil {
		return fmt.Errorf("cannot type into it: %w", err)
	}
	if err := sleep(); err != nil {
		return err
	}
	if text, _, err := box(); err != nil {
		return err
	} else if !strings.HasPrefix(text, nudgePrefix[:20]) {
		return errors.New("its input box did not take the text")
	}
	for range 2 { // the second Enter is for one that became a line break
		if _, err := tmux("send-keys", "-t", pane, "Enter"); err != nil {
			return fmt.Errorf("cannot press Enter: %w", err)
		}
		for range 3 {
			if err := sleep(); err != nil {
				return err
			}
			if text, _, err := box(); err != nil {
				return err
			} else if !strings.HasPrefix(text, nudgePrefix[:20]) {
				return nil
			}
		}
	}
	return errors.New("the text was typed but not submitted")
}

var (
	oscSeq = regexp.MustCompile("\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)")
	csiSeq = regexp.MustCompile("^\x1b\\[([0-9;:?]*)([A-Za-z])")
)

// inputBox finds the agent's input box in a screen captured with its colors and returns what was
// typed in it. The placeholder or suggestion an empty box shows, dim or grey, does not count.
func inputBox(screen string) (text string, shown bool) {
	plain, typed := splitGhost(screen)
	top, end, shown := findBox(plain)
	if !shown {
		return "", false
	}
	body := strings.TrimLeft(strings.TrimSpace(strings.Join(typed[top:end], " ")), "❯>")
	return strings.Join(strings.Fields(body), " "), true
}

// withoutSuggestion returns a captured screen as plain text, its input box without the
// suggestion, which reads like a request the user typed.
func withoutSuggestion(screen string) string {
	plain, typed := splitGhost(screen)
	if top, end, ok := findBox(plain); ok {
		copy(plain[top:end], typed[top:end])
	}
	return strings.Join(plain, "\n")
}

// findBox returns the lines [top, end) of the last input box: the first starts with ❯ (Claude
// Code) or > (agy) right under a horizontal rule, and another rule follows. A permission or
// selection dialog has no line like that.
func findBox(plain []string) (top, end int, ok bool) {
	isRule := func(i int) bool { return strings.HasPrefix(plain[i], "───") }
	for top = len(plain) - 2; top > 0; top-- {
		if !isRule(top-1) || !(strings.HasPrefix(plain[top], "❯") || strings.HasPrefix(plain[top], ">")) {
			continue
		}
		for end = top + 1; end < len(plain); end++ {
			if isRule(end) {
				return top, end, true
			}
		}
		return 0, 0, false
	}
	return 0, 0, false
}

// splitGhost strips the escape sequences from a captured screen and returns its lines twice:
// whole, and with the dim and grey text blanked.
func splitGhost(screen string) (plain, typed []string) {
	s := oscSeq.ReplaceAllString(screen, "")
	var all, solid strings.Builder
	dim, grey := false, false
	for len(s) > 0 {
		if m := csiSeq.FindStringSubmatch(s); m != nil {
			s = s[len(m[0]):]
			if m[2] != "m" {
				continue
			}
			codes := strings.Split(m[1], ";")
			for i := 0; i < len(codes); i++ {
				switch c := codes[i]; c {
				case "", "0":
					dim, grey = false, false
				case "2":
					dim = true
				case "22":
					dim = false
				case "90":
					grey = true
				case "38", "48": // 38;5;N or 38;2;R;G;B
					if c == "38" {
						grey = false
					}
					if i+1 < len(codes) && codes[i+1] == "2" {
						i += 4
					} else {
						i += 2
					}
				default:
					if len(c) == 2 && (c[0] == '3' || c[0] == '9') {
						grey = false
					}
				}
			}
			continue
		}
		c := s[0]
		s = s[1:]
		all.WriteByte(c)
		if (dim || grey) && c != '\n' {
			c = ' '
		}
		solid.WriteByte(c)
	}
	return strings.Split(all.String(), "\n"), strings.Split(solid.String(), "\n")
}
