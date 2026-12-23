package store

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"claudio/internal/model"
)

// Fuzzy search over done tasks (GET /api/tasks?status=done&q=...).
//
// SearchDoneTasks reads the searchable fields of the newest maxSearchCandidates done tasks
// in one indexed query (long fields cut to longFieldChars), scores each in Go with
// scoreTask, sorts by score and then by the done list's own order, and loads full rows only
// for the page it returns. Scores are integers so the cursor can carry them exactly.

const (
	// maxSearchCandidates caps the done tasks one search scores: the newest ones by
	// completed_at; older ones are not searched. BenchmarkSearchScoring folds and scores 3000
	// tasks with full-length prompts in about 40ms, so the cap keeps a search near 70ms.
	maxSearchCandidates = 5000
	// longFieldChars is how much of prompt and summary a search reads.
	longFieldChars = 2000
	// maxQueryTokens caps how many words of a query count; the rest are ignored.
	maxQueryTokens = 8
)

// Field weights: what a token is worth in each field, times its match level.
const (
	weightTitle   = 3
	weightProject = 3
	weightSession = 2
	weightApp     = 2
	weightBranch  = 2
	weightSummary = 1
	weightPrompt  = 1
)

// Match levels of one query token against one field, best first. Subsequence and typo
// levels apply to the short fields only (all but prompt and summary).
const (
	levelExactWord = 100 // the token is a whole word of the field
	levelPrefix    = 80  // a word of the field starts with the token
	levelSubstring = 60  // the token appears inside the field
	levelSubseq    = 40  // the token's letters appear in order from a word start
	levelTypo1     = 35  // one edit (insert, delete, substitute, swap) from a word or word prefix
	levelTypo2     = 25  // two edits, for tokens of 7+ characters
	// scoreIDMatch is a numeric token ("203", "#203") equal to the task id.
	scoreIDMatch = 1000
)

// searchDoc is one task's searchable text, folded and split once.
type searchDoc struct {
	ID          int64
	CompletedAt int64
	fields      []searchField
}

type searchField struct {
	text   string   // folded text
	words  []string // folded words, unique; nil for long fields
	weight int
	short  bool // short fields also match by subsequence and typo
}

// newSearchDoc folds and splits a task's fields.
func newSearchDoc(id, completedAt int64, title, project, session, app, branch, summary, prompt string) searchDoc {
	d := searchDoc{ID: id, CompletedAt: completedAt}
	add := func(s string, weight int, short bool) {
		if s == "" {
			return
		}
		f := searchField{text: fold(s), weight: weight, short: short}
		if short {
			f.words = uniqueWords(f.text)
		}
		d.fields = append(d.fields, f)
	}
	add(title, weightTitle, true)
	add(project, weightProject, true)
	add(session, weightSession, true)
	add(app, weightApp, true)
	add(branch, weightBranch, true)
	add(summary, weightSummary, false)
	add(prompt, weightPrompt, false)
	return d
}

// queryTokens folds a query into its words, dropping a leading '#' and keeping at most
// maxQueryTokens.
func queryTokens(q string) []string {
	toks := splitWords(fold(q))
	if len(toks) > maxQueryTokens {
		toks = toks[:maxQueryTokens]
	}
	return toks
}

// scoreTask is how well doc matches the query tokens: the sum, over tokens, of each token's
// best weighted match in any field. 0 means no match: every token must match somewhere.
func scoreTask(doc searchDoc, tokens []string) int {
	if len(tokens) == 0 {
		return 0
	}
	total := 0
	for _, tok := range tokens {
		best := 0
		if id, err := strconv.ParseInt(tok, 10, 64); err == nil && id == doc.ID {
			best = scoreIDMatch
		}
		for _, f := range doc.fields {
			if f.weight*levelExactWord <= best {
				continue // this field cannot beat what we have
			}
			if s := f.weight * matchLevel(tok, f); s > best {
				best = s
			}
		}
		if best == 0 {
			return 0
		}
		total += best
	}
	return total
}

