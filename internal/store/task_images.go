package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"claudio/internal/model"
)

// The images of a task's request, in paste order. The files are in the store that reviews use
// (review_images.go); each link is enough to keep its file from the sweep.
const taskImageSchema = `
CREATE TABLE IF NOT EXISTS task_images (
	task_id  INTEGER NOT NULL,
	sha256   TEXT NOT NULL,
	position INTEGER NOT NULL,
	mime     TEXT NOT NULL,
	width    INTEGER NOT NULL,
	height   INTEGER NOT NULL,
	PRIMARY KEY (task_id, sha256)
);
CREATE INDEX IF NOT EXISTS task_images_sha ON task_images(sha256);
`

// ImageURL is the address of a stored image, relative without PublicURL.
func (s *Store) ImageURL(hash string) string { return s.PublicURL + model.ImagesPath + hash }

// taskImagesJSON is the SQL for the images of task t as a JSON array, without URL. It is part of
// the query that reads tasks, so a list of them needs no query per task.
const taskImagesJSON = `(SELECT json_group_array(json_object('sha256', i.sha256, 'mime', i.mime, 'width', i.width, 'height', i.height))
	FROM (SELECT * FROM task_images WHERE task_id=t.id ORDER BY position) i)`

// decodeTaskImages reads taskImagesJSON; nil when the task has no images.
func (s *Store) decodeTaskImages(raw string) ([]model.ReviewImage, error) {
	if raw == "[]" {
		return nil, nil
	}
	var out []model.ReviewImage
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].URL = s.ImageURL(out[i].SHA256)
	}
	return out, nil
}

// useTaskImages describes the stored files a new task is about to link, each once, and renews
// their time. Like UseImage it must not run inside a transaction.
func (s *Store) useTaskImages(hashes []string) ([]model.ReviewImage, error) {
	var distinct []string
	for _, h := range hashes {
		if slices.Contains(distinct, h) {
			continue
		}
		if len(distinct) == model.MaxTaskImages {
			return nil, fmt.Errorf("%w: a task takes at most %d images", ErrInvalidTask, model.MaxTaskImages)
		}
		distinct = append(distinct, h)
	}
	var out []model.ReviewImage
	for _, h := range distinct {
		img, err := s.UseImage(h)
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: unknown image %q: send it with PUT %s{sha256} first", ErrInvalidTask, h, model.ImagesPath)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, nil
}

// linkTaskImages links images to a new task, in order.
func (s *Store) linkTaskImages(taskID int64, images []model.ReviewImage) error {
	for i, img := range images {
		if _, err := s.db.Exec(`INSERT INTO task_images(task_id, sha256, position, mime, width, height) VALUES(?,?,?,?,?,?)`,
			taskID, img.SHA256, i, img.Mime, img.Width, img.Height); err != nil {
			return err
		}
	}
	return nil
}

// copyTaskImages gives task to the images of task from, after its own and without repeating one.
// MaxTaskImages limits a request, not this: dropping an image would lose part of what the user said.
func (s *Store) copyTaskImages(from, to int64) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO task_images(task_id, sha256, position, mime, width, height)
		SELECT ?, sha256, position + (SELECT COALESCE(MAX(position)+1, 0) FROM task_images WHERE task_id=?), mime, width, height
		FROM task_images WHERE task_id=? ORDER BY position`, to, to, from)
	return err
}
