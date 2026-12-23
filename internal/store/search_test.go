package store

import (
	"fmt"
	"testing"
	"time"

	"claudio/internal/model"
)

type docFields struct {
	id                                                    int64
	title, project, session, app, branch, summary, prompt string
}

func (f docFields) doc() searchDoc {
	return newSearchDoc(f.id, 0, f.title, f.project, f.session, f.app, f.branch, f.summary, f.prompt)
}

func TestScoreTaskMatches(t *testing.T) {
	task := docFields{
		id:      203,
		title:   "Fix this problem button on task details",
		project: "Completed list search",
		session: "claudio-task-203",
		app:     "claudio",
		branch:  "claudio/task-203",
		summary: "Added a button that opens a fix task",
		prompt:  "When a task fails, show a Fix this problem button in TaskDetailView.",
	}.doc()
	for _, tc := range []struct {
		q     string
		match bool
	}{
		{"button", true},         // exact word
		{"BUTTON", true},         // case-insensitive
		{"butt", true},           // word prefix
		{"etail", true},          // substring
		{"buton", true},          // one deletion
		{"buttno", true},         // swap
		{"detials", true},        // swap in a 7-letter word
		{"probelm buton", true},  // two typos, two tokens
		{"tdet", true},           // subsequence from a word start ("task details")
		{"cmpl srch", true},      // subsequences in the project title
		{"203", true},            // id
		{"#203", true},           // id with a hash
		{"taskdetailview", true}, // prompt only
		{"opens", true},          // summary only
		{"button zebra", false},  // every token must match
		{"zebra", false},         // nothing
		{"bxq", false},           // short tokens get no typo allowance
		{"", false},              // empty query
		{"#", false},             // nothing but punctuation
		{"xyzzyplugh", false},    // long nonsense
	} {
		got := scoreTask(task, queryTokens(tc.q)) > 0
		if got != tc.match {
			t.Errorf("%q: want match=%v, got %v (score %d)", tc.q, tc.match, got, scoreTask(task, queryTokens(tc.q)))
		}
	}
}

func TestScoreTaskOrdersMatchKinds(t *testing.T) {
	score := func(title, q string) int {
		return scoreTask(docFields{id: 1, title: title}.doc(), queryTokens(q))
	}
	exact := score("deploy the app", "deploy")
	prefix := score("deploying the app", "deploy")
	substring := score("redeploy the app", "deploy")
	subseq := score("deep ploy", "deploy")
	typo1 := score("dpeloy the app", "deploy")
	typo2 := score("dpeolys the app", "deploys")
	for _, step := range []struct {
		name   string
		hi, lo int
	}{
		{"exact > prefix", exact, prefix},
		{"prefix > substring", prefix, substring},
		{"substring > subsequence", substring, subseq},
		{"subsequence > one typo", subseq, typo1},
		{"one typo > two typos", typo1, typo2},
	} {
		if step.lo <= 0 || step.hi <= step.lo {
			t.Errorf("%s: want %d > %d > 0", step.name, step.hi, step.lo)
		}
	}
}

func TestScoreTaskWeighsFields(t *testing.T) {
	q := queryTokens("search")
	title := scoreTask(docFields{id: 1, title: "search box"}.doc(), q)
	project := scoreTask(docFields{id: 1, project: "search box"}.doc(), q)
	branch := scoreTask(docFields{id: 1, branch: "search-box"}.doc(), q)
	prompt := scoreTask(docFields{id: 1, prompt: "add a search box"}.doc(), q)
	summary := scoreTask(docFields{id: 1, summary: "added search"}.doc(), q)
	if title != project || title <= branch || branch <= prompt || prompt != summary || prompt <= 0 {
		t.Fatalf("want title = project > branch > prompt = summary > 0, got %d %d %d %d %d", title, project, branch, prompt, summary)
	}
	// Long fields do not match by subsequence: a prompt holds the letters of almost anything.
	if s := scoreTask(docFields{id: 1, prompt: "some rather long text"}.doc(), queryTokens("srt")); s != 0 {
		t.Fatalf("want no subsequence match in the prompt, got %d", s)
	}
}

