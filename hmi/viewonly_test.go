package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestViewOnlyGuard(t *testing.T) {
	reached := false
	h := viewOnlyGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))

	cases := []struct {
		method, remote string
		allowed        bool
	}{
		{"POST", "127.0.0.1:50000", true},   // touchscreen (IPv4 loopback)
		{"POST", "[::1]:50000", true},       // touchscreen (IPv6 loopback)
		{"POST", "127.0.1.1:50000", true},   // all of 127/8 is loopback
		{"GET", "192.168.1.20:50000", true}, // remote PC may look...
		{"HEAD", "192.168.1.20:50000", true},
		{"POST", "192.168.1.20:50000", false}, // ...but not touch
		{"PUT", "10.0.0.5:50000", false},
		{"DELETE", "[fe80::1]:50000", false},
		{"POST", "garbage", false}, // unparseable address: refuse
	}
	for _, c := range cases {
		reached = false
		req := httptest.NewRequest(c.method, "/station/1/do/start", nil)
		req.RemoteAddr = c.remote
		// A header can't make a remote request local.
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if reached != c.allowed {
			t.Errorf("%s from %s: reached handler = %v, want %v", c.method, c.remote, reached, c.allowed)
		}
		if !c.allowed && rec.Code != http.StatusForbidden {
			t.Errorf("%s from %s: status %d, want 403", c.method, c.remote, rec.Code)
		}
	}
}
