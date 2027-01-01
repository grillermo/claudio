package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0 // tests act on a new task at once; newtask_hold_test.go covers the window
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

var askBody = model.AskRequest{
	Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/c/claudio"},
	Summary:   "testing",
	Questions: []model.QuestionInput{{Question: "Which color?", Header: "Color", Options: []model.Option{{Label: "Red"}, {Label: "Blue"}}}},
}

func askOne(t *testing.T, srv *httptest.Server) model.Question {
	t.Helper()
	resp := post(t, srv.URL+"/api/questions", askBody)
	defer resp.Body.Close()
	var qs []model.Question
	json.NewDecoder(resp.Body).Decode(&qs)
	if resp.StatusCode != 200 || len(qs) != 1 {
		t.Fatalf("ask: status %d, %d questions", resp.StatusCode, len(qs))
	}
	return qs[0]
}

func TestWaitReturnsWhenAnswered(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	type waitResult struct {
		Done      bool             `json:"done"`
		Questions []model.Question `json:"questions"`
	}
	got := make(chan waitResult, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("%s/api/wait?ids=%d&timeout=5", srv.URL, q.ID))
		if err != nil {
			return
		}
		defer resp.Body.Close()
		var wr waitResult
		json.NewDecoder(resp.Body).Decode(&wr)
		got <- wr
	}()
	time.Sleep(100 * time.Millisecond)
	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Blue"}, Source: "app"})
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("answer: %d", resp.StatusCode)
	}
	select {
	case wr := <-got:
		if !wr.Done || wr.Questions[0].Answer.Selected[0] != "Blue" {
			t.Fatalf("got %+v", wr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not return after the answer")
	}
}

func TestWaitTimesOutNotDone(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	resp, err := http.Get(fmt.Sprintf("%s/api/wait?ids=%d&timeout=1", srv.URL, q.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var wr struct{ Done bool }
	json.NewDecoder(resp.Body).Decode(&wr)
	if wr.Done {
		t.Fatal("want done=false on timeout")
	}
}

func TestSecondAnswerGets409(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	url := fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID)
	first := post(t, url, model.Answer{Selected: []string{"Red"}, Source: "terminal"})
	defer first.Body.Close()
	resp := post(t, url, model.Answer{Selected: []string{"Blue"}, Source: "app"})
	defer resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("want 409, got %d", resp.StatusCode)
	}
}

func TestInvalidAnswerGets422(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Green"}, Source: "app"})
	defer resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("want 422, got %d", resp.StatusCode)
	}
}

func TestWebSocketGetsCreatedEvent(t *testing.T) {
	srv := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	time.Sleep(50 * time.Millisecond) // let the server subscribe
	askOne(t, srv)
	var e model.Event
	if err := wsjson.Read(ctx, c, &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "question.created" || e.Question.Question != "Which color?" {
		t.Fatalf("got %+v", e)
	}
}

func TestListOpen(t *testing.T) {
	srv := newServer(t)
	askOne(t, srv)
	resp, err := http.Get(srv.URL + "/api/questions?status=open")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var qs []model.Question
	json.NewDecoder(resp.Body).Decode(&qs)
	if len(qs) != 1 || qs[0].App != "claudio" {
		t.Fatalf("got %+v", qs)
	}
}

type fakeNotifier struct {
	created chan int
	badges  chan int
	tasks   chan taskNote   // nil: task pushes are dropped
	reviews chan reviewNote // nil: review pushes are dropped
}

type reviewNote struct {
	review    model.Review
	event     string
	openCount int
}

func (f *fakeNotifier) NotifyReview(_ context.Context, r model.Review, event string, openCount int, _ ...int64) {
	if f.reviews != nil {
		f.reviews <- reviewNote{r, event, openCount}
	}
}

func (f *fakeNotifier) NotifyAgent(context.Context, model.Notification, *int64, ...int64) (int, error) {
	return 1, nil
}

type taskNote struct {
	task  model.Task
	event string
}

func (f *fakeNotifier) NotifyCreated(_ context.Context, created []model.Question, openCount int, _ ...map[int64]int64) {
	f.created <- openCount
}

func (f *fakeNotifier) NotifyBadge(_ context.Context, openCount int) {
	f.badges <- openCount
}

func (f *fakeNotifier) NotifyTask(_ context.Context, task model.Task, event string, _ ...int64) {
	if f.tasks != nil {
		f.tasks <- taskNote{task, event}
	}
}

func TestRegisterAndDeleteDevice(t *testing.T) {
	srv := newServer(t)
	resp := post(t, srv.URL+"/api/devices", model.Device{Token: "tok123", Environment: "production", Platform: "ios"})
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("want 204, got %d", resp.StatusCode)
	}
	bad := post(t, srv.URL+"/api/devices", model.Device{Token: "tok123", Environment: "bogus", Platform: "ios"})
	bad.Body.Close()
	if bad.StatusCode != 422 {
		t.Fatalf("want 422, got %d", bad.StatusCode)
	}
	req, _ := http.NewRequest("DELETE", srv.URL+"/api/devices/tok123", nil)
	del, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != 204 {
		t.Fatalf("want 204, got %d", del.StatusCode)
	}
}