func TestScoreTaskIDMatchBeatsText(t *testing.T) {
	q := queryTokens("#203")
	byID := scoreTask(docFields{id: 203, title: "unrelated"}.doc(), q)
	byText := scoreTask(docFields{id: 7, title: "203 in a title", branch: "task-203"}.doc(), q)
	if byID <= byText || byText <= 0 {
		t.Fatalf("want the id match above the text match above 0, got %d and %d", byID, byText)
	}
	if s := scoreTask(docFields{id: 2030, title: "x"}.doc(), q); s != 0 {
		t.Fatalf("want 2030 not to match 203, got %d", s)
	}
}

func TestScoreTaskMultiTokenAddsUp(t *testing.T) {
	both := scoreTask(docFields{id: 1, title: "pull to refresh search"}.doc(), queryTokens("search refresh"))
	one := scoreTask(docFields{id: 1, title: "search box", prompt: "refresh"}.doc(), queryTokens("search refresh"))
	if both <= one || one <= 0 {
		t.Fatalf("want both-in-title %d > split %d > 0", both, one)
	}
}

func TestScoreTaskFoldsAccents(t *testing.T) {
	if scoreTask(docFields{id: 1, title: "Canción del año"}.doc(), queryTokens("cancion ano")) == 0 {
		t.Fatal("want accents folded")
	}
}

// searchTask creates a done task with the given fields at the given time.
func searchTask(t *testing.T, s *Store, now *time.Time, at time.Time, req model.CreateTaskRequest) model.Task {
	t.Helper()
	if req.App == "" {
		req.App = "claudio"
	}
	if req.Prompt == "" {
		req.Prompt = "go"
	}
	task, err := s.CreateTask(req)
	if err != nil {
		t.Fatal(err)
	}
	*now = at
	// PATCH done only resolves a task that needs review: draft -> done is refused.
	setStatus(t, s, task.ID, model.TaskStatusNeedsReview)
	done := model.TaskStatusDone
	task, err = s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &done})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func walkSearch(t *testing.T, s *Store, q string, limit int) []int64 {
	t.Helper()
	var got []int64
	var before *model.SearchCursor
	seen := map[int64]bool{}
	for pages := 0; ; pages++ {
		if pages > 50 {
			t.Fatal("paging does not end")
		}
		page, err := s.SearchDoneTasks(q, limit, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Tasks) > limit {
			t.Fatalf("page of %d over limit %d", len(page.Tasks), limit)
		}
		for _, task := range page.Tasks {
			if seen[task.ID] {
				t.Fatalf("task %d on two pages", task.ID)
			}
			seen[task.ID] = true
			got = append(got, task.ID)
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatalf("last page has a cursor %q", page.NextCursor)
			}
			return got
		}
		c, err := model.ParseSearchCursor(page.NextCursor)
		if err != nil {
			t.Fatal(err)
		}
		before = &c
	}
}

func TestSearchDoneTasksRanksAndPages(t *testing.T) {
	s, now := newStore(t)
	base := *now
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Completed search"})
	if err != nil {
		t.Fatal(err)
	}
	inPrompt := searchTask(t, s, now, base.Add(5*time.Hour), model.CreateTaskRequest{Title: "Pull to refresh", Prompt: "add a search box"})
	inTitleOld := searchTask(t, s, now, base.Add(1*time.Hour), model.CreateTaskRequest{Title: "Search box"})
	inTitleNew := searchTask(t, s, now, base.Add(2*time.Hour), model.CreateTaskRequest{Title: "Search box"})
	inProject := searchTask(t, s, now, base.Add(3*time.Hour), model.CreateTaskRequest{Title: "Go half", ProjectID: &proj.ID})
	typo := searchTask(t, s, now, base.Add(4*time.Hour), model.CreateTaskRequest{Title: "Seach results"})
	searchTask(t, s, now, base.Add(6*time.Hour), model.CreateTaskRequest{Title: "Unrelated"})
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Search draft", Prompt: "go"}); err != nil {
		t.Fatal(err)
	}

	// Title/project exact matches tie on score: newest first, then the typo, then the prompt.
	want := []int64{inProject.ID, inTitleNew.ID, inTitleOld.ID, typo.ID, inPrompt.ID}
	for _, limit := range []int{1, 2, 3, 10} {
		got := walkSearch(t, s, "search", limit)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("limit %d: want %v, got %v", limit, want, got)
		}
	}

	if got := walkSearch(t, s, fmt.Sprintf("#%d", typo.ID), 5); len(got) == 0 || got[0] != typo.ID {
		t.Fatalf("want task %d first for its id, got %v", typo.ID, got)
	}
	page, err := s.SearchDoneTasks("search", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if page.Tasks[0].ProjectID == nil || page.Tasks[0].Title != "Go half" {
		t.Fatalf("want full task rows, got %+v", page.Tasks[0])
	}
}

