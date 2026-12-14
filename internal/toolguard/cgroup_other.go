//go:build !linux

package toolguard

// Ported from RuoJi6/BlackDragon (AGPL-3.0) in the three-way merge.
// Source: https://github.com/RuoJi6/BlackDragon

import "os/exec"

func CgroupV2Available() bool { return false }

type cgroupScope struct {
	dir    string
	active bool
}

func newCgroupScope(_ int64, _ int) *cgroupScope { return nil }
func openCgroupScope(_ string) *cgroupScope      { return nil }
func (*cgroupScope) CloseFD()                    {}
func (*cgroupScope) Kill()                       {}
func (*cgroupScope) OOMKilled() bool             { return false }
func (*cgroupScope) Cleanup()                    {}

func startCommand(cmd *exec.Cmd, _ *cgroupScope) (*exec.Cmd, error) {
	return cmd, cmd.Start()
}
