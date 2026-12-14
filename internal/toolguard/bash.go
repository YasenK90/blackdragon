package toolguard

// Ported from RuoJi6/BlackDragon (AGPL-3.0) in the three-way merge.
// Source: https://github.com/RuoJi6/BlackDragon

// Host-mode Bash guard (merge of Ruo_artex's toolguard with OG).
//
// Ruo's guardBash ran every command through Ruo's own sandbox manager. That
// manager is not part of this merge (OG owns the sandbox), so the guard here is
// new code with the same shape: it applies Ruo's primitives — cgroup memory and
// PID caps, a timeout, and a capped output buffer — to the command that runs on
// the HOST.
//
// The split is deliberate and is pinned by a test: when a sandbox executor is
// active the container already enforces limits, so this guard must not engage
// (double enforcement kills commands at two different limits and reports the
// wrong cause).

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	actool "github.com/Autumn-27/norma/tool"

	"log/slog"

	"github.com/blackdragon/blackdragon/internal/honeyguard"
	"github.com/blackdragon/blackdragon/internal/otguard"
)

// SandboxActive reports whether a sandbox executor is installed for this
// process. It is a variable so tests can substitute it.
var SandboxActive = func() bool { return false }

// HostBash runs a Bash command on the host under the toolguard limits. It is
// only reached when no sandbox is active.
type HostBash struct {
	actool.CoreTool                 // metadata + permission checks come from the wrapped tool
	Inner           actool.CoreTool // the sandbox-aware tool HostBash delegates to
	Cfg             Config
}

// Call parses the SDK Bash arguments, runs the command through Run, and renders
// the captured output the same way the SDK tool does.
func (t *HostBash) Call(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if SandboxActive() {
		return t.Inner.Call(ctx, input, tc)
	}
	var in struct {
		Command   string `json:"command"`
		TimeoutMS int    `json:"timeout_ms"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Errorf(fmt.Sprintf("Error: invalid Bash arguments: %v", err)), nil
	}
	if strings.TrimSpace(in.Command) == "" {
		return actool.Errorf("Error: command is required"), nil
	}
	// OT/ICS guard (Phase 2): refuse a host-mode command that would send bytes to
	// an industrial process-protocol port before it runs. A reduction of risk on
	// the host path; the sandbox path relies on the container's isolation.
	if d := otguard.Classify(in.Command); d.Refused {
		return actool.Errorf(fmt.Sprintf("Error: command refused by the OT/ICS guard — %s. Port discovery without an application payload (naabu/nmap, nc -z) and identification reads are permitted; a byte emission to a process protocol is not.", d.Reason)), nil
	}
	// Honeyguard advisory (Phase 3): static detection of commands that execute
	// target-delivered artifacts (curl|bash, base64|sh, /dev/tcp, pickle.loads,
	// installing a sourced package). It logs the top finding; it does not block, so
	// it is a reduction of risk, not a gate — the model-backed closed judge owns the
	// decision.
	if rep := honeyguard.Scan(in.Command); rep.Top() != nil {
		f := rep.Top()
		slog.Warn("honeyguard: command matches a high-risk execution pattern",
			"rule", f.Rule, "severity", f.Severity, "reason", f.Reason)
	}
	workDir := ""
	if tc != nil {
		workDir = tc.WorkingDir
	}
	shell, args := shellCmd(in.Command)
	cmd := exec.Command(shell, args...)
	cmd.Dir = workDir
	if tc != nil && len(tc.Env) > 0 {
		cmd.Env = tc.Env
	}

	to := t.Cfg.ResolveTimeout(in.TimeoutMS)
	cctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()

	res := Run(cctx, t.Cfg, cmd)

	var b strings.Builder
	if res.Output != "" {
		b.WriteString(res.Output)
	}
	switch {
	case res.MemoryKilled:
		b.WriteString("\n[toolguard] command killed: memory limit " + FormatMemoryKilled(res.PeakMemoryBytes, res.MemoryLimitBytes, res.KilledByCgroup))
	case res.TimedOut:
		b.WriteString(fmt.Sprintf("\n[toolguard] command killed: exceeded the %s timeout", to))
	case res.OutputTruncated:
		b.WriteString("\n[toolguard] output truncated")
	}
	if res.Err != nil && !res.TimedOut && !res.MemoryKilled {
		return actool.Errorf(fmt.Sprintf("Error running command: %v", res.Err)), nil
	}
	out := b.String()
	if tc != nil {
		out = actool.Capture(tc, out)
	}
	// Privacy gateway seam: re-tokenize tool output before it returns to the model.
	// nil (default) = no-op; the run's Config carries its vault tokenizer.
	if t.Cfg.Tokenize != nil {
		out = t.Cfg.Tokenize(out)
	}
	return actool.Text(out), nil
}

func shellCmd(command string) (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C", command}
	}
	return "/bin/sh", []string{"-c", command}
}
