package server

import (
	"testing"
)

// taskProxyAddr prefers the task's sticky pool proxy when capture is OFF (the MITM
// path must stay the recording proxy); with no DB it falls back to ProxyAddr().
func TestTaskProxyAddrNoDBFallsBack(t *testing.T) {
	s := &Server{m: &Manager{}}
	got := s.taskProxyAddr(7)
	if got != s.m.ProxyAddr() {
		t.Fatalf("no DB: taskProxyAddr=%q, want ProxyAddr fallback %q", got, s.m.ProxyAddr())
	}
}
