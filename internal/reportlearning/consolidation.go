package reportlearning

// Consolidation preview: a strictly read-only look at the candidate/validated
// revisions an audience already holds, grouped by item slot, classified into
// distinct, near-duplicate and conflicting clusters. It never inserts, updates
// or deletes a row and never records a decision; a human still decides what to
// merge, and conflicts always go to review with no suggestion.

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Classification values for a consolidation group.
const (
	consolidationDistinct      = "distinct"
	consolidationNearDuplicate = "near_duplicate"
	consolidationConflict      = "conflict"
)

// Similarity thresholds. A pair at or above conflictSimilarity with opposite
// polarity is a contradiction; a group whose every pair is at or above
// duplicateSimilarity is near-duplicate guidance.
const (
	conflictSimilarity  = 0.25
	duplicateSimilarity = 0.6
)

// ConsolidationMember is one revision of an item slot with its live support.
type ConsolidationMember struct {
	RevisionID  int64
	Content     string
	LiveSources int
}

// ConsolidationGroup is one item slot's live revisions plus their
// classification. SuggestedContent is only set for a near-duplicate group; a
// conflict deliberately has no suggestion because it needs a human.
type ConsolidationGroup struct {
	Category         string
	Section          string
	Locale           string
	Classification   string
	Members          []ConsolidationMember
	SuggestedContent string
}

// PreviewConsolidation groups the candidate/validated revisions with at least
// one live source for companyID by (category, section, locale) and classifies
// each group without changing anything. A non-positive audience holds no
// memory a caller could name, so it previews nothing. Output ordering is fully
// deterministic: groups by slot, members by revision id.
func (s *Service) PreviewConsolidation(companyID int64) ([]ConsolidationGroup, error) {
	if companyID <= 0 {
		return []ConsolidationGroup{}, nil
	}

	cands, err := s.store.ListMemoryCandidates(&companyID)
	if err != nil {
		return nil, err
	}

	type slot struct{ category, section, locale string }
	grouped := map[slot][]ConsolidationMember{}
	for _, c := range cands {
		// A revision nobody vouches for is not support for anything.
		if c.LiveSources < 1 {
			continue
		}
		k := slot{c.Item.Category, c.Item.Section, c.Item.Locale}
		grouped[k] = append(grouped[k], ConsolidationMember{
			RevisionID:  c.Revision.ID,
			Content:     c.Revision.Content,
			LiveSources: c.LiveSources,
		})
	}

	// Map iteration order is random; sort the slots so callers see a stable
	// preview.
	keys := make([]slot, 0, len(grouped))
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].category != keys[j].category {
			return keys[i].category < keys[j].category
		}
		if keys[i].section != keys[j].section {
			return keys[i].section < keys[j].section
		}
		return keys[i].locale < keys[j].locale
	})

	out := make([]ConsolidationGroup, 0, len(keys))
	for _, k := range keys {
		members := grouped[k]
		sort.Slice(members, func(i, j int) bool { return members[i].RevisionID < members[j].RevisionID })
		classification, suggestion := classifyGroup(members)
		out = append(out, ConsolidationGroup{
			Category:         k.category,
			Section:          k.section,
			Locale:           k.locale,
			Classification:   classification,
			Members:          members,
			SuggestedContent: suggestion,
		})
	}
	return out, nil
}

// classifyGroup classifies one slot's members and, for near-duplicates,
// suggests the best-supported member. It is a pure function of its input, and
// its suggestion is independent of member order, so previews and tests are
// deterministic. Rules are applied in order:
//
//  1. one member (or none) is distinct;
//  2. any pair that is at least conflictSimilarity similar but has opposite
//     polarity is a conflict: nothing is merged without a human;
//  3. when every pair is at least duplicateSimilarity similar, the group is a
//     near-duplicate and the best-supported member is suggested;
//  4. everything else is distinct.
func classifyGroup(members []ConsolidationMember) (classification, suggestion string) {
	if len(members) <= 1 {
		return consolidationDistinct, ""
	}

	tok := make([]map[string]bool, len(members))
	pol := make([]bool, len(members))
	for i, m := range members {
		tok[i] = tokens(m.Content)
		pol[i] = polarity(m.Content)
	}

	for i := 0; i < len(members); i++ {
		for j := i + 1; j < len(members); j++ {
			if jaccard(tok[i], tok[j]) >= conflictSimilarity && pol[i] != pol[j] {
				return consolidationConflict, ""
			}
		}
	}

	for i := 0; i < len(members); i++ {
		for j := i + 1; j < len(members); j++ {
			if jaccard(tok[i], tok[j]) < duplicateSimilarity {
				return consolidationDistinct, ""
			}
		}
	}

	return consolidationNearDuplicate, bestSupportedContent(members)
}

// bestSupportedContent returns the content of the member with the most live
// sources, then the longest content in runes, then the lowest revision id.
// Those keys are a total order over distinct revision ids, so the choice does
// not depend on the input order.
func bestSupportedContent(members []ConsolidationMember) string {
	best := members[0]
	for _, m := range members[1:] {
		switch {
		case m.LiveSources != best.LiveSources:
			if m.LiveSources > best.LiveSources {
				best = m
			}
		case utf8.RuneCountInString(m.Content) != utf8.RuneCountInString(best.Content):
			if utf8.RuneCountInString(m.Content) > utf8.RuneCountInString(best.Content) {
				best = m
			}
		case m.RevisionID < best.RevisionID:
			best = m
		}
	}
	return best.Content
}

// polarityCues are the substrings that mark guidance as a prohibition. Matching
// is a plain case-insensitive substring test, so "no " keeps its trailing
// space: it must be a word, not the start of "notable".
var polarityCues = []string{"do not", "don't", "never", "avoid", "must not", "no "}

// polarity reports whether text contains a negation cue.
func polarity(s string) bool {
	lower := strings.ToLower(s)
	for _, cue := range polarityCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

// tokens returns the set of lowercased runs of Unicode letters and digits whose
// rune length is at least 2. Single-character noise ("a", "1") is dropped;
// punctuation separates runs.
func tokens(s string) map[string]bool {
	out := map[string]bool{}
	var run []rune
	flush := func() {
		if len(run) >= 2 {
			out[string(run)] = true
		}
		run = run[:0]
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			run = append(run, r)
			continue
		}
		flush()
	}
	flush()
	return out
}

// jaccard returns the Jaccard similarity of two token sets: the size of their
// intersection over the size of their union. Two empty sets have no similarity
// to report, so the result is 0 rather than NaN.
func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	inter := 0
	for t := range a {
		if b[t] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
