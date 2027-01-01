package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Reading the model a live session is using now. Unlike the parsers of a finished run these
// read only the newest calls, so they are cheap enough to repeat while a task runs.

// tailChunk is how much of a transcript's end scanBack reads first; it reads further
// back in chunks that double, only while its caller has not found what it looks for.
const tailChunk = 256 << 10

// LatestClaudeModel returns the model of the last main-thread call in a transcript and when it
// was made. Subagent (sidechain) calls and Claude Code's own "<synthetic>" messages do not
// count. An empty model and no error means the session has made no call yet.
func LatestClaudeModel(path string) (mdl string, at time.Time, err error) {
	err = scanBack(path, func(line []byte) bool {
		var ok bool
		mdl, at, ok = mainThreadCall(line)
		return ok
	})
	return mdl, at, err
}

// scanBack calls fn with each line of the file, the last one first, until fn returns true.
func scanBack(path string, fn func(line []byte) (stop bool)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	var rest []byte // the start of the first line seen so far, whose head is in an earlier chunk
	for end, size := fi.Size(), int64(tailChunk); end > 0; size *= 2 {
		start := max(end-size, 0)
		buf := make([]byte, end-start, end-start+int64(len(rest)))
		if _, err := f.ReadAt(buf, start); err != nil {
			return err
		}
		buf = append(buf, rest...)
		for {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 && start > 0 {
				break
			}
			if fn(buf[i+1:]) {
				return nil
			}
			if i < 0 {
				break
			}
			buf = buf[:i]
		}
		rest, end = buf, start
	}
	return nil
}

var assistantMark = []byte(`"assistant"`)

// mainThreadCall reads one transcript line; ok is false when it is not a main-thread model
// call (or does not parse: the last line may still be being written).
func mainThreadCall(line []byte) (mdl string, at time.Time, ok bool) {
	if !bytes.Contains(line, assistantMark) { // skips parsing the large lines, tool results
		return "", time.Time{}, false
	}
	var l struct {
		Type        string          `json:"type"`
		Timestamp   time.Time       `json:"timestamp"`
		IsSidechain bool            `json:"isSidechain"`
		Message     json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.IsSidechain {
		return "", time.Time{}, false
	}
	var m claudeMessage
	if json.Unmarshal(l.Message, &m) != nil || m.Model == "" || m.Model == "<synthetic>" {
		return "", time.Time{}, false
	}
	return m.Model, l.Timestamp, true
}

// LatestAgyModel returns the model of the last call in the task's newest root conversation
// (not one a subagent runs in). Conversations last modified before since belong to an earlier
// attempt in the same worktree and are skipped. "" and no error means nothing is known yet.
func LatestAgyModel(agyDir, worktreePath string, since time.Time) (string, error) {
	summaries := filepath.Join(agyDir, "conversation_summaries.db")
	if _, err := os.Stat(summaries); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	convs, err := FindAgyConversations(summaries, worktreePath)
	if err != nil {
		return "", err
	}
	var newest *AgyConversation
	for i, c := range convs {
		if c.ParentID == "" && !c.LastModified.Before(since) && (newest == nil || c.LastModified.After(newest.LastModified)) {
			newest = &convs[i]
		}
	}
	if newest == nil {
		return "", nil
	}
	path := filepath.Join(agyDir, "conversations", newest.ID+".db")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	db, err := openReadOnly(path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	// A few rows, because the newest may be one that does not decode.
	rows, err := db.Query("SELECT data FROM gen_metadata ORDER BY idx DESC LIMIT 10")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return "", err
		}
		if c, ok := decodeAgyCall(data); ok && c.model != agyUnknownModel {
			return c.model, nil
		}
	}
	return "", rows.Err()
}
