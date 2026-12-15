package server

import (
	"testing"
)

// The reporting-learning switch has exactly four states and defaults to off.
// Anything unrecognized — including a value a future version adds and this
// binary does not know — must never enable learning.
func TestReportLearningModeParsing(t *testing.T) {
	cases := map[string]string{
		"":                 "off",
		"off":              "off",
		"observe":          "observe",
		"shadow":           "shadow",
		"approved":         "approved",
		" OFF ":            "off",
		"Approved":         "approved",
		"on":               "off",
		"true":             "off",
		"adopt":            "off",
		"observe,approved": "off",
	}
	for in, want := range cases {
		if got := reportLearningModeFor(in); got != want {
			t.Errorf("reportLearningModeFor(%q) = %q, want %q", in, got, want)
		}
	}
}

// The switch is read from the environment per call, so a change takes effect
// for the next generation without a restart — the same contract as the lessons
// mode switch it mirrors.
func TestReportLearningModeReadsEnv(t *testing.T) {
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "shadow")
	if got := reportLearningMode(); got != "shadow" {
		t.Fatalf("reportLearningMode() = %q, want shadow", got)
	}
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "bogus")
	if got := reportLearningMode(); got != "off" {
		t.Fatalf("unknown mode = %q, want off", got)
	}
}

// Only the modes that record measurements write a snapshot; off writes nothing.
// This milestone consumes no learned guidance in any mode, so the predicate is
// about recording, not adoption.
func TestReportLearningRecordsSnapshot(t *testing.T) {
	for mode, want := range map[string]bool{
		"off": false, "observe": true, "shadow": true, "approved": true, "garbage": false,
	} {
		if got := reportLearningRecordsSnapshot(mode); got != want {
			t.Errorf("reportLearningRecordsSnapshot(%q) = %v, want %v", mode, got, want)
		}
	}
}
