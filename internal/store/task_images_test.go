package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// upload stores a PNG of the given width and returns its hash.
func upload(t *testing.T, s *Store, width int) string {
	t.Helper()
	return putImage(t, s, "", width).SHA256
}

func hashes(task model.Task) []string {
	var out []string
	for _, i := range task.Images {
		out = append(out, i.SHA256)
	}
	return out
}

func wantImages(t *testing.T, s *Store, id int64, want ...string) {
	t.Helper()
	task, err := s.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashes(task); !reflect.DeepEqual(got, want) {
		t.Errorf("task %d (%s) has images %v, want %v", id, task.Title, got, want)
	}
}

func TestATaskKeepsItsImagesInPasteOrder(t *testing.T) {
	s, _ := newStore(t)
	s.PublicURL = "https://claudio.example"
	b, a := upload(t, s, 2), upload(t, s, 1)
	task, created, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "p", Images: []string{b, a, b}})
	if err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	want := []model.ReviewImage{
		{SHA256: b, Mime: "image/png", Width: 2, Height: 2, URL: "https://claudio.example/api/review-images/" + b},
		{SHA256: a, Mime: "image/png", Width: 1, Height: 2, URL: "https://claudio.example/api/review-images/" + a},
	}
	if !reflect.DeepEqual(task.Images, want) {
		t.Fatalf("created: %+v", task.Images)
	}
	if list, err := s.ListTasks("", ""); err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Images, want) {
		t.Fatalf("list: %+v %v", list, err)
	}
}

func TestBadTaskImagesAreRefused(t *testing.T) {
	s, _ := newStore(t)
	var many []string
	for w := 1; w <= model.MaxTaskImages+1; w++ {
		many = append(many, upload(t, s, w))
	}
	for name, c := range map[string]struct {
		images []string
		msg    string
	}{
		"never uploaded": {[]string{many[0], strings.Repeat("0", 64)}, "unknown image"},
		"not a hash":     {[]string{"../test.db"}, "unknown image"},
		"too many":       {many, "at most 10 images"},
	} {
		_, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "p", ClientKey: "k", Images: c.images})
		if !errors.Is(err, ErrInvalidTask) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 0 {
		t.Fatalf("a refused request made a task: %+v", ts)
	}
	// Ten is fine, and the refusals did not use up the key.
	if task, created, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "p", ClientKey: "k", Images: many[:10]}); err != nil || !created || len(task.Images) != 10 {
		t.Fatalf("%+v %v %v", task, created, err)
	}
}

func TestARetriedCreateKeepsTheSameImages(t *testing.T) {
	s, _ := newStore(t)
	a, b := upload(t, s, 1), upload(t, s, 2)
	req := model.CreateTaskRequest{App: "claudio", Prompt: "p", ClientKey: "k", Images: []string{a, b}}
	first, _, err := s.CreateTaskOnce(req)
	if err != nil {
		t.Fatal(err)
	}
	// The retry finds its task even when a file is gone.
	if err := os.Remove(filepath.Join(s.ImageDir, a)); err != nil {
		t.Fatal(err)
	}
	again, created, err := s.CreateTaskOnce(req)
	if err != nil || created || again.ID != first.ID || !reflect.DeepEqual(hashes(again), []string{a, b}) {
		t.Fatalf("retry: %+v %v %v", again, created, err)
	}
	req.Images = []string{b}
	if _, _, err := s.CreateTaskOnce(req); !errors.Is(err, ErrKeyReused) {
		t.Fatalf("same key, other images: %v", err)
	}
}

