package server

import (
	"context"
	"testing"

	"github.com/blackdragon/blackdragon/agent"
)

// taskProxyForCtx resolves a task's sticky pool proxy from the run identity on ctx.
// With no task identity or no DB, it returns "" (direct) — never a silent wrong proxy.
func TestTaskProxyNoIdentityIsEmpty(t *testing.T) {
	s := &Server{}
	if got := s.taskProxyForCtx(context.Background()); got != "" {
		t.Fatalf("no RunInfo -> %q, want empty (direct)", got)
	}
}

func TestTaskProxyNoDBIsEmpty(t *testing.T) {
	s := &Server{}
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 7})
	if got := s.taskProxyForCtx(ctx); got != "" {
		t.Fatalf("no DB -> %q, want empty", got)
	}
}
