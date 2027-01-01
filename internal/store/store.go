// Package store keeps sessions and questions in SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"claudio/internal/model"

	_ "modernc.org/sqlite"
)

// ErrAlreadyAnswered is returned by Answer when the question already has an answer.
var ErrAlreadyAnswered = errors.New("question already answered")

// ErrQuestionOpen is returned when deleting a question that is still open: its session may be
// waiting on it, and a deleted card would never be answered.
var ErrQuestionOpen = errors.New("question is still open; answer it before deleting")

// ErrNotFound is returned when a question, task, dependency or project id does not exist.
var ErrNotFound = errors.New("not found")

// ErrStalePass is returned by ApplySuggestions for a pass whose job is not running: it has
// ended, or its lease ran out and it went back to the queue.
var ErrStalePass = errors.New("stale pass: its job is not running")

// ErrInvalidAnswer is returned by Answer when the answer fails validation.
var ErrInvalidAnswer = errors.New("invalid answer")

// ErrInvalidDevice is returned by RegisterDevice when the device fails validation.
var ErrInvalidDevice = errors.New("invalid device")

// Store wraps the SQLite database. Now is replaceable in tests.
type Store struct {
	db   querier // the database, or the open transaction in the Store that inTx hands out
	pool *sql.DB // nil in the Store that inTx hands out
	Now  func() time.Time
	// AppFolders lists the apps an orchestrator pass may move a draft to (apppicker's Folders).
	// Without it no pass can move one.
	AppFolders func() ([]string, error)
	// NewTaskHold is how long CreateTaskOnce keeps a new task on hold; 0 is not at all.
	NewTaskHold time.Duration
	// PublicURL prefixes the addresses of a task's images. Empty gives relative URLs.
	PublicURL string
	// OnLoopDeps is told, after the commit, which loop sibling edges a transaction added and
	// removed on its own (a transition's hooks return no dependencies to the caller). It must
	// be set before the store is shared between goroutines.
	OnLoopDeps func(added, removed []model.Dependency)
	// loopDeps collects those edges in the Store that inTx hands out.
	loopDeps *loopDepChanges
	// ImageDir holds the bytes of review and task images, one file per SHA-256, beside the database.
	ImageDir string
	// imageMu keeps the sweep from removing a file between another method's write or use of it
	// and the renewal of its time. It is shared with the Stores inTx hands out.
	imageMu *sync.Mutex
}

// querier is what store methods need to talk to SQLite: the database, or a transaction.
type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// begin opens a transaction. Methods that open their own transaction with begin return an
// error when called inside inTx; the database has a single connection, so a second
// transaction could never start.
func (s *Store) begin() (*sql.Tx, error) {
	if s.pool == nil {
		return nil, errors.New("store: already in a transaction")
	}
	return s.pool.Begin()
}

