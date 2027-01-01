// Command devserver serves the embedded review pages against an in-memory fake of the review
// API (spec sections 7.2 and 8), so the page can be tried in a browser or on the phone before
// the real routes exist. Review 1 is a superseded v1, review 2 the open v2 of the same
// document. -doc adds review 3, an open review of any markdown file. Nothing persists.
// Deciding prints review.Feedback to stdout.
//
//	go run ./internal/api/reviewui/devserver -addr 127.0.0.1:4611
//	go run ./internal/api/reviewui/devserver -doc docs/examples/sample-doc-for-dropdown-review.md
//	go run ./internal/api/reviewui/devserver -doc docs/examples/sample-doc-with-images.md
package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"claudio/internal/api/reviewui"
	"claudio/internal/model"
	"claudio/internal/review"
)

//go:embed testdata/v1.md testdata/v2.md
var fixtures embed.FS

type annotation struct {
	ID          int64     `json:"id"`
	ReviewID    int64     `json:"review_id"`
	Kind        string    `json:"kind"`
	StartBlock  string    `json:"start_block"`
	EndBlock    string    `json:"end_block"`
	StartOffset int       `json:"start_offset"`
	EndOffset   int       `json:"end_offset"`
	Quote       string    `json:"quote"`
	Prefix      string    `json:"prefix,omitempty"`
	Suffix      string    `json:"suffix,omitempty"`
	LineStart   int       `json:"line_start"`
	LineEnd     int       `json:"line_end"`
	Body        string    `json:"body,omitempty"`
	Source      string    `json:"source"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type rev struct {
	ID               int64          `json:"id"`
	PreviousReviewID *int64         `json:"previous_review_id,omitempty"`
	NextReviewID     *int64         `json:"next_review_id,omitempty"`
	Version          int            `json:"version"`
	RevisionTaskID   *int64         `json:"revision_task_id,omitempty"`
	Machine          string         `json:"machine,omitempty"`
	App              string         `json:"app"`
	Path             string         `json:"path,omitempty"`
	Title            string         `json:"title"`
	Summary          string         `json:"summary"`
	ChangeSummary    string         `json:"change_summary,omitempty"`
	DiffSummary      string         `json:"diff_summary,omitempty"`
	Status           string         `json:"status"`
	Decision         string         `json:"decision,omitempty"`
	Note             string         `json:"note,omitempty"`
	DecidedSource    string         `json:"decided_source,omitempty"`
	AnnotationCount  int            `json:"annotation_count"`
	URL              string         `json:"url"`
	Editable         bool           `json:"editable,omitempty"`
	Content          string         `json:"content,omitempty"`
	Blocks           []review.Block `json:"blocks,omitempty"`
	Annotations      []annotation   `json:"annotations,omitempty"`
	Answers          []answer       `json:"answers,omitempty"`

	stored map[string]review.ImageSource // the document's pictures, to draw a block again
}

type answer struct {
	Block    string `json:"block"`
	Selected []int  `json:"selected"`
}

type image struct {
	data []byte
	mime string
}

type server struct {
	mu      sync.Mutex
	revs    map[int64]*rev
	anns    map[int64][]annotation
	picks   map[int64]map[string][]int
	images  map[string]image // sha256 -> a picture of the -doc document
	nextAnn int64
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func newServer() *server {
	v1 := string(must(fixtures.ReadFile("testdata/v1.md")))
	v2 := string(must(fixtures.ReadFile("testdata/v2.md")))
	id1, id2 := int64(1), int64(2)
	s := &server{revs: map[int64]*rev{}, anns: map[int64][]annotation{}, picks: map[int64]map[string][]int{}, images: map[string]image{}, nextAnn: 1}
	s.revs[1] = &rev{
		ID: 1, NextReviewID: &id2, Version: 1, App: "claudio", Machine: "pc", Path: "docs/pocket-gardens.md",
		Title: "Pocket Gardens — design", Summary: "A fake spec for trying the review page.",
		Status: "superseded", URL: "/r/1", Content: v1, Blocks: must(review.Render(v1)),
	}
	s.revs[2] = &rev{
		ID: 2, PreviousReviewID: &id1, Version: 2, App: "claudio", Machine: "pc", Path: "docs/pocket-gardens.md",
		Title: "Pocket Gardens — design", Summary: "A fake spec for trying the review page.",
		ChangeSummary: "Added the relative-date goal and a season factor.",
		DiffSummary:   review.Summarize(v1, v2).String(),
		Status:        "open", URL: "/r/2", Content: v2, Blocks: must(review.Render(v2)),
	}
	return s
}

// addDoc adds review 3: an open v1 review of the markdown file at path.
func (s *server) addDoc(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	stored := s.loadImages(filepath.Dir(path), string(b))
	blocks, err := review.RenderImages(string(b), stored)
	if err != nil {
		return err
	}
	s.revs[3] = &rev{
		ID: 3, Version: 1, App: "claudio", Machine: "pc", Path: path,
		Title: filepath.Base(path), Summary: "A document loaded with -doc.",
		Status: "open", URL: "/r/3", Content: string(b), Blocks: blocks, stored: stored,
	}
	return nil
}

// loadImages reads the document's local images from dir, so the page shows them as the server
// would. One that cannot be used is logged and shows as "Image not available".
func (s *server) loadImages(dir, src string) map[string]review.ImageSource {
	stored := map[string]review.ImageSource{}
	for _, img := range review.Images(src) {
		if img.Kind != review.RefLocal {
			continue
		}
		name, err := url.PathUnescape(img.Ref)
		if err != nil {
			name = img.Ref
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			log.Printf("line %d: %v", img.Line, err)
			continue
		}
		mime, width, height, err := review.CheckImage(data)
		if err != nil {
			log.Printf("line %d: %s: %v", img.Line, img.Ref, err)
			continue
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		s.images[hash] = image{data, mime}
		stored[img.Ref] = review.ImageSource{URL: "/api/review-images/" + hash, Width: width, Height: height}
	}
	return stored
}

// get returns a copy of review id, or false. Callers hold s.mu.
func (s *server) get(id int64, full bool) (rev, bool, error) {
	r, ok := s.revs[id]
	if !ok {
		return rev{}, false, nil
	}
	c := *r
	c.AnnotationCount = len(s.anns[id])
	c.Editable = c.Status == "open"
	if full {
		var err error
		if c.Blocks, err = s.drawBlocks(r); err != nil {
			return rev{}, true, err
		}
		c.Annotations = append([]annotation{}, s.anns[id]...)
		for b, sel := range s.picks[id] {
			c.Answers = append(c.Answers, answer{b, sel})
		}
	} else {
		c.Content, c.Blocks = "", nil
	}
	return c, true, nil
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/reviews", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []rev{}
		for id := int64(2); id >= 1; id-- {
			c, _, _ := s.get(id, false) // a brief review draws nothing
			out = append(out, c)
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("GET /api/reviews/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := pathID(r, "id")
		s.mu.Lock()
		defer s.mu.Unlock()
		c, ok, err := s.get(id, true)
		if !ok {
			writeErr(w, 404, "no such review")
			return
		}
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, c)
	})
	mux.HandleFunc("GET /api/reviews/{id}/diff", func(w http.ResponseWriter, r *http.Request) {
		id, _ := pathID(r, "id")
		s.mu.Lock()
		defer s.mu.Unlock()
		cur, ok := s.revs[id]
		if !ok || cur.PreviousReviewID == nil {
			writeErr(w, 404, "no previous version")
			return
		}
		prev := s.revs[*cur.PreviousReviewID]
		before, err := s.textWithEdits(prev)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		hunks := review.Diff(before, cur.Content)
		if hunks == nil {
			hunks = []review.Hunk{}
		}
		writeJSON(w, 200, map[string]any{"from": prev.ID, "to": cur.ID, "hunks": hunks})
	})
	mux.HandleFunc("GET /api/review-images/{sha256}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		img, ok := s.images[r.PathValue("sha256")]
		s.mu.Unlock()
		if !ok {
			writeErr(w, 404, "image not found")
			return
		}
		w.Header().Set("Content-Type", img.mime)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(img.data)
	})
	mux.HandleFunc("POST /api/reviews/{id}/annotations", s.jsonOnly(s.addAnnotation))
	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.patchAnnotation))
	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.deleteAnnotation))
	mux.HandleFunc("PUT /api/reviews/{id}/answers/{block}", s.jsonOnly(s.putAnswer))
	mux.HandleFunc("PUT /api/reviews/{id}/edits/{block}", s.jsonOnly(s.putEdit))
	mux.HandleFunc("POST /api/reviews/{id}/decision", s.jsonOnly(s.decide))
	reviewui.Mount(mux)
	return mux
}

// jsonOnly enforces the CSRF rule of spec section 12 so the page's headers are checked too.
func (s *server) jsonOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeErr(w, 415, "Content-Type must be application/json")
			return
		}
		h(w, r)
	}
}

func (s *server) addAnnotation(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var a annotation
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok {
		writeErr(w, 404, "no such review")
		return
	}
	if rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	if (a.Kind != "comment" && a.Kind != "deletion") || a.StartBlock == "" || a.EndBlock == "" || a.Quote == "" {
		writeErr(w, 422, "kind, start_block, end_block and quote are required")
		return
	}
	a.ID, a.ReviewID, a.UpdatedAt = s.nextAnn, id, time.Now()
	s.nextAnn++
	s.anns[id] = append(s.anns[id], a)
	writeJSON(w, 201, a)
}

func (s *server) patchAnnotation(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	aid, _ := pathID(r, "aid")
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if rv, ok := s.revs[id]; !ok || rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	for i := range s.anns[id] {
		if s.anns[id][i].ID == aid {
			if s.anns[id][i].Kind == review.KindEdit {
				writeErr(w, 422, "an edit is changed by saving its block again")
				return
			}
			s.anns[id][i].Body, s.anns[id][i].UpdatedAt = in.Body, time.Now()
			writeJSON(w, 200, s.anns[id][i])
			return
		}
	}
	writeErr(w, 404, "no such annotation")
}

func (s *server) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	aid, _ := pathID(r, "aid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if rv, ok := s.revs[id]; !ok || rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	list := s.anns[id]
	for i := range list {
		if list[i].ID == aid {
			s.anns[id] = append(list[:i:i], list[i+1:]...)
			w.WriteHeader(204)
			return
		}
	}
	writeErr(w, 404, "no such annotation")
}

func (s *server) putAnswer(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	a := answer{Block: r.PathValue("block")}
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	a.Block = r.PathValue("block")
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok || rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	for _, b := range rv.Blocks {
		if b.ID != a.Block || b.Question == nil {
			continue
		}
		if err := b.Question.CheckAnswer(a.Selected); err != nil {
			writeErr(w, 422, err.Error())
			return
		}
		if s.picks[id] == nil {
			s.picks[id] = map[string][]int{}
		}
		s.picks[id][a.Block] = a.Selected
		if len(a.Selected) == 0 {
			delete(s.picks[id], a.Block)
		}
		writeJSON(w, 200, a)
		return
	}
	writeErr(w, 404, "no such question")
}

func (s *server) decide(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var in struct {
		Decision, Note, Source string
		Seen                   *[]model.SeenAnnotation
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok {
		writeErr(w, 404, "no such review")
		return
	}
	if rv.Status != "open" {
		c, _, _ := s.get(id, false)
		writeJSON(w, 409, c)
		return
	}
	if in.Seen != nil && !sawAll(*in.Seen, s.anns[id]) {
		// The page redraws from this answer, so it needs the rendered blocks.
		full, _, err := s.get(id, true)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 409, map[string]any{"error": "the comments changed on another device", "code": model.ConflictStale, "review": full})
		return
	}
	note := strings.TrimSpace(in.Note)
	n := len(s.anns[id]) + len(s.picks[id])
	switch in.Decision {
	case "approved":
		if note != "" || n > 0 { // D7
			in.Decision = "approved_with_note"
		}
	case "approved_with_note", "changes_requested":
		if note == "" && n == 0 {
			writeErr(w, 422, "a note, an annotation or an answer is required")
			return
		}
	case "rejected":
	default:
		writeErr(w, 422, "unknown decision")
		return
	}
	rv.Decision, rv.Note, rv.DecidedSource = in.Decision, note, in.Source
	rv.Status = "decided"
	if in.Decision == "changes_requested" {
		rv.Status = "revising"
		task := int64(99)
		rv.RevisionTaskID = &task
	}
	var anns []review.Annotation
	for _, a := range s.anns[id] {
		anns = append(anns, review.Annotation{
			Kind: a.Kind, StartBlock: a.StartBlock, EndBlock: a.EndBlock, StartOffset: a.StartOffset, EndOffset: a.EndOffset,
			Quote: a.Quote, Body: a.Body, LineStart: a.LineStart, LineEnd: a.LineEnd,
		})
	}
	answers, _ := review.Answers(rv.Content, s.picks[id])
	fmt.Printf("---- feedback for review %d ----\n%s\n", id, review.Feedback(review.FeedbackInput{
		Path: rv.Path, Version: rv.Version, Decision: in.Decision, Note: note, Answers: answers, Annotations: anns,
	}))
	c, _, _ := s.get(id, false)
	writeJSON(w, 200, c)
}

// sawAll is internal/store's: seen is exactly the annotations in now, each in its latest version.
func sawAll(seen []model.SeenAnnotation, now []annotation) bool {
	if len(seen) != len(now) {
		return false
	}
	at := map[int64]int64{}
	for _, a := range seen {
		at[a.ID] = a.UpdatedAt.UnixMilli()
	}
	for _, a := range now {
		if ms, ok := at[a.ID]; !ok || ms != a.UpdatedAt.UnixMilli() {
			return false
		}
	}
	return true
}

func main() {
	addr := flag.String("addr", "127.0.0.1:4611", "listen address (use 0.0.0.0:4611 to try it on a phone)")
	doc := flag.String("doc", "", "markdown file to serve as review 3, open (e.g. docs/examples/sample-doc-for-dropdown-review.md)")
	flag.Parse()
	s := newServer()
	if *doc != "" {
		if err := s.addDoc(*doc); err != nil {
			log.Fatal(err)
		}
		log.Printf("-doc %s is http://%s/r/3", *doc, *addr)
	}
	log.Printf("review page dev server on http://%s/r/2  (v1 superseded: /r/1, list: /r/)", *addr)
	log.Fatal(http.ListenAndServe(*addr, s.handler()))
}
