package api

import (
	"net/http"
	"net/netip"

	"claudio/internal/devlog"
)

// tailnet is the range Tailscale gives its machines (carrier-grade NAT, never routed on the
// internet).
var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// PrivateOnly refuses requests that come from the internet, because the API has no
// authentication and the server listens on more than loopback. It lets in this machine, the
// local network and the tailnet. A tunnel connects from loopback, so requests carrying the
// headers Cloudflare adds are refused too: a route pointed at this port by mistake gets 403.
func PrivateOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		private := err == nil && (devlog.IsLANAddr(r.RemoteAddr) || tailnet.Contains(peer.Addr().Unmap()))
		if !private || r.Header.Get("Cf-Ray") != "" || r.Header.Get("Cf-Connecting-Ip") != "" {
			http.Error(w, "claudio-server is private: LAN and tailnet only", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
