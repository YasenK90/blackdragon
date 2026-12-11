package server

import (
	"context"
	"sync"

	"github.com/blackdragon/blackdragon/agent"
	"github.com/blackdragon/blackdragon/db"
)

// taskProxySticky maps a task id to its pinned proxy_pool entry id, so a task keeps
// one egress proxy for its whole run (a changed egress IP invalidates pinned scope/
// approval). Owned by the Server; guarded by its own mutex.
type taskProxySticky struct {
	mu sync.Mutex
	m  map[int64]int64
}

func (t *taskProxySticky) get(taskID int64) (int64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	id, ok := t.m[taskID]
	return id, ok
}

func (t *taskProxySticky) put(taskID, entryID int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[int64]int64{}
	}
	t.m[taskID] = entryID
}

// pickForTask is the sticky-aware PickProxy over a snapshot of the pool.
func (t *taskProxySticky) pickForTask(entries []db.ProxyPoolEntry, taskID int64) (db.ProxyPoolEntry, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[int64]int64{}
	}
	return db.PickProxy(entries, taskID, t.m)
}

// taskProxyForCtx resolves the sticky per-task proxy address for a tool call, from
// the run identity on ctx. Returns "" (direct) when there is no task identity, no
// DB, or no healthy pool proxy — never a silent wrong proxy. When the task has no
// pin yet, `db.PickProxy` assigns one and records it, so the whole run sticks.
func (s *Server) taskProxyForCtx(ctx context.Context) string {
	if s == nil || s.m == nil || s.m.pg == nil {
		return ""
	}
	taskID := agent.RunInfoFrom(ctx).TaskID
	if taskID == 0 {
		return ""
	}
	if s.taskProxies == nil {
		s.taskProxies = &taskProxySticky{}
	}
	entries, err := s.m.pg.ListProxyPool()
	if err != nil {
		return ""
	}
	e, ok := s.taskProxies.pickForTask(entries, taskID)
	if !ok {
		return ""
	}
	return e.Address
}

// taskProxyAddr is the proxy address a task's own tools (Bash env, WebFetch) use.
// When capture is ON, the recording MITM must stay the proxy (it proves traffic), so
// return ProxyAddr() unchanged. When capture is OFF, prefer the task's sticky pool
// proxy so per-task egress is uniform across Bash/WebFetch and custom tools; fall
// back to ProxyAddr() when the pool is empty or there's no pin.
func (s *Server) taskProxyAddr(taskID int64) string {
	base := s.m.ProxyAddr()
	if s.m.TrafficEnabled() {
		return base // recording MITM owns the path; do not bypass the capture proxy
	}
	if s.m.pg == nil || taskID == 0 {
		return base
	}
	entries, err := s.m.pg.ListProxyPool()
	if err != nil {
		return base
	}
	if s.taskProxies == nil {
		s.taskProxies = &taskProxySticky{}
	}
	if e, ok := s.taskProxies.pickForTask(entries, taskID); ok && e.Address != "" {
		return e.Address
	}
	return base
}
