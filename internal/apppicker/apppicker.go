// Package apppicker names the app (a folder under ~/c) a spoken request is about, and lists
// those folders as the vocabulary a speech-to-text model should spell right. It is the words
// server's POST /pick-app and GET /apps?all=true, moved into claudio-server so the phone needs
// no second login: a jev classifier ("choice" question over the folder names) answers, and an
// answer below MinConfidence, or any failure, is no pick, with the reason in Result.Reason.
// Besides the folders it offers the hard-coded New App entry (newapp.go).
package apppicker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultURL           = "https://api.typesafe.ai/v1/systemone"
	DefaultMinConfidence = 0.6
	DefaultTimeout       = 8 * time.Second
	// MaxTextRunes caps a request, the same limit the voice sheet enforces on a prompt.
	MaxTextRunes = 4000
	jevModel     = "jev-latest"
	instructions = "Which app is this prompt referring to?"
)

// Reasons for no pick, shown to the user next to the app list.
const (
	ReasonNotSetUp  = "app picker is not set up"
	ReasonNoApps    = "no app folders"
	ReasonNoMatch   = "no app matched"
	ReasonTimedOut  = "app picker timed out"
	ReasonFailed    = "app picker failed"
	ReasonNotFolder = "app picker named an unknown app"
)

// ErrBadText is a request whose text is empty or longer than MaxTextRunes.
var ErrBadText = fmt.Errorf("text must be between 1 and %d characters", MaxTextRunes)

// Picker asks the classifier. The zero value of every field but Root has a default.
type Picker struct {
	Root          string // the apps directory, e.g. ~/c
	APIKey        string // jev bearer token; empty means no pick, ReasonNotSetUp
	URL           string
	MinConfidence float64
	Timeout       time.Duration
	Client        *http.Client
}

// Result is POST /api/pick-app's answer. App is empty when there is no pick. When App is
// NewAppName, Name is the kebab-case folder name the text gives the new app, if it gives one.
type Result struct {
	App        string   `json:"app,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	Name       string   `json:"name,omitempty"`
}

// FromEnv builds a Picker from CLAUDIO_APPS_DIR (default ~/c), JEV_API_KEY, JEV_URL and
// PICK_MIN_CONFIDENCE (0 to 1; anything else keeps the default).
func FromEnv(getenv func(string) string, home string) *Picker {
	p := &Picker{
		Root:   getenv("CLAUDIO_APPS_DIR"),
		APIKey: strings.TrimSpace(getenv("JEV_API_KEY")),
		URL:    strings.TrimSpace(getenv("JEV_URL")),
	}
	if p.Root == "" {
		p.Root = filepath.Join(home, "c")
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(getenv("PICK_MIN_CONFIDENCE")), 64); err == nil && v >= 0 && v <= 1 {
		p.MinConfidence = v
	}
	return p
}

// Folders lists the app folders under Root, sorted, leaving out dot folders and files.
func (p *Picker) Folders() ([]string, error) {
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if fi, err := os.Stat(filepath.Join(p.Root, e.Name())); err == nil && fi.IsDir() {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// Choices is the app list GET /api/app-folders returns: the folders under Root, then the
// hard-coded NewAppName entry, which is there even when Root can't be read (err is then
// the read error).
func (p *Picker) Choices() ([]string, error) {
	folders, err := p.Folders()
	return append(folders, NewAppName), err
}

// Pick names the app text is about. Only bad text is an error; every other failure is a
// Result with no App and a Reason, so the caller never blocks on the picker.
func (p *Picker) Pick(ctx context.Context, text string) (Result, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > MaxTextRunes {
		return Result{}, ErrBadText
	}
	// A request for a brand new app needs no classifier: it is never an existing folder.
	if MentionsNewApp(text) {
		conf := 1.0
		return Result{App: NewAppName, Confidence: &conf, Name: ExtractNewAppName(text)}, nil
	}
	if p.APIKey == "" {
		return Result{Reason: ReasonNotSetUp}, nil
	}
	folders, err := p.Folders()
	if err != nil {
		log.Printf("pick-app: list folders: %v", err)
		return Result{Reason: ReasonNoApps}, nil
	}
	if len(folders) == 0 {
		return Result{Reason: ReasonNoApps}, nil
	}
	ans, err := p.classify(ctx, text, folders)
	if err != nil {
		log.Printf("pick-app: classifier: %v", err)
		if errors.Is(err, context.DeadlineExceeded) {
			return Result{Reason: ReasonTimedOut}, nil
		}
		return Result{Reason: ReasonFailed}, nil
	}
	if ans.Choice != NewAppName && !slices.Contains(folders, ans.Choice) {
		log.Printf("pick-app: classifier chose %q, not a folder", ans.Choice)
		return Result{Reason: ReasonNotFolder}, nil
	}
	conf := ans.Confidence
	minConf := p.MinConfidence
	if minConf <= 0 {
		minConf = DefaultMinConfidence
	}
	if conf < minConf {
		log.Printf("pick-app: %q below threshold (%.2f < %.2f)", ans.Choice, conf, minConf)
		return Result{Confidence: &conf, Reason: ReasonNoMatch}, nil
	}
	res := Result{App: ans.Choice, Confidence: &conf}
	if res.App == NewAppName {
		res.Name = ExtractNewAppName(text)
	}
	return res, nil
}

type jevQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

type jevRequest struct {
	Model     string                 `json:"model"`
	State     string                 `json:"state"`
	Questions map[string]jevQuestion `json:"questions"`
}

type jevAnswer struct {
	Choice     string  `json:"choice"`
	Confidence float64 `json:"confidence"`
}

type jevResponse struct {
	Answers map[string]jevAnswer `json:"answers"`
}

func (p *Picker) classify(ctx context.Context, text string, folders []string) (jevAnswer, error) {
	criteria := make(map[string]string, len(folders)+1)
	for _, f := range folders {
		criteria[f] = f
	}
	criteria[NewAppName] = NewAppDescription
	body, err := json.Marshal(jevRequest{
		Model: jevModel,
		State: text,
		Questions: map[string]jevQuestion{
			"app": {Type: "choice", Instructions: instructions, Criteria: criteria},
		},
	})
	if err != nil {
		return jevAnswer{}, err
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	url := p.URL
	if url == "" {
		url = DefaultURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return jevAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	client := p.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return jevAnswer{}, ctx.Err()
		}
		return jevAnswer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return jevAnswer{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	var parsed jevResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&parsed); err != nil {
		return jevAnswer{}, err
	}
	ans, ok := parsed.Answers["app"]
	if !ok {
		return jevAnswer{}, errors.New("missing app answer")
	}
	return ans, nil
}
