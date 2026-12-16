package reportlearning

// Scoped retrieval: a deterministic, bounded selection of the eligible
// reporting memory one generation may consume. Phase 4 runs it in shadow mode.
// It reads the Task 1 query, ranks within each section and applies size limits;
// it never writes a row, records a decision, calls a model, reads a clock or
// touches the network. Because this is the future approved selector, it enforces
// the same eligibility bar the store query already applies.

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/blackdragon/blackdragon/db"
)

// validRetrievalSection is the 0040 report-section vocabulary. A caller's
// section name outside this set is a typo rather than a request for nothing, so
// normalization drops it instead of passing it to the store.
var validRetrievalSection = map[string]bool{
	db.MemorySectionExecutiveSummary: true,
	db.MemorySectionFindings:         true,
	db.MemorySectionRemediation:      true,
	db.MemorySectionCompliance:       true,
	db.MemorySectionFormatting:       true,
	db.MemorySectionPrivacy:          true,
	db.MemorySectionMethodology:      true,
	db.MemorySectionAppendix:         true,
}

// RetrievalLimits bounds one selection. A non-positive field means that
// dimension is unlimited; DefaultRetrievalLimits is what callers use.
type RetrievalLimits struct {
	PerSection int
	TotalRunes int
	MaxItems   int
}

// DefaultRetrievalLimits returns the Phase 4 selection limits.
func DefaultRetrievalLimits() RetrievalLimits {
	return RetrievalLimits{PerSection: 3, TotalRunes: 1200, MaxItems: 12}
}

// SelectedRevision is one eligible revision chosen for a generation.
type SelectedRevision struct {
	RevisionID, ItemID                 int64
	Category, Section, Locale, Content string
	LiveSources                        int
}

// RetrievalResult is one deterministic selection. Reason is empty on a
// successful run, including one whose selection happens to be empty.
type RetrievalResult struct {
	Selected   []SelectedRevision
	Considered int
	Dropped    int
	Reason     string
}

// IDs returns the selected revision ids in result order.
func (r RetrievalResult) IDs() []int64 {
	ids := make([]int64, len(r.Selected))
	for i, sel := range r.Selected {
		ids[i] = sel.RevisionID
	}
	return ids
}

// Retrieve selects at most limits' worth of eligible revisions for one
// audience, locale and set of report sections. Sections are normalized to the
// 0040 vocabulary (trimmed, unknown dropped, duplicates removed, caller order
// kept). Within each section the ranking is live-source count descending, then
// content rune length ascending, then revision id ascending. Limits are applied
// in normalized-section order: PerSection per section, MaxItems overall and
// TotalRunes over the selected content. A candidate that would exceed a limit is
// skipped, never truncated, and counted in Dropped; a non-positive limit is
// unlimited. Considered is every row the store returned.
func (s *Service) Retrieve(companyID int64, locale string, sections []string, limits RetrievalLimits) (RetrievalResult, error) {
	normalized := normalizeRetrievalSections(sections)
	if len(normalized) == 0 {
		return RetrievalResult{Reason: "no_sections"}, nil
	}
	if companyID <= 0 {
		return RetrievalResult{Reason: "no_audience"}, nil
	}
	if locale == "" {
		return RetrievalResult{Reason: "no_locale"}, nil
	}

	cands, err := s.store.SelectMemoryRevisions(companyID, locale, normalized, 0)
	if err != nil {
		return RetrievalResult{}, err
	}

	// Bucket by normalized section so output order follows the caller's section
	// order regardless of the order the store returned rows in.
	bySection := make(map[string][]*db.MemoryCandidate, len(normalized))
	for _, c := range cands {
		bySection[c.Item.Section] = append(bySection[c.Item.Section], c)
	}

	result := RetrievalResult{Selected: []SelectedRevision{}, Considered: len(cands)}
	runes, total := 0, 0
	for _, section := range normalized {
		rows := bySection[section]
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].LiveSources != rows[j].LiveSources {
				return rows[i].LiveSources > rows[j].LiveSources
			}
			li, lj := utf8.RuneCountInString(rows[i].Revision.Content), utf8.RuneCountInString(rows[j].Revision.Content)
			if li != lj {
				return li < lj
			}
			return rows[i].Revision.ID < rows[j].Revision.ID
		})

		kept := 0
		for _, c := range rows {
			if limits.PerSection > 0 && kept >= limits.PerSection {
				result.Dropped++
				continue
			}
			if limits.MaxItems > 0 && total >= limits.MaxItems {
				result.Dropped++
				continue
			}
			size := utf8.RuneCountInString(c.Revision.Content)
			if limits.TotalRunes > 0 && runes+size > limits.TotalRunes {
				result.Dropped++
				continue
			}
			result.Selected = append(result.Selected, SelectedRevision{
				RevisionID:  c.Revision.ID,
				ItemID:      c.Item.ID,
				Category:    c.Item.Category,
				Section:     c.Item.Section,
				Locale:      c.Item.Locale,
				Content:     c.Revision.Content,
				LiveSources: c.LiveSources,
			})
			runes += size
			kept++
			total++
		}
	}
	return result, nil
}

// shadowSelectMsg is the one line every shadow selection emits.
const shadowSelectMsg = "report memory shadow selection"

// ShadowSelect runs the selector for one task in shadow mode: it resolves the
// task's audience, selects the eligible revisions Retrieve would select, and
// records the outcome in one structured log line. It is read-only — no memory
// row, decision or status changes, and the deliverable is untouched.
//
// A task with no single audience (nil, e.g. a company-less task) selects
// nothing and reports Reason "ambiguous_audience" without querying memory. The
// log line keeps its shape there too: company_id is logged as 0, since there is
// no company to name and an absent attribute would make the line harder to
// parse than a sentinel.
func (s *Service) ShadowSelect(taskID, locale string, sections []string, limits RetrievalLimits) (RetrievalResult, error) {
	companyID, err := s.store.ReportTaskAudience(taskID)
	if err != nil {
		return RetrievalResult{}, err
	}
	if companyID == nil {
		result := RetrievalResult{Reason: "ambiguous_audience"}
		s.logger.Info(shadowSelectMsg,
			"task_id", taskID,
			"company_id", int64(0),
			"selected", result.IDs(),
			"considered", result.Considered,
			"dropped", result.Dropped,
			"reason", result.Reason)
		return result, nil
	}

	result, err := s.Retrieve(*companyID, locale, sections, limits)
	if err != nil {
		return RetrievalResult{}, err
	}
	s.logger.Info(shadowSelectMsg,
		"task_id", taskID,
		"company_id", *companyID,
		"selected", result.IDs(),
		"considered", result.Considered,
		"dropped", result.Dropped,
		"reason", result.Reason)
	return result, nil
}

// normalizeRetrievalSections trims each name, drops empty and unknown names and
// dedupes while keeping the caller's first-occurrence order.
func normalizeRetrievalSections(sections []string) []string {
	out := make([]string, 0, len(sections))
	seen := make(map[string]bool, len(sections))
	for _, raw := range sections {
		name := strings.TrimSpace(raw)
		if !validRetrievalSection[name] || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
