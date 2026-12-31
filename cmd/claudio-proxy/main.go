// claudio-proxy is the stdio MCP server Claude Code starts in every session. It forwards
// ask_question, record_answer and open_questions to claudio-server and keeps a heartbeat.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/proxy"
	"claudio/internal/serverurl"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	log.SetOutput(os.Stderr) // stdout carries the MCP protocol
	cwd, _ := os.Getwd()
	machine := os.Getenv("CLAUDIO_MACHINE")
	if machine == "" {
		host, _ := os.Hostname()
		machine = strings.ToLower(strings.Split(host, ".")[0])
	}
	id := make([]byte, 8)
	rand.Read(id)

	c := &proxy.Client{
		BaseURL:    serverurl.Resolve(os.Getenv("CLAUDIO_URL")),
		HTTP:       &http.Client{Timeout: 90 * time.Second}, // above the server's 60 s long-poll
		Session:    model.Session{ID: hex.EncodeToString(id), Machine: machine, Cwd: cwd},
		MaxBackoff: 30 * time.Second,
	}
	if raw := strings.TrimSpace(os.Getenv("CLAUDIO_TASK_ID")); raw != "" {
		if tid, err := strconv.ParseInt(raw, 10, 64); err == nil && tid > 0 {
			c.TaskID = &tid
		}
	}
	if raw := strings.TrimSpace(os.Getenv("CLAUDIO_PROJECT_ID")); raw != "" {
		if pid, err := strconv.ParseInt(raw, 10, 64); err == nil && pid > 0 {
			c.ProjectID = &pid
		}
	}
	ctx := context.Background()
	go func() {
		for {
			if err := c.Heartbeat(ctx); err != nil {
				log.Printf("heartbeat: %v", err)
			}
			time.Sleep(30 * time.Second)
		}
	}()

	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "0.1.0"}, nil)
	proxy.Register(server, c, proxy.Options{PollEvery: 30 * time.Second, MaxBlock: 20 * time.Hour})
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