func TestSweepKeepsTheImagesOfTasks(t *testing.T) {
	s, now := newStore(t)
	a := upload(t, s, 1)
	task := addTask(t, s, model.CreateTaskRequest{Images: []string{a}})
	*now = now.Add(48 * time.Hour)
	if n, err := s.SweepImages(); err != nil || n != 0 || !s.HasImage(a) {
		t.Fatalf("sweep = %d %v", n, err)
	}
	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	var links int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_images`).Scan(&links); err != nil || links != 0 {
		t.Fatalf("%d links left, %v", links, err)
	}
	if n, err := s.SweepImages(); err != nil || n != 1 || s.HasImage(a) {
		t.Fatalf("sweep after the delete = %d %v", n, err)
	}
}

func TestEveryReplacementOfADraftGetsItsImages(t *testing.T) {
	s, _ := newStore(t)
	a, b := upload(t, s, 1), upload(t, s, 2)
	draft := addTask(t, s, model.CreateTaskRequest{Images: []string{b, a}})
	place := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "P", Reason: "new"}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "x", Title: "X", Prompt: "x", Placement: place}, {ClientID: "y", Title: "Y", Prompt: "y", Placement: place}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 3 { // X, Y and the project's deploy task
		t.Fatalf("tasks: %+v", res.Tasks)
	}
	for _, task := range res.Tasks {
		want := []string{b, a}
		if task.Kind == model.TaskKindDeploy { // the server's own, which replaces nothing
			want = nil
		}
		if !reflect.DeepEqual(hashes(task), want) {
			t.Errorf("%s in the result has %v, want %v", task.Title, hashes(task), want)
		}
		wantImages(t, s, task.ID, want...)
	}
	// Deleting the cancelled draft takes only its own links.
	if _, err := s.DeleteTask(draft.ID); err != nil {
		t.Fatal(err)
	}
	wantImages(t, s, res.Tasks[0].ID, b, a)
}

func TestTasksThatReplaceNothingGetNoImages(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Images: []string{upload(t, s, 1)}})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{{ClientID: "x", Title: "X", Prompt: "x"}}})
	if err != nil || len(res.Tasks) != 1 || res.Tasks[0].Images != nil {
		t.Fatalf("%+v %v", res.Tasks, err)
	}
	if got, _ := s.GetTask(draft.ID); len(got.Images) != 1 {
		t.Fatalf("draft: %+v", got.Images)
	}
}

func TestARevisionGivesItsInfoTasksImagesToWhatItChanges(t *testing.T) {
	f := newRevisionFixture(t)
	a, b, c := upload(t, f.s, 1), upload(t, f.s, 2), upload(t, f.s, 3)
	link := func(id int64, hash ...string) {
		t.Helper()
		imgs, err := f.s.useTaskImages(hash)
		if err == nil {
			err = f.s.linkTaskImages(id, imgs)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	link(f.info.ID, a, b)
	link(f.build.ID, c, a) // the edited task has images of its own, one of them the same
	r := f.propose(t)
	wantImages(t, f.s, f.build.ID, c, a) // a proposal changes nothing
	got := f.decide(t, r, model.ReviewDecisionApproved, "")
	wantImages(t, f.s, f.build.ID, c, a, b)
	wantImages(t, f.s, f.deploy.ID)
	wantImages(t, f.s, f.check.ID)
	added := 0
	for _, task := range got.Revision.Tasks {
		if task.Title == "Pair the TV" {
			added++
			if !reflect.DeepEqual(hashes(task), []string{a, b}) {
				t.Errorf("added task in the outcome: %v", hashes(task))
			}
			wantImages(t, f.s, task.ID, a, b)
		}
	}
	if added != 1 {
		t.Fatalf("outcome: %+v", got.Revision.Tasks)
	}
}

func TestMovingADraftKeepsItsImages(t *testing.T) {
	s, _ := newStore(t)
	a := upload(t, s, 1)
	draft := addTask(t, s, model.CreateTaskRequest{Images: []string{a}})
	moved, _ := moveTo(t, s, draft.ID, "mema")
	if moved.App != "mema" || !reflect.DeepEqual(hashes(moved), []string{a}) {
		t.Fatalf("%+v", moved)
	}
}

func TestOpenUpgradesDatabaseWithoutTaskImages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.db.Exec(`DROP TABLE task_images`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.GetTask(old.ID); err != nil || got.Images != nil {
		t.Fatalf("%+v %v", got, err)
	}
}
