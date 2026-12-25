// Package devlog receives the diagnostic records a Claudio iOS build sends with DevLog.swift
// and appends them, one JSON object per line, to a file on this machine.
//
// It is the same HTTP contract as the ios-ota-deploy skill's scripts/devlog/server.py, built
// into claudio-runner so no separate server has to run:
//
//	POST /api/devlog              {"records": [{...}, ...]}  -> 204, one line per record
//	POST /api/devlog/screen?name= raw bytes (a screenshot)   -> 204, stored next to the log
//	GET  /api/devlog/health       -> "ok"
//	GET  /api/devlog/tail?n=200   -> the last n lines of the log (newest last)
//
// It is unauthenticated debugging only. Requests from anything but a loopback, private,
// link-local or tailnet address (or carried by a Cloudflare tunnel) get 403, sizes are capped
// instead of trusting the client, and the log rotates to <file>.1 at MaxLogBytes so at most
// two generations exist.
package devlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultAddr is the port the skill's Python server and `./deploy --devlog` use.
	DefaultAddr = ":19480"

	maxRequestBytes       = 1 << 20
	maxRecordsPerRequest  = 2000
	defaultMaxLogBytes    = 32 << 20
	maxScreenBytes        = 8 << 20
	defaultMaxScreenBytes = 512 << 20
	defaultTailLines      = 200
	maxTailLines          = 5000
)

