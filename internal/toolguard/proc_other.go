//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd

package toolguard

// Ported from RuoJi6/BlackDragon (AGPL-3.0) in the three-way merge.
// Source: https://github.com/RuoJi6/BlackDragon

func watchdogAvailable() bool { return false }

func readProcessTreeMemory(_, _, _ int) (int64, []int, bool) {
	return 0, nil, false
}
