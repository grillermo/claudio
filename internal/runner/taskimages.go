package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/reviewfile"
)

const (
	// taskImagesDirName is the folder, beside promptFileName in the worktree's own git dir, that
	// holds a task's images: it keeps the worktree clean and is removed with it.
	taskImagesDirName = "claudio-task-images"
	// orchestratorImagesDirName is the same for a pass, in the app's git dir. It is deleted when
	// the pass ends.
	orchestratorImagesDirName = "claudio-orchestrator-images"
	// taskImagesTimeout bounds the downloads for one prompt, which hold up the runner's next step.
	taskImagesTimeout = 60 * time.Second
)

// attachedImage is one image of a task as a prompt names it.
type attachedImage struct {
	model.ReviewImage        // with an absolute URL
	Path              string // the local copy; "" when it could not be downloaded
}

// image downloads a stored image from the server's own address, whatever its public URL is, and
// checks it against its hash.
func (c *Client) image(ctx context.Context, hash string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+model.ImagesPath+hash, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, review.MaxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, tail(data, 200))
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
		return nil, errors.New("the file does not match its SHA-256")
	}
	return data, nil
}

// saveImages downloads images into dir, which it creates. One that fails is logged and comes back
// without a Path: the prompt then gives its URL.
func (c *Client) saveImages(ctx context.Context, dir string, images []model.ReviewImage) []attachedImage {
	ctx, cancel := context.WithTimeout(ctx, taskImagesTimeout)
	defer cancel()
	out := make([]attachedImage, len(images))
	dirErr := os.MkdirAll(dir, 0o700)
	for i, img := range images {
		img.URL = reviewfile.AbsURL(c.BaseURL, img.URL)
		out[i].ReviewImage = img
		err := dirErr
		if err == nil {
			out[i].Path, err = c.saveImage(ctx, dir, i+1, img)
		}
		if err != nil {
			log.Printf("image %d (%s): %v", i+1, img.URL, err)
		}
	}
	return out
}

// saveImage writes image number n into dir and returns its path, or "" and why it could not.
func (c *Client) saveImage(ctx context.Context, dir string, n int, img model.ReviewImage) (string, error) {
	data, err := c.image(ctx, img.SHA256)
	if err != nil {
		return "", err
	}
	ext := ".png"
	if img.Mime == "image/jpeg" {
		ext = ".jpg"
	}
	path := filepath.Join(dir, fmt.Sprintf("image-%d%s", n, ext))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// gitDirPath is the absolute path of name inside the git dir of the checkout or worktree dir.
func gitDirPath(ctx context.Context, dir, name string) (string, error) {
	out, err := gitCmd(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", name)
	if err != nil {
		return "", fmt.Errorf("%v (%s)", err, strings.TrimSpace(out))
	}
	return strings.TrimSpace(out), nil
}

// attachTaskImages downloads a task's images into its worktree's git dir. Nothing here fails the
// task.
func (r *Runner) attachTaskImages(ctx context.Context, worktreePath string, task model.Task) []attachedImage {
	if len(task.Images) == 0 {
		return nil
	}
	dir, err := gitDirPath(ctx, worktreePath, taskImagesDirName)
	if err != nil {
		log.Printf("task #%d: no folder for its images: %v", task.ID, err)
		out := make([]attachedImage, len(task.Images))
		for i, img := range task.Images {
			img.URL = reviewfile.AbsURL(r.Client.BaseURL, img.URL)
			out[i].ReviewImage = img
		}
		return out
	}
	return r.Client.saveImages(ctx, dir, task.Images)
}

// imageLines lists images for a prompt, one per line in paste order.
func imageLines(images []attachedImage) string {
	var b strings.Builder
	for i, img := range images {
		if img.Path == "" {
			fmt.Fprintf(&b, "%d. This image could not be downloaded. Try to fetch it yourself from %s (%dx%d).\n", i+1, img.URL, img.Width, img.Height)
			continue
		}
		fmt.Fprintf(&b, "%d. %s (%dx%d)\n", i+1, img.Path, img.Width, img.Height)
	}
	return b.String()
}

// placedDraft is the draft the pass decides on or places, or nil when its job names none. It
// follows buildOrchestratorPrompt's Job section.
func placedDraft(graph model.AppGraph, job model.OrchestrateJob, decides *followUp) *model.Task {
	if decides != nil {
		if decides.info.ID == 0 { // feedback on a whole project
			return nil
		}
		return &decides.info
	}
	if job.InfoTaskID != 0 || job.ProjectID != 0 {
		return nil
	}
	if drafts := draftsToPlace(graph, job); len(drafts) > 0 {
		return &drafts[0]
	}
	return nil
}

// draftImagesSection downloads the images of the draft the pass is about and returns the prompt's
// section on them, "" without images. cleanup deletes the files. They go inside repoDir, the only
// place the agent is sure to be allowed to read.
func (o *Orchestrator) draftImagesSection(ctx context.Context, repoDir string, graph model.AppGraph, job model.OrchestrateJob, decides *followUp) (section string, cleanup func()) {
	cleanup = func() {}
	draft := placedDraft(graph, job, decides)
	if draft == nil || len(draft.Images) == 0 || o.SaveImages == nil {
		return "", cleanup
	}
	parent, err := gitDirPath(ctx, repoDir, orchestratorImagesDirName)
	if err != nil { // New App has no repo yet, only an empty folder
		parent = filepath.Join(repoDir, "."+orchestratorImagesDirName)
	}
	dir := filepath.Join(parent, fmt.Sprintf("job-%d", job.ID))
	cleanup = func() {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("orchestrate %s: delete the draft's images: %v", job.App, err)
		}
		_ = os.Remove(parent) // kept while another job has files there
	}
	images := o.SaveImages(ctx, dir, draft.Images)
	return fmt.Sprintf("\n## Images of Draft Task %d\nThe user attached these images to the draft: they are part of what it asks. Read each one before you decide.\n%s"+
		"Every task that replaces the draft, and every task a revision made from it adds or edits, gets these images by itself. Their prompts may refer to \"the attached images\" but must not name these paths, which are deleted after this pass.\n",
		draft.ID, imageLines(images)), cleanup
}
