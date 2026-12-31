package reviewfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Resolve finds a review's document in the checkout at root: a relative docPath starts there. It
// returns the file with its symlinks resolved, and refuses one that lies outside the checkout,
// whether by its name or through a symlink. Both the command and the runner write only there.
func Resolve(root, docPath string) (string, error) {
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

// ReplaceFile writes content to a new file beside file and renames it over file, keeping its
// mode, so that a failed write leaves the old text whole. A file that cannot be written is refused.
func ReplaceFile(file, content string) error {
	old, err := os.OpenFile(file, os.O_WRONLY, 0) // a rename alone would replace a read-only file
	if err != nil {
		return err
	}
	info, err := old.Stat()
	old.Close()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".review-apply-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing to remove once renamed
	_, err = tmp.WriteString(content)
	if err := errors.Join(err, tmp.Chmod(info.Mode().Perm()), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