func TestAskAndAnswerTriggerNotifier(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0 // tests act on a new task at once; newtask_hold_test.go covers the window
	t.Cleanup(func() { st.Close() })
	n := &fakeNotifier{created: make(chan int, 4), badges: make(chan int, 4)}
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), Notifier: n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	q := askOne(t, srv)
	select {
	case count := <-n.created:
		if count != 1 {
			t.Fatalf("want openCount=1, got %d", count)
		}
	case <-time.After(time.Second):
		t.Fatal("Notifier.NotifyCreated not called")
	}

	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Red"}, Source: "terminal"})
	resp.Body.Close()
	select {
	case count := <-n.badges:
		if count != 0 {
			t.Fatalf("want openCount=0, got %d", count)
		}
	case <-time.After(time.Second):
		t.Fatal("Notifier.NotifyBadge not called")
	}
}

func TestDeleteQuestion(t *testing.T) {
	srv := newServer(t)
	q := askOne(t, srv)
	del := func() int {
		req, _ := http.NewRequest("DELETE", fmt.Sprintf("%s/api/questions/%d", srv.URL, q.ID), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := del(); code != 409 {
		t.Fatalf("open question: want 409, got %d", code)
	}
	resp := post(t, fmt.Sprintf("%s/api/questions/%d/answer", srv.URL, q.ID), model.Answer{Selected: []string{"Red"}, Source: "app"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("answer: %d", resp.StatusCode)
	}
	if code := del(); code != 204 {
		t.Fatalf("answered question: want 204, got %d", code)
	}
	if code := del(); code != 404 {
		t.Fatalf("deleted question: want 404, got %d", code)
	}
}

// Q1: the user answers one of two questions and deletes it, then answers the other. The agent
// must get both answers instead of waiting forever.
func TestWaitReturnsAnAnswerDeletedFromTheInbox(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	input := func(q string) model.QuestionInput {
		return model.QuestionInput{Question: q, Header: "H", Options: []model.Option{{Label: "Red"}, {Label: "Blue"}}}
	}
	qs, _, err := st.Ask(model.AskRequest{Session: model.Session{ID: "s", Machine: "pc", Cwd: "/c/claudio"},
		Questions: []model.QuestionInput{input("One?"), input("Two?")}})
	if err != nil {
		t.Fatal(err)
	}
	red := model.Answer{Selected: []string{"Red"}, Source: "app"}
	if _, err := st.Answer(qs[0].ID, red); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteQuestion(qs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(qs[1].ID, red); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Done      bool
		Questions []model.Question
	}
	getJSON(t, fmt.Sprintf("%s/api/wait?ids=%d,%d&timeout=1", srv.URL, qs[0].ID, qs[1].ID), &out)
	if !out.Done || len(out.Questions) != 2 || out.Questions[0].Answer == nil {
		t.Fatalf("got %+v", out)
	}
	var listed []model.Question
	getJSON(t, srv.URL+"/api/questions?status=answered", &listed)
	if len(listed) != 1 || listed[0].ID != qs[1].ID {
		t.Fatalf("a deleted question is still listed: %+v", listed)
	}
	var mine []model.Question
	getJSON(t, srv.URL+"/api/questions?machine=pc&cwd=/c/claudio", &mine)
	if len(mine) != 1 || mine[0].ID != qs[1].ID {
		t.Fatalf("a deleted question is still in the session's cards: %+v", mine)
	}
	var graph model.AppGraph
	getJSON(t, srv.URL+"/api/apps/claudio/graph", &graph)
	if len(graph.Nodes) != 1 || graph.Nodes[0].ID != qs[1].ID {
		t.Fatalf("a deleted question is still in the graph: %+v", graph.Nodes)
	}
}

// Asking again after the user answered and deleted the card gets the same card and its answer,
// and announces nothing new.
func TestAskAgainReusesADeletedCard(t *testing.T) {
	_, st, _ := newCappedServer(t, 4)
	req := model.AskRequest{Session: model.Session{ID: "s", Machine: "pc", Cwd: "/c/claudio"},
		Questions: []model.QuestionInput{{Question: "One?", Header: "H", Options: []model.Option{{Label: "Red"}}}}}
	first, _, err := st.Ask(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(first[0].ID, model.Answer{Selected: []string{"Red"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteQuestion(first[0].ID); err != nil {
		t.Fatal(err)
	}
	all, created, err := st.Ask(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != first[0].ID || all[0].Answer == nil || len(created) != 0 {
		t.Fatalf("all %+v, created %+v", all, created)
	}
	if listed, err := st.List(model.StatusAnswered, 10); err != nil || len(listed) != 0 {
		t.Fatalf("the card is listed again: %+v %v", listed, err)
	}
}
