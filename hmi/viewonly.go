package main

// View-only access from other computers.
//
// The touchscreen's browser runs on the Pi itself and connects over
// loopback (127.0.0.1 or ::1). Anything else is a PC somewhere on the
// network: it may look at every page and download the CSV export, but it
// can't change anything. Every request that changes something is a POST
// (start, stop, config, profiles, clear, save to USB), so the rule is:
// only GET/HEAD from a non-loopback address.
//
// The check uses the TCP connection's source address (r.RemoteAddr), never
// a header such as X-Forwarded-For, because a client can write any header
// it likes but can't fake the source address of its own connection. A
// consequence: if a reverse proxy (nginx etc.) is ever put in front of the
// HMI on the same Pi, every request will arrive from loopback and remote
// control is back on. Don't do that without changing this check.

import (
	"log"
	"net"
	"net/http"
)

// isLocal reports whether the request comes from the Pi itself.
func isLocal(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback() // also true for ::ffff:127.0.0.1
}

// viewOnlyGuard lets remote clients read, and refuses anything else.
func viewOnlyGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !isLocal(r) {
			log.Printf("view only: refused %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)
			http.Error(w, "View only: the stand can only be controlled from its touchscreen.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
