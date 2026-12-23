package mcpremote

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MinTokenLen is the shortest bearer token Handler accepts as configuration.
const MinTokenLen = 32

// Path is where the MCP endpoint lives; the connector URL is https://<host>/mcp.
const Path = "/mcp"

// Handler serves the MCP endpoint at Path, behind a static bearer token: Claude's custom
// connectors send it as "Authorization: Bearer <token>" (the connector's "API key" sign-in).
// Every request without the token gets 401; any other path gets 404.
func Handler(c *Client, token string, version string) (http.Handler, error) {
	if len(token) < MinTokenLen {
		return nil, errors.New("bearer token must be at least 32 characters")
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Title: "Claudio tasks", Version: version}, &mcp.ServerOptions{
		Instructions: "Claudio is the user's task queue for coding agents. Each task belongs to an app (a repo folder) and usually a project. Use list_tasks for status, search_tasks to find a task by words or id, add_task to queue new work, and approve_task / approve_project to approve drafts.",
	})
	Register(server, c)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		// Stateless: a restart drops no session, and nothing here calls back to the client.
		Stateless: true,
		// The tunnel connects on loopback with the public Host header, which the SDK's DNS
		// rebinding guard would refuse. That guard protects unauthenticated local servers;
		// here every request must carry the bearer token instead.
		DisableLocalhostProtection: true,
	})
	want := sha256.Sum256([]byte(token))
	verify := func(_ context.Context, got string, _ *http.Request) (*auth.TokenInfo, error) {
		h := sha256.Sum256([]byte(got))
		if subtle.ConstantTimeCompare(h[:], want[:]) != 1 {
			return nil, auth.ErrInvalidToken
		}
		// A static token does not expire; the middleware wants an expiration all the same.
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Hour)}, nil
	}
	mux := http.NewServeMux()
	mux.Handle(Path, auth.RequireBearerToken(verify, nil)(mcpHandler))
	return mux, nil
}
