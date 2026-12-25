package api

import (
	"net/http"

	"claudio/internal/devlog"
)

// PrivateOnly refuses requests that come from the internet, because the API has no
// authentication and the server listens on more than loopback. It lets in this machine, the
// local network and the tailnet. A tunnel connects from loopback, so requests carrying the
// headers Cloudflare adds are refused too: a route pointed at this port by mistake gets 403.
func PrivateOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !devlog.IsPrivateRequest(r) {
			http.Error(w, "claudio-server is private: LAN and tailnet only", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
