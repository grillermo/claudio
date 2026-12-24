// Package usagetest builds fake agy data directories for tests in internal/usage and
// internal/runner. It imports no claudio package, so both can use it.
package usagetest

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	_ "modernc.org/sqlite"
)

// Call is one model call as agy records it in gen_metadata.
type Call struct {
	Model     string
	In        uint64 // uncached input tokens (m.4.2)
	Out       uint64 // output tokens (m.4.3)
	CacheRead uint64 // cache-read tokens (m.4.5), omitted when 0
	Peak      uint64 // context tokens in use after the call (m.9.10.1)
	Window    uint64 // context window (m.9.10.4)
}

func varintField(b []byte, num protowire.Number, v uint64) []byte {
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func bytesField(b []byte, num protowire.Number, v []byte) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

// Blob encodes c the way agy's gen_metadata rows are laid out (see the plan's facts table).
func Blob(c Call) []byte {
	var usage []byte
	usage = varintField(usage, 2, c.In)
	usage = varintField(usage, 3, c.Out)
	if c.CacheRead > 0 {
		usage = varintField(usage, 5, c.CacheRead)
	}
	var limit []byte
	limit = varintField(limit, 1, c.Peak)
	limit = varintField(limit, 4, c.Window)
	ctxMsg := bytesField(nil, 10, limit)

	var inner []byte
	inner = bytesField(inner, 4, usage)
	inner = bytesField(inner, 9, ctxMsg)
	inner = bytesField(inner, 19, []byte(c.Model))
	return bytesField(nil, 1, inner)
}

// AgyDir is a fake agy data directory: conversation_summaries.db and conversations/.
type AgyDir struct{ Dir string }

// NewAgyDir creates an empty one under t.TempDir().
func NewAgyDir(t testing.TB) *AgyDir {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	db := open(t, filepath.Join(dir, "conversation_summaries.db"))
	defer db.Close()
	exec(t, db, "CREATE TABLE conversation_summaries ("+
		"conversation_id text PRIMARY KEY, "+
		"workspace_uris text NOT NULL, "+
		"agent_name text NOT NULL DEFAULT '', "+
		"parent_conversation_id text NOT NULL DEFAULT '', "+
		"last_modified_time datetime NOT NULL)")
	return &AgyDir{Dir: dir}
}

// ConversationPath is where agy keeps conversation id's database.
func (d *AgyDir) ConversationPath(id string) string {
	return filepath.Join(d.Dir, "conversations", id+".db")
}

// Add registers conversation id (parent "" for a root) for worktree, last modified at
// modified (e.g. "2026-12-22 19:28:24.587093672+00:00"), and writes its gen_metadata rows:
// one per blob, in order. Pass raw []byte for a corrupt blob.
func (d *AgyDir) Add(t testing.TB, id, parent, worktree, modified string, blobs ...[]byte) {
	t.Helper()
	uris, err := json.Marshal([]string{"file://" + worktree})
	if err != nil {
		t.Fatal(err)
	}
	sum := open(t, filepath.Join(d.Dir, "conversation_summaries.db"))
	exec(t, sum, "INSERT INTO conversation_summaries "+
		"(conversation_id, workspace_uris, parent_conversation_id, last_modified_time) VALUES (?,?,?,?)",
		id, string(uris), parent, modified)
	sum.Close()

	conv := open(t, d.ConversationPath(id))
	defer conv.Close()
	exec(t, conv, "CREATE TABLE gen_metadata (idx integer, data blob, size integer NOT NULL DEFAULT 0, PRIMARY KEY (idx))")
	for i, b := range blobs {
		exec(t, conv, "INSERT INTO gen_metadata (idx, data, size) VALUES (?,?,0)", i, b)
	}
}

func open(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func exec(t testing.TB, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
