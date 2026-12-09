package report

// Coverage report: renders the task's coverage ledger (db.CoverageLedger, modeled
// on strix's coverage document) to an attachable Markdown section. The point is
// honesty: an incomplete/blocked run is never shown as covered, and an unexamined
// risk class is never shown as clean.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// BuildCoverage renders a coverage ledger to Markdown.
func BuildCoverage(l *db.CoverageLedger) string {
	var b strings.Builder
	b.WriteString("## Coverage\n\n")
	if l == nil {
		b.WriteString("_No coverage ledger recorded for this run._\n")
		return b.String()
	}

	// Completeness banner: an incomplete run is stated, never implied.
	if c := l.Completeness; c != nil && !c.Complete {
		state := c.State
		if state == "" {
			state = "incomplete"
		}
		b.WriteString(fmt.Sprintf("> **Incomplete run (%s).** %s\n\n", state, strings.TrimSpace(c.Caveat)))
	}

	// Findings by class (machine-observed).
	if len(l.FindingsByClass) > 0 {
		keys := make([]string, 0, len(l.FindingsByClass))
		for k := range l.FindingsByClass {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("**Findings by risk class:** ")
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s (%d)", k, l.FindingsByClass[k]))
		}
		b.WriteString(strings.Join(parts, ", "))
		b.WriteString("\n\n")
	}

	// Per-surface outcomes. A surface is "covered" only when it has a recorded
	// outcome that is not needs-follow-up.
	if len(l.Entries) > 0 {
		b.WriteString("| Surface | Risk area | Outcome | Evidence |\n|---|---|---|---|\n")
		for _, e := range l.Entries {
			ev := e.Evidence
			if ev == "" {
				ev = e.Reason
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", cell(e.Surface), cell(e.RiskArea), outcomeLabel(e.Outcome), cell(ev)))
		}
		b.WriteString("\n")
	}

	// Unexamined mandatory risk classes: never clean.
	if len(l.Unexamined) > 0 {
		b.WriteString("**Unexamined risk classes (not clean — not tested):** ")
		b.WriteString(strings.Join(l.Unexamined, ", "))
		b.WriteString("\n\n")
	}

	// Open gaps.
	if len(l.Gaps) > 0 {
		b.WriteString("**Open gaps:**\n")
		for _, g := range l.Gaps {
			target := g.RiskArea
			if g.Surface != "" {
				target = g.Surface + " / " + g.RiskArea
			}
			b.WriteString(fmt.Sprintf("- %s: %s\n", g.Kind, target))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func outcomeLabel(o string) string {
	switch o {
	case db.OutcomeReported:
		return "reported"
	case db.OutcomeNoIssueFound:
		return "tested, no issue found"
	case db.OutcomeRuledOut:
		return "ruled out"
	case db.OutcomeNotApplicable:
		return "not applicable"
	case db.OutcomeNeedsFollowUp:
		return "needs follow-up (not covered)"
	default:
		if o == "" {
			return "unrecorded"
		}
		return o
	}
}

// cell escapes a Markdown table cell (pipes and newlines).
func cell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