// matchLevel is the best match level of tok in f, 0 for none. Long fields (prompt, summary)
// match only as a word, word prefix or substring: they hold the letters of almost any
// subsequence, and typo matching every word of them costs too much per search.
func matchLevel(tok string, f searchField) int {
	if level := containsLevel(f.text, tok); level > 0 || !f.short {
		return level
	}
	if len(tok) >= 2 && subsequenceFromWordStart(tok, f) {
		return levelSubseq
	}
	maxd := maxTypos(tok)
	if maxd == 0 {
		return 0
	}
	t := []rune(tok)
	best := maxd + 1
	for _, w := range f.words {
		if d := typoDistance(t, w, maxd); d < best {
			best = d
			if best == 1 {
				break
			}
		}
	}
	switch {
	case best > maxd:
		return 0
	case best == 1:
		return levelTypo1
	case best == 2:
		return levelTypo2
	}
	return 0
}

// containsLevel is how tok appears in text: a whole word, a word prefix, a substring, or 0
// for not at all. It scans occurrences and checks their boundaries, without splitting text.
func containsLevel(text, tok string) int {
	level := 0
	for off := 0; ; {
		i := strings.Index(text[off:], tok)
		if i < 0 {
			return level
		}
		i += off
		end := i + len(tok)
		startsWord := i == 0 || !isWordRune(lastRune(text[:i]))
		endsWord := end == len(text) || !isWordRune(firstRune(text[end:]))
		switch {
		case startsWord && endsWord:
			return levelExactWord
		case startsWord:
			level = levelPrefix
		default:
			level = max(level, levelSubstring)
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		off = i + size
	}
}

func lastRune(s string) rune  { r, _ := utf8.DecodeLastRuneInString(s); return r }
func firstRune(s string) rune { r, _ := utf8.DecodeRuneInString(s); return r }

// maxTypos is how many edits a token of this length may be off by.
func maxTypos(tok string) int {
	n := len([]rune(tok))
	switch {
	case n > maxTypoRunes:
		return 0
	case n >= 7:
		return 2
	case n >= 4:
		return 1
	}
	return 0
}

// maxTypoRunes is the longest token that may match by typo; longer tokens need a substring.
const maxTypoRunes = 32

// typoDistance is the smaller edit distance from tok to w or to w's prefix of tok's length
// (so a half-typed, misspelled word still matches), or maxd+1 when both are over maxd.
func typoDistance(tok []rune, w string, maxd int) int {
	if len(w) < len(tok)-maxd { // bytes >= runes, so the word is surely too short
		return maxd + 1
	}
	var buf [maxTypoRunes + 3]rune
	b := buf[:0]
	for _, r := range w {
		if len(b) == len(tok)+maxd+1 {
			break // only the prefix matters, and that it is longer than the token
		}
		b = append(b, r)
	}
	d := maxd + 1
	if abs(len(tok)-len(b)) <= maxd {
		d = osaDistance(tok, b, maxd)
	}
	if len(b) > len(tok) && d > 1 {
		if p := osaDistance(tok, b[:len(tok)], maxd); p < d {
			d = p
		}
	}
	return d
}

// osaDistance is the optimal string alignment distance (Levenshtein plus adjacent swaps),
// stopping early at maxd+1. Both strings are at most maxTypoRunes+2 runes.
func osaDistance(a, b []rune, maxd int) int {
	var rows [3][maxTypoRunes + 3]int
	prev2, prev, cur := &rows[0], &rows[1], &rows[2]
	for j := 0; j <= len(b); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		rowMin := i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				v = min(v, prev2[j-2]+1)
			}
			cur[j] = v
			rowMin = min(rowMin, v)
		}
		if rowMin > maxd {
			return maxd + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return min(prev[len(b)], maxd+1)
}

// subsequenceFromWordStart reports whether tok's characters appear in order in f's text,
// starting at the first letter of one of its words ("dply" in "deploy", "tdet" in "task
// details").
func subsequenceFromWordStart(tok string, f searchField) bool {
	t := []rune(tok)
	text := []rune(f.text)
	for start := range text {
		if text[start] != t[0] || (start > 0 && isWordRune(text[start-1])) {
			continue
		}
		i := 1
		for j := start + 1; j < len(text) && i < len(t); j++ {
			if text[j] == t[i] {
				i++
			}
		}
		if i == len(t) {
			return true
		}
	}
	return false
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// splitWords splits folded text into runs of letters and digits.
func splitWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !isWordRune(r) })
}

