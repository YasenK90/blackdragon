package server

// Reporting-learning mode switch (Phase 1). One mode, read per generation, so a
// change takes effect for the next report without a restart — the same contract
// as rsiLessonsMode.
//
//	off (default)  existing reporting behavior; nothing recorded or changed
//	observe        record the input snapshot; deliverable unchanged
//	shadow         record the snapshot; proposals would be evaluated separately
//	approved       record the snapshot; owner-approved guidance may apply
//
// Phases 0-1 implement recording only. No mode in this binary consumes learned
// guidance: "shadow" and "approved" currently behave exactly like "observe" for
// the deliverable. Unknown values are off, so a future mode name this binary
// does not understand can never enable learning.

import (
	"os"
	"strings"
)

// reportLearningMode returns the configured reporting-learning mode.
func reportLearningMode() string {
	return reportLearningModeFor(os.Getenv("BLACKDRAGON_REPORT_LEARNING"))
}

// reportLearningModeFor maps a raw setting to one of the four known modes.
func reportLearningModeFor(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "observe":
		return "observe"
	case "shadow":
		return "shadow"
	case "approved":
		return "approved"
	default:
		return "off"
	}
}

// reportLearningRecordsSnapshot reports whether this mode records the generation
// snapshot. Recording is the only learning behavior Phases 0-1 implement, so
// every known non-off mode records and nothing else changes. An unrecognized
// mode is off — it must never record, which is why this re-parses rather than
// trusting a non-"off" string.
func reportLearningRecordsSnapshot(mode string) bool {
	return reportLearningModeFor(mode) != "off"
}

// deliverableConsumesSkillInputs reports whether a format renders the resolved
// reporting files. SARIF is assembled from findings only (no skeleton, no
// prompts), so it is the one deliverable that must not record reporting inputs
// — a snapshot for it would name inputs the generation never read. An empty
// format is the default DOCX path.
func deliverableConsumesSkillInputs(format string) bool {
	return strings.ToLower(strings.TrimSpace(format)) != "sarif"
}