var screenName = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,128}$`)

// DefaultFile is ~/.cache/claudio/devlog.log.
func DefaultFile(home string) string {
	return filepath.Join(home, ".cache", "claudio", "devlog.log")
}

// Receiver appends DevLog records to File. The zero value is not usable; set File.
type Receiver struct {
	// File is the JSON-lines log. Screens go to a "devlog-screens" folder next to it.
	File string
	// MaxLogBytes rotates File to File+".1" once it reaches this size (default 32 MiB).
	MaxLogBytes int64
	// MaxScreensBytes caps the screens folder; uploads past it are refused (default 512 MiB).
	MaxScreensBytes int64

	mu sync.Mutex
}

func (r *Receiver) maxLogBytes() int64 {
	if r.MaxLogBytes > 0 {
		return r.MaxLogBytes
	}
	return defaultMaxLogBytes
}

func (r *Receiver) maxScreensBytes() int64 {
	if r.MaxScreensBytes > 0 {
		return r.MaxScreensBytes
	}
	return defaultMaxScreenBytes
}

// ScreensDir is where DevLog.upload files land.
func (r *Receiver) ScreensDir() string {
	return filepath.Join(filepath.Dir(r.File), "devlog-screens")
}

// Handler serves the DevLog routes, refusing clients outside the LAN and tailnet (or behind
// a Cloudflare tunnel).
func (r *Receiver) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/devlog/health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, "ok\n")
	})
	mux.HandleFunc("GET /api/devlog/tail", r.handleTail)
	mux.HandleFunc("POST /api/devlog", r.handleRecords)
	mux.HandleFunc("POST /api/devlog/screen", r.handleScreen)
	return privateOnly(mux)
}

// Serve listens on addr until ctx is done. It returns the listen error, or nil after a
// clean shutdown.
func (r *Receiver) Serve(ctx context.Context, addr string) error {
	if err := os.MkdirAll(filepath.Dir(r.File), 0o755); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           r.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Printf("devlog: listening on %s (LAN and tailnet only, unauthenticated), writing %s", ln.Addr(), r.File)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (r *Receiver) handleRecords(w http.ResponseWriter, req *http.Request) {
	if req.ContentLength <= 0 || req.ContentLength > maxRequestBytes {
		reply(w, http.StatusRequestEntityTooLarge, "bad size\n")
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxRequestBytes+1))
	if err != nil || len(body) > maxRequestBytes {
		reply(w, http.StatusRequestEntityTooLarge, "bad size\n")
		return
	}
	var payload struct {
		Records []json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Records == nil ||
		len(payload.Records) > maxRecordsPerRequest {
		reply(w, http.StatusBadRequest, "bad payload\n")
		return
	}
	if _, err := r.Append(payload.Records); err != nil {
		log.Printf("devlog: append: %v", err)
		reply(w, http.StatusInternalServerError, "write failed\n")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Append writes each record that is a JSON object as one compact line, skipping the rest,
// and returns how many it wrote.
func (r *Receiver) Append(records []json.RawMessage) (int, error) {
	var buf bytes.Buffer
	n := 0
	for _, rec := range records {
		trimmed := bytes.TrimSpace(rec)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		if err := json.Compact(&buf, trimmed); err != nil {
			continue
		}
		buf.WriteByte('\n')
		n++
	}
	if n == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(r.File), 0o755); err != nil {
		return 0, err
	}
	if info, err := os.Stat(r.File); err == nil && info.Size() >= r.maxLogBytes() {
		if err := os.Rename(r.File, r.File+".1"); err != nil {
			return 0, err
		}
	}
	f, err := os.OpenFile(r.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.Write(buf.Bytes()); err != nil {
		return 0, err
	}
	return n, nil
}

func (r *Receiver) handleScreen(w http.ResponseWriter, req *http.Request) {
	name := req.URL.Query().Get("name")
	if req.ContentLength <= 0 || req.ContentLength > maxScreenBytes {
		reply(w, http.StatusRequestEntityTooLarge, "bad size\n")
		return
	}
	data, err := io.ReadAll(io.LimitReader(req.Body, maxScreenBytes+1))
	if err != nil || len(data) > maxScreenBytes {
		reply(w, http.StatusRequestEntityTooLarge, "bad size\n")
		return
	}
	if !screenName.MatchString(name) || strings.HasPrefix(name, ".") {
		reply(w, http.StatusBadRequest, "bad name or screens full\n")
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	dir := r.ScreensDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		reply(w, http.StatusInternalServerError, "write failed\n")
		return
	}
	if dirSize(dir)+int64(len(data)) > r.maxScreensBytes() {
		reply(w, http.StatusBadRequest, "bad name or screens full\n")
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		reply(w, http.StatusInternalServerError, "write failed\n")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func dirSize(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func (r *Receiver) handleTail(w http.ResponseWriter, req *http.Request) {
	n := defaultTailLines
	if s := req.URL.Query().Get("n"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 {
			reply(w, http.StatusBadRequest, "bad n\n")
			return
		}
		n = min(v, maxTailLines)
	}
	r.mu.Lock()
	lines, err := r.Tail(n)
	r.mu.Unlock()
	if err != nil {
		reply(w, http.StatusInternalServerError, "read failed\n")
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	for _, l := range lines {
		fmt.Fprintf(w, "%s\n", l)
	}
}

// Tail returns the last n lines of the log, oldest first, reaching into the rotated
// generation when the current file has fewer. Missing files read as empty.
func (r *Receiver) Tail(n int) ([]string, error) {
	cur, err := lastLines(r.File, n)
	if err != nil {
		return nil, err
	}
	if len(cur) >= n {
		return cur, nil
	}
	old, err := lastLines(r.File+".1", n-len(cur))
	if err != nil {
		return nil, err
	}
	return append(old, cur...), nil
}

// lastLines reads path backwards in chunks until it has n full lines.
func lastLines(path string, n int) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const chunk = 64 << 10
	pos := info.Size()
	var data []byte
	for pos > 0 && bytes.Count(data, []byte{'\n'}) <= n {
		size := min(int64(chunk), pos)
		pos -= size
		buf := make([]byte, size)
		if _, err := f.ReadAt(buf, pos); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		data = append(buf, data...)
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if pos > 0 && len(all) > 0 {
		all = all[1:] // the first piece may be a partial line
	}
	if len(all) == 1 && all[0] == "" {
		return nil, nil
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all, nil
}

// tailnet is the range Tailscale gives its machines (carrier-grade NAT, never routed on the
// internet).
var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// privateOnly refuses requests whose peer is not on this machine, the local network or the
// tailnet, or that arrived through a Cloudflare tunnel.
func privateOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !IsPrivateRequest(req) {
			reply(w, http.StatusForbidden, "devlog is private: LAN and tailnet only\n")
			return
		}
		next.ServeHTTP(w, req)
	})
}

// IsPrivateRequest reports whether req came directly from a private peer (loopback, LAN,
// link-local or tailnet) and not through a Cloudflare tunnel. A tunnel connects from loopback,
// so requests carrying Cloudflare's headers are refused too.
func IsPrivateRequest(req *http.Request) bool {
	if !IsPrivateAddr(req.RemoteAddr) {
		return false
	}
	return req.Header.Get("Cf-Ray") == "" && req.Header.Get("Cf-Connecting-Ip") == ""
}

// IsPrivateAddr reports whether a "host:port" peer address is loopback, private (RFC 1918,
// fc00::/7), link-local or in Tailscale's range (100.64.0.0/10).
func IsPrivateAddr(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || tailnet.Contains(addr)
}

func reply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