// uniqueWords is splitWords without repeats, in first-seen order.
func uniqueWords(s string) []string {
	words := splitWords(s)
	seen := make(map[string]struct{}, len(words))
	out := words[:0]
	for _, w := range words {
		if _, ok := seen[w]; !ok {
			seen[w] = struct{}{}
			out = append(out, w)
		}
	}
	return out
}

var accentFolder = strings.NewReplacer(
	"á", "a", "à", "a", "ä", "a", "â", "a", "ã", "a",
	"é", "e", "è", "e", "ë", "e", "ê", "e",
	"í", "i", "ì", "i", "ï", "i", "î", "i",
	"ó", "o", "ò", "o", "ö", "o", "ô", "o", "õ", "o",
	"ú", "u", "ù", "u", "ü", "u", "û", "u",
	"ñ", "n", "ç", "c",
)

// fold lowercases s and strips common Latin accents.
func fold(s string) string { return accentFolder.Replace(strings.ToLower(s)) }

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// SearchDoneTasks returns up to limit done tasks matching query, best match first (ties:
// newest completed_at, then highest id), that come after before in that order (nil: from the
// best). See the top of this file for what is searched and how.
func (s *Store) SearchDoneTasks(query string, limit int, before *model.SearchCursor) (model.TaskPage, error) {
	return s.SearchTasks(query, []string{model.TaskStatusDone}, limit, before)
}

// SearchTasks is SearchDoneTasks over the tasks whose status is one of statuses (at least
// one). The ranking is the same; a task with no completed_at counts as completed at 0, so
// among equal scores unfinished tasks come last, newest id first.
func (s *Store) SearchTasks(query string, statuses []string, limit int, before *model.SearchCursor) (model.TaskPage, error) {
	if limit <= 0 {
		return model.TaskPage{}, fmt.Errorf("%w: limit must be positive", ErrInvalidTask)
	}
	if len(statuses) == 0 {
		return model.TaskPage{}, fmt.Errorf("%w: no status to search", ErrInvalidTask)
	}
	tokens := queryTokens(query)
	if len(tokens) == 0 {
		return model.TaskPage{Tasks: []model.Task{}}, nil
	}
	args := []any{longFieldChars, longFieldChars}
	ph := make([]string, len(statuses))
	for i, st := range statuses {
		ph[i] = "?"
		args = append(args, st)
	}
	args = append(args, maxSearchCandidates)
	rows, err := s.db.Query(`SELECT t.id, COALESCE(t.completed_at, 0), t.title, COALESCE(p.title, ''),
		t.tmux_session, t.app, t.branch, substr(t.summary, 1, ?), substr(t.prompt, 1, ?)
		FROM tasks t LEFT JOIN projects p ON p.id=t.project_id
		WHERE t.status IN (`+strings.Join(ph, ",")+`)
		ORDER BY COALESCE(t.completed_at, 0) DESC, t.id DESC LIMIT ?`, args...)
	if err != nil {
		return model.TaskPage{}, err
	}
	var hits []model.SearchCursor
	for rows.Next() {
		var id, completed int64
		var title, project, session, app, branch, summary, prompt string
		if err := rows.Scan(&id, &completed, &title, &project, &session, &app, &branch, &summary, &prompt); err != nil {
			rows.Close()
			return model.TaskPage{}, err
		}
		doc := newSearchDoc(id, completed, title, project, session, app, branch, summary, prompt)
		if score := scoreTask(doc, tokens); score > 0 {
			hit := model.SearchCursor{Score: score, CompletedAt: completed, ID: id}
			if before == nil || before.Before(hit) {
				hits = append(hits, hit)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return model.TaskPage{}, err
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Before(hits[j]) })

	page := model.TaskPage{Tasks: []model.Task{}}
	if len(hits) > limit {
		hits = hits[:limit]
		page.HasMore = true
		page.NextCursor = hits[limit-1].String()
	}
	if len(hits) == 0 {
		return page, nil
	}
	ph = make([]string, len(hits))
	args = make([]any, len(hits))
	for i, h := range hits {
		ph[i], args[i] = "?", h.ID
	}
	ts, err := s.queryTasks(`WHERE t.id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return model.TaskPage{}, err
	}
	byID := make(map[int64]model.Task, len(ts))
	for _, t := range ts {
		byID[t.ID] = t
	}
	for _, h := range hits {
		if t, ok := byID[h.ID]; ok {
			page.Tasks = append(page.Tasks, t)
		}
	}
	return page, nil
}
