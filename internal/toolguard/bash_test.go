package toolguard

// Ported from RuoJi6/ARTEX (AGPL-3.0) in the three-way merge.
// Source: https://github.com/RuoJi6/ARTEX

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// The guard must not engage when a sandbox is active: the container enforces
// its own limits, and a second limit kills the command at the wrong threshold
// and reports the wrong cause.
func TestHostBashDelegatesWhenSandboxActive(t *testing.T) {
	old := SandboxActive
	SandboxActive = func() bool { return true }
	defer func() { SandboxActive = old }()

	inner := &fakeTool{called: false}
	h := &HostBash{CoreTool: inner, Inner: inner, Cfg: Config{}}
	if _, err := h.Call(context.Background(), json.RawMessage(`{"command":"echo hi"}`), nil); err != nil {
		t.Fatal(err)
	}
	if !inner.called {
		t.Fatal("sandbox active: HostBash must delegate to the inner (sandbox) tool")
	}
}

func TestHostBashRunsWhenNoSandbox(t *testing.T) {
	old := SandboxActive
	SandboxActive = func() bool { return false }
	defer func() { SandboxActive = old }()

	inner := &fakeTool{called: false}
	h := &HostBash{CoreTool: inner, Inner: inner, Cfg: Config{}}
	res, err := h.Call(context.Background(), json.RawMessage(`{"command":"printf guard-ok"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if inner.called {
		t.Fatal("no sandbox: the inner tool must not run")
	}
	if !strings.Contains(resText(res), "guard-ok") {
		t.Fatalf("output = %q, want to contain guard-ok", resText(res))
	}
}

type fakeTool struct{ called bool }

func (f *fakeTool) Name() string                           { return "Bash" }
func (f *fakeTool) Description() string                    { return "" }
func (f *fakeTool) Prompt() string                         { return "" }
func (f *fakeTool) InputSchema() map[string]any            { return map[string]any{} }
func (f *fakeTool) IsReadOnly(json.RawMessage) bool        { return false }
func (f *fakeTool) IsConcurrencySafe(json.RawMessage) bool { return false }
func (f *fakeTool) CheckPermissions(context.Context, json.RawMessage, permission.Context) permission.Decision {
	return permission.Decision{}
}
func (f *fakeTool) Call(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
	f.called = true
	return actool.Text("inner"), nil
}

func resText(r actool.Result) string { return fmt.Sprint(r) }
