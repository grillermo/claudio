package usage

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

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
