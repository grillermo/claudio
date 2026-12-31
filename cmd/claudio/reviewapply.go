package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// runReviewApply writes the user's edits of a review into the review's file in the current
// checkout. It commits nothing. On a conflict the file is left alone and the error names the
// passages; a file that already has the edits is left alone too.
func runReviewApply(baseURL string, client *http.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: claudio review-apply <review-id>")
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("claudio review-apply: %q is not a review id", args[0])
	}
	var rv model.Review
	if err := getJSON(client, fmt.Sprintf("%s/api/reviews/%d", baseURL, id), &rv); err != nil {
		return err
	}
	edits := len(reviewfile.Edits(rv))
	if edits == 0 {
		fmt.Fprintf(stdout, "review #%d has no edits\n", id)
		return nil
	}
	if rv.Path == "" {
		return fmt.Errorf("claudio review-apply: review #%d has no file; get_review returns its edited text", id)
	}
	edited, err := reviewfile.EditedText(rv)
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	file, err := documentHere(cwd, reviewfile.DocumentPath(rv))
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	home, _ := os.UserHomeDir()
	doc, err := reviewfile.Read(cwd, file, home) // the same path rules as publishing it
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	merged, err := reviewfile.MergeEdits(ctx, doc.Content, rv.Content, edited)
	if err != nil {
		return fmt.Errorf("claudio review-apply: %s was not changed: %w", doc.Path, err)
	}
	if merged == doc.Content {
		fmt.Fprintf(stdout, "%s already has the edits of review #%d\n", doc.Path, id)
		return nil
	}
	if err := os.WriteFile(file, []byte(merged), 0o644); err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	fmt.Fprintf(stdout, "wrote the edits of review #%d (%d) to %s\n", id, edits, doc.Path)
	return nil
}

// documentHere finds a review's document in the checkout around cwd (cwd itself outside git):
// a relative path starts at its root. It returns the resolved file, and refuses one that lies
// outside the checkout, whether by its name or through a symlink.
func documentHere(cwd, docPath string) (string, error) {
	root := cwd
	if out, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output(); err == nil {
		root = strings.TrimSuffix(string(out), "\n")
	}
	file := filepath.FromSlash(docPath)
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", docPath, err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(realRoot, real); err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s resolves to %s, outside this checkout (%s)", docPath, real, realRoot)
	}
	return real, nil
}

func getJSON(c *http.Client, url string, out any) error {
	resp, err := c.Get(url)
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("claudio: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return json.Unmarshal(data, out)
}