// inTx runs fn with a Store whose methods all work in one transaction. It commits when fn
// returns nil and rolls everything back otherwise. Inside another inTx it joins the open
// transaction without a savepoint: its error must be returned, or the partial writes it made
// would be committed by the outer one. fn must use only the Store it is given.
func (s *Store) inTx(fn func(tx *Store) error) error {
	if s.pool == nil {
		return fn(s)
	}
	tx, err := s.begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	changes := &loopDepChanges{}
	if err := fn(&Store{db: tx, loopDeps: changes, Now: s.Now, AppFolders: s.AppFolders, NewTaskHold: s.NewTaskHold, PublicURL: s.PublicURL, ImageDir: s.ImageDir, imageMu: s.imageMu}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.OnLoopDeps != nil && len(changes.added)+len(changes.removed) > 0 {
		s.OnLoopDeps(changes.added, changes.removed)
	}
	return nil
}

// loopDepChanges are the loop sibling edges one transaction added and removed.
type loopDepChanges struct{ added, removed []model.Dependency }

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	machine TEXT NOT NULL,
	cwd TEXT NOT NULL,
	last_heartbeat INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS questions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	machine TEXT NOT NULL,
	cwd TEXT NOT NULL,
	question TEXT NOT NULL,
	header TEXT NOT NULL,
	options_json TEXT NOT NULL,
	multi_select INTEGER NOT NULL,
	summary TEXT NOT NULL,
	attention TEXT NOT NULL,
	status TEXT NOT NULL,
	answer_json TEXT,
	created_at INTEGER NOT NULL,
	answered_at INTEGER
);
CREATE INDEX IF NOT EXISTS questions_status ON questions(status);
CREATE INDEX IF NOT EXISTS questions_reattach ON questions(machine, cwd, question);
CREATE TABLE IF NOT EXISTS devices (
	token TEXT PRIMARY KEY,
	environment TEXT NOT NULL,
	platform TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// Open opens (and creates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; SQLite serializes anyway
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	s := &Store{db: db, pool: db, Now: time.Now, NewTaskHold: model.NewTaskHold,
		ImageDir: filepath.Join(filepath.Dir(path), "review-images"),
		imageMu:  &sync.Mutex{}}
	if err := s.migrateTasks(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrateLoops(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrateWeeklyLimits(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrateSettings(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrateReviews(); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := s.db.Exec(notificationSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("notification schema: %w", err)
	}
	if err := s.migrateBellNotifications(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.pool.Close() }

// Heartbeat records that a session is alive, creating it if needed.
func (s *Store) Heartbeat(sess model.Session) error {
	_, err := s.db.Exec(`INSERT INTO sessions(id, machine, cwd, last_heartbeat) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET last_heartbeat=excluded.last_heartbeat`,
		sess.ID, sess.Machine, sess.Cwd, s.Now().UnixMilli())
	return err
}

// Ask stores the questions of one ask_question call and returns one card per question.
// A question identical to an open one, or to one answered within ReattachWindow, from the
// same machine and cwd is reattached: its card is reused and moved to this session. A card the
// user deleted from the inbox is reused too, with its answer, and stays hidden.
// created lists the cards that are new.
func (s *Store) Ask(req model.AskRequest) (all []model.Question, created []model.Question, err error) {
	if err := s.Heartbeat(req.Session); err != nil {
		return nil, nil, err
	}
	now := s.Now()
	tx, err := s.begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	var ids []int64
	var newIDs []int64
	for _, q := range req.Questions {
		var id int64
		err := tx.QueryRow(`SELECT id FROM questions
			WHERE machine=? AND cwd=? AND question=?
			AND ((status='open' AND deleted_at IS NULL) OR (status='answered' AND answered_at >= ?))
			ORDER BY id DESC LIMIT 1`,
			req.Session.Machine, req.Session.Cwd, q.Question, now.Add(-model.ReattachWindow).UnixMilli()).Scan(&id)
		switch {
		case err == nil:
			if _, err := tx.Exec(`UPDATE questions SET session_id=?, task_id=COALESCE(task_id, ?), project_id=COALESCE(project_id, ?) WHERE id=?`,
				req.Session.ID, req.TaskID, req.ProjectID, id); err != nil {
				return nil, nil, err
			}
		case errors.Is(err, sql.ErrNoRows):
			opts, _ := json.Marshal(nonNil(q.Options))
			res, err := tx.Exec(`INSERT INTO questions(session_id, task_id, project_id, machine, cwd, question, header, options_json,
				multi_select, summary, attention, status, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				req.Session.ID, req.TaskID, req.ProjectID, req.Session.Machine, req.Session.Cwd, q.Question, q.Header, string(opts),
				q.MultiSelect, req.Summary, attentionOrSilent(req.Attention), model.StatusOpen, now.UnixMilli())
			if err != nil {
				return nil, nil, err
			}
			id, _ = res.LastInsertId()
			newIDs = append(newIDs, id)
		default:
			return nil, nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	all, err = s.GetAsked(ids)
	if err != nil {
		return nil, nil, err
	}
	for _, q := range all {
		if slices.Contains(newIDs, q.ID) {
			created = append(created, q)
		}
	}
	return all, created, nil
}

// Answer records an answer. It returns ErrAlreadyAnswered (and the stored question) when
// another answer got there first.
func (s *Store) Answer(id int64, a model.Answer) (model.Question, error) {
	qs, err := s.Get([]int64{id})
	if err != nil {
		return model.Question{}, err
	}
	if len(qs) == 0 {
		return model.Question{}, ErrNotFound
	}
	if err := validate(qs[0], a); err != nil {
		return model.Question{}, err
	}
	body, _ := json.Marshal(a)
	res, err := s.db.Exec(`UPDATE questions SET status='answered', answer_json=?, answered_at=?
		WHERE id=? AND status='open' AND deleted_at IS NULL`, string(body), s.Now().UnixMilli(), id)
	if err != nil {
		return model.Question{}, err
	}
	n, _ := res.RowsAffected()
	qs, err = s.Get([]int64{id})
	if err != nil {
		return model.Question{}, err
	}
	if len(qs) == 0 {
		return model.Question{}, ErrNotFound
	}
	if n == 0 {
		return qs[0], ErrAlreadyAnswered
	}
	return qs[0], nil
}

// DeleteQuestion hides an answered question from every list and graph, removes any dependency
// edges that wait on it, and returns it as it was. The row stays: the agent that asked it may
// still be waiting for its other questions and gets this answer too (GetAsked). Open questions
// are refused with ErrQuestionOpen.
func (s *Store) DeleteQuestion(id int64) (model.Question, error) {
	qs, err := s.Get([]int64{id})
	if err != nil {
		return model.Question{}, err
	}
	if len(qs) == 0 {
		return model.Question{}, ErrNotFound
	}
	if qs[0].Status == model.StatusOpen {
		return qs[0], ErrQuestionOpen
	}
	tx, err := s.begin()
	if err != nil {
		return model.Question{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM task_dependencies WHERE dep_kind='question' AND dep_id=?`, id); err != nil {
		return model.Question{}, err
	}
	if _, err := tx.Exec(`UPDATE questions SET deleted_at=? WHERE id=? AND status!='open'`, s.Now().UnixMilli(), id); err != nil {
		return model.Question{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.Question{}, err
	}
	return qs[0], nil
}

// Get returns the questions with these ids, in the order given. Unknown and deleted ids are
// skipped.
func (s *Store) Get(ids []int64) ([]model.Question, error) {
	return s.getEach(`WHERE q.id=? AND q.deleted_at IS NULL`, ids)
}

// GetAsked is Get for the agent that asked: a question the user answered and then deleted is
// still there, with its answer.
func (s *Store) GetAsked(ids []int64) ([]model.Question, error) {
	return s.getEach(`WHERE q.id=?`, ids)
}

func (s *Store) getEach(where string, ids []int64) ([]model.Question, error) {
	out := make([]model.Question, 0, len(ids))
	for _, id := range ids {
		qs, err := s.query(where, id)
		if err != nil {
			return nil, err
		}
		out = append(out, qs...)
	}
	return out, nil
}

// List returns open questions oldest first, or answered ones newest first (at most limit).
func (s *Store) List(status string, limit int) ([]model.Question, error) {
	if status == model.StatusAnswered {
		return s.query(`WHERE q.status='answered' AND q.deleted_at IS NULL ORDER BY q.answered_at DESC LIMIT ?`, limit)
	}
	return s.query(`WHERE q.status='open' AND q.deleted_at IS NULL ORDER BY q.id ASC LIMIT ?`, limit)
}

// ForSession returns the open questions, and those answered within ReattachWindow,
// asked from this machine and cwd, oldest first.
func (s *Store) ForSession(machine, cwd string) ([]model.Question, error) {
	return s.query(`WHERE q.machine=? AND q.cwd=? AND (q.status='open' OR q.answered_at >= ?) AND q.deleted_at IS NULL ORDER BY q.id ASC`,
		machine, cwd, s.Now().Add(-model.ReattachWindow).UnixMilli())
}

// RegisterDevice upserts a push device token.
func (s *Store) RegisterDevice(d model.Device) error {
	d.Token = strings.TrimSpace(d.Token)
	if d.Token == "" {
		return fmt.Errorf("%w: token required", ErrInvalidDevice)
	}
	if d.Environment != "sandbox" && d.Environment != "production" {
		return fmt.Errorf("%w: environment must be sandbox or production", ErrInvalidDevice)
	}
	if d.Platform != "ios" && d.Platform != "macos" {
		return fmt.Errorf("%w: platform must be ios or macos", ErrInvalidDevice)
	}
	now := s.Now().UnixMilli()
	_, err := s.db.Exec(`INSERT INTO devices(token, environment, platform, created_at, updated_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(token) DO UPDATE SET environment=excluded.environment, platform=excluded.platform, updated_at=excluded.updated_at`,
		d.Token, d.Environment, d.Platform, now, now)
	return err
}

// ListDevices returns all registered push devices.
func (s *Store) ListDevices() ([]model.Device, error) {
	rows, err := s.db.Query(`SELECT token, environment, platform FROM devices ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Device
	for rows.Next() {
		var d model.Device
		if err := rows.Scan(&d.Token, &d.Environment, &d.Platform); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDevice removes a push device token (e.g. when APNs reports it invalid).
func (s *Store) DeleteDevice(token string) error {
	_, err := s.db.Exec(`DELETE FROM devices WHERE token=?`, token)
	return err
}

// OpenCount returns what waits on the user: open questions plus open reviews. It is the app
// icon badge.
func (s *Store) OpenCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM questions WHERE status='open' AND deleted_at IS NULL)
		+ (SELECT COUNT(*) FROM reviews WHERE status='open')`).Scan(&n)
	return n, err
}

func (s *Store) query(where string, args ...any) ([]model.Question, error) {
	rows, err := s.db.Query(`SELECT q.id, q.session_id, q.task_id, COALESCE(q.project_id, t.project_id), q.machine, q.cwd, q.question, q.header, q.options_json,
		q.multi_select, q.summary, q.attention, q.status, q.answer_json, q.created_at, q.answered_at, q.deleted_at,
		COALESCE(se.last_heartbeat, 0)
		FROM questions q
		LEFT JOIN sessions se ON se.id = q.session_id
		LEFT JOIN tasks t ON t.id = q.task_id `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Question
	staleBefore := s.Now().Add(-model.StaleAfter).UnixMilli()
	for rows.Next() {
		var q model.Question
		var taskID sql.NullInt64
		var projectID sql.NullInt64
		var opts string
		var answer sql.NullString
		var created int64
		var answered sql.NullInt64
		var deletedAt sql.NullInt64
		var heartbeat int64
		if err := rows.Scan(&q.ID, &q.SessionID, &taskID, &projectID, &q.Machine, &q.Cwd, &q.Question, &q.Header, &opts,
			&q.MultiSelect, &q.Summary, &q.Attention, &q.Status, &answer, &created, &answered, &deletedAt, &heartbeat); err != nil {
			return nil, err
		}
		q.Deleted = deletedAt.Valid
		if taskID.Valid {
			id := taskID.Int64
			q.TaskID = &id
		}
		if projectID.Valid {
			id := projectID.Int64
			q.ProjectID = &id
		}
		if err := json.Unmarshal([]byte(opts), &q.Options); err != nil {
			return nil, err
		}
		if answer.Valid {
			q.Answer = &model.Answer{}
			if err := json.Unmarshal([]byte(answer.String), q.Answer); err != nil {
				return nil, err
			}
		}
		q.App = filepath.Base(q.Cwd)
		q.CreatedAt = time.UnixMilli(created)
		if answered.Valid {
			t := time.UnixMilli(answered.Int64)
			q.AnsweredAt = &t
		}
		q.Stale = q.Status == model.StatusOpen && heartbeat < staleBefore
		out = append(out, q)
	}
	return out, rows.Err()
}

func validate(q model.Question, a model.Answer) error {
	if a.Source != "app" && a.Source != "terminal" {
		return fmt.Errorf("%w: source must be app or terminal, got %q", ErrInvalidAnswer, a.Source)
	}
	if len(a.Selected) == 0 && strings.TrimSpace(a.Text) == "" {
		return fmt.Errorf("%w: choose an option or write an answer", ErrInvalidAnswer)
	}
	if len(a.Selected) > 1 && !q.MultiSelect {
		return fmt.Errorf("%w: this question takes one option", ErrInvalidAnswer)
	}
	for _, label := range a.Selected {
		if !slices.ContainsFunc(q.Options, func(o model.Option) bool { return o.Label == label }) {
			return fmt.Errorf("%w: unknown option %q", ErrInvalidAnswer, label)
		}
	}
	return nil
}

func attentionOrSilent(a string) string {
	switch a {
	case "badge", "buzz":
		return a
	}
	return "silent"
}

func nonNil(o []model.Option) []model.Option {
	if o == nil {
		return []model.Option{}
	}
	return o
}
