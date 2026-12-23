// claudio-mcp is the remote MCP server for Claude's custom connectors (claude.ai and the
// Claude iOS app): list, search, add and approve Claudio tasks over streamable HTTP at /mcp,
// behind a bearer token. It is the only Claudio process a public tunnel may reach; it calls
// claudio-server's API on the LAN and never exposes it.
//
// Environment:
//
//	CLAUDIO_MCP_TOKEN  required, 32+ characters: the connector's API key (Authorization: Bearer)
//	CLAUDIO_URL        claudio-server's LAN address (default http://192.168.1.1:4610)
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"claudio/internal/mcpremote"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:4620", "listen address; point the tunnel at it")
	flag.Parse()

	baseURL := strings.TrimRight(os.Getenv("CLAUDIO_URL"), "/")
	if baseURL == "" {
		baseURL = "http://192.168.1.1:4610"
	}
	c := &mcpremote.Client{BaseURL: baseURL, HTTP: &http.Client{Timeout: 20 * time.Second}}
	h, err := mcpremote.Handler(c, os.Getenv("CLAUDIO_MCP_TOKEN"), "0.1.0")
	if err != nil {
		log.Fatalf("CLAUDIO_MCP_TOKEN: %v (generate one with: openssl rand -hex 32)", err)
	}
	srv := &http.Server{Addr: *addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("claudio-mcp on http://%s%s, API %s", *addr, mcpremote.Path, baseURL)
	log.Fatal(srv.ListenAndServe())
}