func TestSearchDoneTasksEmptyAndInvalid(t *testing.T) {
	s, now := newStore(t)
	searchTask(t, s, now, now.Add(time.Minute), model.CreateTaskRequest{Title: "a"})
	for _, q := range []string{"zebra", "  ", "#"} {
		page, err := s.SearchDoneTasks(q, 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		if page.Tasks == nil || len(page.Tasks) != 0 || page.HasMore {
			t.Fatalf("%q: want an empty non-nil page, got %+v", q, page)
		}
	}
	if _, err := s.SearchDoneTasks("a", 0, nil); err == nil {
		t.Fatal("want an error for limit 0")
	}
}

func TestSearchCursorRoundTrip(t *testing.T) {
	c := model.SearchCursor{Score: 300, CompletedAt: 1766232000000, ID: 42}
	got, err := model.ParseSearchCursor(c.String())
	if err != nil || got != c {
		t.Fatalf("want %+v, got %+v (%v)", c, got, err)
	}
	for _, bad := range []string{"", "1:2", "1:2:3", "s1:2", "sx:1:2", "s1:y:2", "s1:2:z", "s1:2:3:4"} {
		if _, err := model.ParseSearchCursor(bad); err == nil {
			t.Fatalf("want an error for %q", bad)
		}
	}
	if _, err := model.ParseTaskCursor(c.String()); err == nil {
		t.Fatal("want a search cursor not to parse as a done-list cursor")
	}
}

// BenchmarkSearchScoring is one search's Go work at the candidate cap scale: folding and
// splitting 3000 tasks with full-length prompts and summaries of distinct words, and scoring
// a two-token query with typos (the slowest path: no substring hits).
func BenchmarkSearchScoring(b *testing.B) {
	long := func(seed int) string {
		out := ""
		for i := 0; len(out) < longFieldChars; i++ {
			out += fmt.Sprintf("w%dx%d lorem%d ", seed, i, i%50)
		}
		return out[:longFieldChars]
	}
	type raw struct{ title, session, branch, summary, prompt string }
	rows := make([]raw, 3000)
	for i := range rows {
		rows[i] = raw{fmt.Sprintf("Task number %d about things", i), fmt.Sprintf("claudio-task-%d", i),
			fmt.Sprintf("claudio/task-%d", i), long(i), long(i + 1)}
	}
	toks := queryTokens("serach refrsh")
	for b.Loop() {
		for i, r := range rows {
			scoreTask(newSearchDoc(int64(i), 0, r.title, "Some project", r.session, "claudio", r.branch, r.summary, r.prompt), toks)
		}
	}
}

// SearchTasks ranks tasks of the given statuses with the same scoring as the done search.
func TestSearchTasksByStatus(t *testing.T) {
	s, now := newStore(t)
	done := searchTask(t, s, now, now.Add(time.Hour), model.CreateTaskRequest{Title: "Search box"})
	draft, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Search draft", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	ids := func(statuses []string) []int64 {
		t.Helper()
		page, err := s.SearchTasks("search", statuses, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, task := range page.Tasks {
			out = append(out, task.ID)
		}
		return out
	}
	if got := ids(model.ActiveTaskStatuses); fmt.Sprint(got) != fmt.Sprint([]int64{draft.ID}) {
		t.Fatalf("active: want [%d], got %v", draft.ID, got)
	}
	// Equal scores: the done task (completed_at set) comes before the unfinished draft.
	all := append([]string{model.TaskStatusDone}, model.ActiveTaskStatuses...)
	if got := ids(all); fmt.Sprint(got) != fmt.Sprint([]int64{done.ID, draft.ID}) {
		t.Fatalf("all: want [%d %d], got %v", done.ID, draft.ID, got)
	}
	if _, err := s.SearchTasks("search", nil, 10, nil); err == nil {
		t.Fatal("want an error for no statuses")
	}
}
