// Package iosversion tracks the latest published iOS build by polling the OTA manifest that
// ./deploy uploads, so claudio-server can tell connected apps they are out of date.
package iosversion

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultInterval is the time between two polls.
	DefaultInterval = 15 * time.Second
	// DefaultTimeout caps one poll.
	DefaultTimeout = 5 * time.Second

	maxManifestBytes = 1 << 20
)

// node is any XML element: a property list is a tree of these.
type node struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Nodes   []node `xml:",any"`
}

// value returns the element after <key>name</key> in a <dict>, or nil.
func (n *node) value(name string) *node {
	if n == nil || n.XMLName.Local != "dict" {
		return nil
	}
	for i := 0; i+1 < len(n.Nodes); i += 2 {
		if n.Nodes[i].XMLName.Local == "key" && strings.TrimSpace(n.Nodes[i].Text) == name {
			return &n.Nodes[i+1]
		}
	}
	return nil
}

// first returns the first element of an <array>, or nil.
func (n *node) first() *node {
	if n == nil || n.XMLName.Local != "array" || len(n.Nodes) == 0 {
		return nil
	}
	return &n.Nodes[0]
}

// ParseManifest reads items[0].metadata["bundle-version"] from an Apple OTA manifest (an XML
// property list). It is the Go twin of AppUpdateCheck.manifestVersion in the app.
func ParseManifest(data []byte) (string, error) {
	var plist node
	if err := xml.Unmarshal(data, &plist); err != nil {
		return "", fmt.Errorf("parse manifest: %w", err)
	}
	if plist.XMLName.Local != "plist" || len(plist.Nodes) == 0 {
		return "", errors.New("parse manifest: not a property list")
	}
	v := plist.Nodes[0].value("items").first().value("metadata").value("bundle-version")
	if v == nil || v.XMLName.Local != "string" || strings.TrimSpace(v.Text) == "" {
		return "", errors.New("parse manifest: no bundle-version")
	}
	return strings.TrimSpace(v.Text), nil
}

// Poller keeps the last good version read from a manifest URL. Set the exported fields before
// Run. Latest is safe to call from any goroutine and never waits for the network.
type Poller struct {
	URL string
	// Interval and Timeout default to DefaultInterval and DefaultTimeout.
	Interval time.Duration
	Timeout  time.Duration
	// OnChange, if set, gets each new version, including the first one, after Latest returns it.
	OnChange func(version string)

	mu     sync.RWMutex
	latest string
}

// Latest returns the last good version, or "" when none is known yet or the feature is off
// (a nil Poller).
func (p *Poller) Latest() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.latest
}

// Run polls now and then every Interval until ctx ends. It returns at once when the Poller is
// nil or has no URL. An error keeps the last good version and is logged once per outage.
func (p *Poller) Run(ctx context.Context) {
	if p == nil || p.URL == "" {
		return
	}
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	failing := false
	for {
		err := p.poll(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failing {
			log.Printf("ios version: %v (keeping %q, still polling)", err, p.Latest())
		} else if err == nil && failing {
			log.Printf("ios version: manifest readable again (%s)", p.Latest())
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// poll fetches the manifest once and records a changed version.
func (p *Poller) poll(ctx context.Context) error {
	v, err := p.fetch(ctx)
	if err != nil {
		return err
	}
	p.mu.Lock()
	changed := v != p.latest
	p.latest = v
	p.mu.Unlock()
	if changed {
		log.Printf("ios version: latest published is %s", v)
		if p.OnChange != nil {
			p.OnChange(v)
		}
	}
	return nil
}

func (p *Poller) fetch(ctx context.Context) (string, error) {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u, err := url.Parse(p.URL)
	if err != nil {
		return "", err
	}
	// A one-off query string makes a CDN edge ask the origin, whatever its cache rules say.
	q := u.Query()
	q.Set("t", strconv.FormatInt(time.Now().UnixNano(), 10))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", p.URL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes))
	if err != nil {
		return "", err
	}
	return ParseManifest(data)
}
