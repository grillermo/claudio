package runner

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"claudio/internal/apppicker"
	"claudio/internal/model"
)

// setUpNewApp prepares a New App task before it runs: it picks the folder name from the task
// (apppicker.NewAppTarget), creates ~/c/<name> with a first commit on main and a private
// GitHub repo (createNewAppRepo), and moves the task to that app on the server. It returns
// the name; the task then runs in a worktree of the new repo like any other.
func (r *Runner) setUpNewApp(ctx context.Context, task model.Task) (string, error) {
	name, err := apppicker.NewAppTarget(task.Title, task.Prompt)
	if err != nil {
		return "", err
	}
	if err := r.createNewAppRepo(ctx, name, task.Title); err != nil {
		return "", fmt.Errorf("new app %q: %w", name, err)
	}
	if _, err := r.Client.RenameTaskApp(ctx, task.ID, name); err != nil {
		return "", fmt.Errorf("new app %q: created, but moving the task to it failed: %w", name, err)
	}
	log.Printf("task #%d: new app %q is ready in %s", task.ID, name, filepath.Join(r.AppsDir, name))
	return name, nil
}

// createNewAppRepo makes ~/c/<name> a git repo with a README committed on main, and gives it
// a private GitHub repo as origin. Every step is skipped when already done, so a launch that
// failed halfway can be retried: an existing folder or repo is reused, and a repo that
// already has an origin is left alone.
func (r *Runner) createNewAppRepo(ctx context.Context, name, title string) error {
	if err := apppicker.ValidateAppName(name); err != nil {
		return err
	}
	dir := filepath.Join(r.AppsDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if !fileExists(filepath.Join(dir, ".git")) {
		if out, err := gitCmd(ctx, dir, "init", "-b", "main"); err != nil {
			return fmt.Errorf("git init: %v (%s)", err, strings.TrimSpace(out))
		}
	}
	if _, err := gitCmd(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		readme := filepath.Join(dir, "README.md")
		if !fileExists(readme) {
			body := "# " + name + "\n"
			if t := strings.TrimSpace(title); t != "" {
				body += "\n" + t + "\n"
			}
			if err := os.WriteFile(readme, []byte(body), 0o644); err != nil {
				return err
			}
		}
		if out, err := gitCmd(ctx, dir, "add", "README.md"); err != nil {
			return fmt.Errorf("git add: %v (%s)", err, strings.TrimSpace(out))
		}
		if out, err := gitCmd(ctx, dir, "commit", "-m", "Initial commit"); err != nil {
			return fmt.Errorf("git commit: %v (%s)", err, strings.TrimSpace(out))
		}
	}
	if _, err := gitCmd(ctx, dir, "remote", "get-url", "origin"); err == nil {
		return nil // already has its GitHub repo
	}
	return r.createGitHubRepo(ctx, dir, name)
}

// createGitHubRepo gives dir a private GitHub repo named name as origin, with gh. A repo of
// that name that already exists on GitHub is reused rather than created.
func (r *Runner) createGitHubRepo(ctx context.Context, dir, name string) error {
	gh := r.GhBin
	if gh == "" {
		gh = "gh"
	}
	if _, err := exec.LookPath(gh); err != nil {
		return fmt.Errorf("the GitHub CLI (gh) is not installed on %s: install it and run `gh auth login`", r.machineName())
	}
	if _, err := r.runGh(ctx, gh, dir, "auth", "status"); err != nil {
		// gh's own output is left out: it can show token details.
		return fmt.Errorf("the GitHub CLI (gh) is not logged in on %s: run `gh auth login`", r.machineName())
	}
	if url, err := r.runGh(ctx, gh, dir, "repo", "view", name, "--json", "url", "--jq", ".url"); err == nil && strings.TrimSpace(url) != "" {
		remote := strings.TrimSpace(url) + ".git"
		if out, err := gitCmd(ctx, dir, "remote", "add", "origin", remote); err != nil {
			return fmt.Errorf("git remote add: %v (%s)", err, redactTokens(strings.TrimSpace(out)))
		}
		if out, err := gitCmd(ctx, dir, "push", "-u", "origin", "main"); err != nil {
			log.Printf("new app %q: reusing GitHub repo %s, but pushing main failed: %s", name, remote, redactTokens(strings.TrimSpace(out)))
		}
		return nil
	}
	if out, err := r.runGh(ctx, gh, dir, "repo", "create", name, "--private", "--source", dir, "--remote", "origin", "--push"); err != nil {
		return fmt.Errorf("gh repo create: %v (%s)", err, redactTokens(strings.TrimSpace(out)))
	}
	return nil
}

// runGh runs gh in dir and returns its combined output.
func (r *Runner) runGh(ctx context.Context, gh, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, gh, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

func (r *Runner) machineName() string {
	if r.Machine != "" {
		return r.Machine
	}
	return "this runner"
}

// tokenRE matches GitHub tokens (ghp_, gho_, ghu_, ghs_, ghr_, github_pat_) and credentials
// in URLs, so an error message never carries one.
var tokenRE = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{10,}|github_pat_[A-Za-z0-9_]{10,})\b|//[^/\s:@]+:[^/\s@]+@`)

func redactTokens(s string) string {
	return tokenRE.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "//") {
			return "//[redacted]@"
		}
		return "[redacted]"
	})
}
