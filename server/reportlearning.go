package server

// Reporting-learning mode switch. One mode, read per generation, so a change
// takes effect for the next report without a restart — the same contract as
// rsiLessonsMode.
//
//	off (default)  existing reporting behavior; nothing recorded or changed
//	observe        record the input snapshot and one usage event; deliverable unchanged
//	shadow         record the snapshot, verify an approved revision exactly as it
//	               would be applied, and record the verdict; deliverable unchanged
//	approved       record the snapshot; owner-approved presentation-only guidance
//	               may shape the report (reporting_generation.go)
//
// Unknown values are off, so a future mode name this binary does not understand
// can never enable learning. Even in "approved", consumption is gated by the
// company's current approved revision and every failing check falls back to
// baseline; no mode can auto-adopt a proposal.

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
// snapshot. Every known non-off mode records; whether the deliverable may consume
// approved guidance is a separate, narrower check in reporting_generation.go.
// An unrecognized mode is off — it must never record, which is why this
// re-parses rather than trusting a non-"off" string.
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
