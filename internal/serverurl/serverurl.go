// Package serverurl decides which claudio-server the clients (claudio-proxy, claudio,
// claudio-runner, claudio-mcp) talk to.
package serverurl

import (
	"net/http"
	"strings"
	"time"
)

const (
	// Default is claudio-server on the PC. The PC has this address set statically, every
	// machine at home reaches it, and Tailscale carries it to the phone away from home.
	Default = "http://192.168.1.3:4610"

	// previous is the Mac Mini's door, where the server ran until the move to the PC. New
	// client binaries reach every machine through git-sync before the server itself moves,
	// so until then they must keep finding it here. Delete this, and the probe in Resolve,
	// once the move is done (docs/server-move.md).
	previous = "http://192.168.1.1:4610"

	probeTimeout = 2 * time.Second
)

// Resolve returns the server's base URL, with no trailing slash. An explicit URL
// (CLAUDIO_URL or a flag) wins and is never probed. Without one it is Default, unless
// Default does not answer and the previous address does. The choice holds for the life of
// the process.
func Resolve(explicit string) string {
	return resolve(explicit, Default, previous, probeTimeout)
}

func resolve(explicit, def, prev string, timeout time.Duration) string {
	if u := strings.TrimRight(strings.TrimSpace(explicit), "/"); u != "" {
		return u
	}
	client := &http.Client{Timeout: timeout}
	if !healthy(client, def) && healthy(client, prev) {
		return prev
	}
	return def
}

func healthy(client *http.Client, base string) bool {
	res, err := client.Get(base + "/health")
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}
