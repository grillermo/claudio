package usage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"claudio/internal/model"
)

// openReadOnly opens a SQLite file for reading only. agy may hold its databases open, so this
// never takes a write lock, and it errors rather than creating a file that is missing.
func openReadOnly(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(3000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s read-only: %w", path, err)
	}
	return db, nil
}

// ParseAgyConversation reads one conversation database (conversations/<id>.db) into a run:
// tokens summed per model, API calls, the peak context and the context window. The run's
// SourceRef is the file's conversation id; times, Complete and Subagents are left for
// CollectAgy, which has the summaries row. A blob that does not decode is skipped.
func ParseAgyConversation(dbPath string) (model.TaskRun, error) {
	db, err := openReadOnly(dbPath)
	if err != nil {
		return model.TaskRun{}, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT data FROM gen_metadata ORDER BY idx")
	if err != nil {
		return model.TaskRun{}, fmt.Errorf("read gen_metadata of %s: %w", dbPath, err)
	}
	defer rows.Close()

	byModel := map[string]*model.TaskRunUsage{}
	run := model.TaskRun{Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: conversationID(dbPath)}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return model.TaskRun{}, err
		}
		c, ok := decodeAgyCall(data)
		if !ok {
			continue
		}
		u := byModel[c.model]
		if u == nil {
			u = &model.TaskRunUsage{Model: c.model}
			byModel[c.model] = u
		}
		u.InputTokens += c.in
		u.OutputTokens += c.out
		u.CacheReadTokens += c.cacheRead
		u.APICalls++
		u.PeakContextTokens = max(u.PeakContextTokens, c.peak)
		run.APICalls++
		run.PeakContextTokens = max(run.PeakContextTokens, c.peak)
		run.ContextWindow = max(run.ContextWindow, c.window)
	}
	if err := rows.Err(); err != nil {
		return model.TaskRun{}, err
	}
	if run.APICalls == 0 {
		return model.TaskRun{}, ErrNoUsage
	}

	names := sortedKeys(byModel) // a stable order, and a stable winner when two models tie
	for _, name := range names {
		u := byModel[name]
		run.Usage = append(run.Usage, *u)
		run.InputTokens += u.InputTokens
		run.OutputTokens += u.OutputTokens
		run.CacheReadTokens += u.CacheReadTokens
		if run.Model == "" || u.APICalls > byModel[run.Model].APICalls {
			run.Model = name
		}
	}
	run.Effort = effortFromModel(run.Model)
	return run, nil
}

// conversationID is the id of conversations/<id>.db.
func conversationID(dbPath string) string {
	return strings.TrimSuffix(filepath.Base(dbPath), ".db")
}

// AgyConversation is one row of conversation_summaries that belongs to a task.
type AgyConversation struct {
	ID           string
	ParentID     string // "" for a root conversation, else the conversation that spawned it
	AgentName    string // "implementer", "code-reviewer"… for subagents
	LastModified time.Time
}

// FindAgyConversations returns the root conversations whose workspace_uris contain
// file://<worktreePath> exactly (task-19 does not match task-197), followed by every
// conversation spawned from them (children, grandchildren…) through parent_conversation_id,
// roots first. summariesDB is <agy dir>/conversation_summaries.db, opened read-only.
func FindAgyConversations(summariesDB, worktreePath string) ([]AgyConversation, error) {
	db, err := openReadOnly(summariesDB)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT conversation_id, workspace_uris, agent_name, parent_conversation_id, last_modified_time FROM conversation_summaries")
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", summariesDB, err)
	}
	defer rows.Close()

	want := "file://" + filepath.Clean(worktreePath)
	all := map[string]AgyConversation{}
	var order []string
	var out []AgyConversation
	included := map[string]bool{}
	for rows.Next() {
		var id, uris, agentName, parent string
		var modified any
		if err := rows.Scan(&id, &uris, &agentName, &parent, &modified); err != nil {
			return nil, err
		}
		c := AgyConversation{ID: id, ParentID: parent, AgentName: agentName, LastModified: parseAgyTime(modified)}
		all[id] = c
		order = append(order, id)
		var list []string
		if json.Unmarshal([]byte(uris), &list) == nil && parent == "" &&
			slices.ContainsFunc(list, func(u string) bool { return strings.TrimRight(u, "/") == want }) {
			included[id] = true
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for changed := true; changed; {
		changed = false
		for _, id := range order {
			if c := all[id]; !included[id] && included[c.ParentID] {
				included[id] = true
				out = append(out, c)
				changed = true
			}
		}
	}
	return out, nil
}

// parseAgyTime reads last_modified_time, which the driver hands back as a time.Time or as the
// stored text ("2026-12-22 19:28:24.587093672+00:00"). Anything else is the zero time.
func parseAgyTime(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case []byte:
		return parseAgyTime(string(x))
	case string:
		for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}
