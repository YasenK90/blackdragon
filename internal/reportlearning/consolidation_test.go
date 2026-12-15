package reportlearning

import (
	"errors"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// consolidationCandidate builds a candidate row for the fake store. Only the
// fields the preview reads are populated.
func consolidationCandidate(revisionID int64, category, section, locale, content string, live int) *db.MemoryCandidate {
	return &db.MemoryCandidate{
		Item: db.MemoryItem{
			Category: category,
			Section:  section,
			Locale:   locale,
		},
		Revision:    db.MemoryRevision{ID: revisionID, Content: content},
		LiveSources: live,
	}
}

func TestTokensLowercasesAndSplits(t *testing.T) {
	got := tokens("Keep THE summary, keep it!")
	want := map[string]bool{"keep": true, "the": true, "summary": true, "it": true}
	if !equalSets(got, want) {
		t.Fatalf("tokens = %v, want %v", got, want)
	}
}

func TestTokensDropsOneRuneRuns(t *testing.T) {
	if got := tokens("a I x 1"); len(got) != 0 {
		t.Fatalf("tokens of one-rune runs = %v, want empty", got)
	}
	// The rule is a rune length of at least 2, so a two-rune word survives; only
	// single-character noise is dropped.
	if got := tokens("a of"); !equalSets(got, map[string]bool{"of": true}) {
		t.Fatalf("tokens(a of) = %v, want {of}", got)
	}
}

func TestTokensDeduplicates(t *testing.T) {
	if got := tokens("keep keep  keep"); !equalSets(got, map[string]bool{"keep": true}) {
		t.Fatalf("tokens = %v, want one token", got)
	}
}

func TestTokensUnicodeLetters(t *testing.T) {
	got := tokens("Café Über naïve")
	want := map[string]bool{"café": true, "über": true, "naïve": true}
	if !equalSets(got, want) {
		t.Fatalf("tokens = %v, want %v", got, want)
	}
}

func TestPolarityCues(t *testing.T) {
	for _, text := range []string{
		"do not include technical detail",
		"we don't merge revisions",
		"never widen the audience",
		"avoid speculation",
		"must not leak hostnames",
		"no technical detail",
	} {
		if !polarity(text) {
			t.Errorf("polarity(%q) = false, want true", text)
		}
	}
	for _, text := range []string{
		"include technical detail in the executive summary",
		"Name the affected endpoint.",
		"",
	} {
		if polarity(text) {
			t.Errorf("polarity(%q) = true, want false", text)
		}
	}
}

func TestJaccard(t *testing.T) {
	set := func(words ...string) map[string]bool {
		out := map[string]bool{}
		for _, w := range words {
			out[w] = true
		}
		return out
	}
	cases := []struct {
		name string
		a, b map[string]bool
		want float64
	}{
		{"identical", set("a", "b", "c"), set("a", "b", "c"), 1},
		{"disjoint", set("a"), set("b"), 0},
		{"both empty", set(), set(), 0},
		{"one empty", set(), set("a"), 0},
		{"fractional", set("a", "b", "c"), set("b", "c", "d"), 0.5},
	}
	for _, tc := range cases {
		if got := jaccard(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: jaccard = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestClassifyGroupSingleMember(t *testing.T) {
	classification, suggestion := classifyGroup([]ConsolidationMember{
		{RevisionID: 1, Content: "anything at all", LiveSources: 1},
	})
	if classification != consolidationDistinct || suggestion != "" {
		t.Fatalf("classify = %q/%q, want distinct/empty", classification, suggestion)
	}
}

func TestClassifyGroupConflict(t *testing.T) {
	classification, suggestion := classifyGroup([]ConsolidationMember{
		{RevisionID: 1, Content: "do not include technical detail in the executive summary", LiveSources: 1},
		{RevisionID: 2, Content: "include technical detail in the executive summary", LiveSources: 1},
	})
	if classification != consolidationConflict || suggestion != "" {
		t.Fatalf("classify = %q/%q, want conflict/empty", classification, suggestion)
	}
}

func TestClassifyGroupNearDuplicateTies(t *testing.T) {
	cases := []struct {
		name    string
		members []ConsolidationMember
		want    string
	}{
		{
			name: "most live sources wins over longer and lower id",
			members: []ConsolidationMember{
				{RevisionID: 7, Content: "keep the executive summary concise", LiveSources: 2},
				{RevisionID: 3, Content: "keep  the executive summary brief and concise", LiveSources: 1},
			},
			want: "keep the executive summary concise",
		},
		{
			name: "longest content breaks a source tie",
			members: []ConsolidationMember{
				{RevisionID: 9, Content: "keep the executive summary concise", LiveSources: 1},
				{RevisionID: 4, Content: "keep  the executive summary concise", LiveSources: 1},
			},
			want: "keep  the executive summary concise",
		},
		{
			name: "lowest revision id breaks a full tie",
			members: []ConsolidationMember{
				{RevisionID: 9, Content: "keep the executive summary brief", LiveSources: 1},
				{RevisionID: 4, Content: "keep the executive summary short", LiveSources: 1},
			},
			want: "keep the executive summary short",
		},
	}
	for _, tc := range cases {
		classification, suggestion := classifyGroup(tc.members)
		if classification != consolidationNearDuplicate {
			t.Errorf("%s: classification = %q, want near_duplicate", tc.name, classification)
		}
		if suggestion != tc.want {
			t.Errorf("%s: suggestion = %q, want %q", tc.name, suggestion, tc.want)
		}
	}
}

func TestClassifyGroupMidSimilarityIsDistinct(t *testing.T) {
	classification, suggestion := classifyGroup([]ConsolidationMember{
		{RevisionID: 1, Content: "keep the executive summary concise", LiveSources: 1},
		{RevisionID: 2, Content: "keep the executive summary with concrete examples", LiveSources: 1},
	})
	if classification != consolidationDistinct || suggestion != "" {
		t.Fatalf("classify = %q/%q, want distinct/empty", classification, suggestion)
	}
}

func TestClassifyGroupIgnoresMemberOrder(t *testing.T) {
	ordered := []ConsolidationMember{
		{RevisionID: 7, Content: "keep the executive summary concise", LiveSources: 1},
		{RevisionID: 3, Content: "keep the executive summary brief and concise", LiveSources: 1},
		{RevisionID: 5, Content: "keep the executive summary short and concise", LiveSources: 2},
	}
	orders := [][]ConsolidationMember{
		{ordered[0], ordered[1], ordered[2]},
		{ordered[2], ordered[1], ordered[0]},
		{ordered[1], ordered[2], ordered[0]},
	}
	for _, members := range orders {
		classification, suggestion := classifyGroup(members)
		if classification != consolidationNearDuplicate {
			t.Fatalf("classification = %q, want near_duplicate", classification)
		}
		if suggestion != "keep the executive summary short and concise" {
			t.Fatalf("suggestion = %q, want the most-supported content", suggestion)
		}
	}
}

func TestPreviewConsolidationRejectsNonPositiveAudience(t *testing.T) {
	store := &fakeStore{candidatesErr: errors.New("the store must not be asked")}
	for _, companyID := range []int64{0, -1} {
		got, err := New(store).PreviewConsolidation(companyID)
		if err != nil {
			t.Fatalf("company %d: error = %v, want nil", companyID, err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("company %d: groups = %#v, want an empty non-nil slice", companyID, got)
		}
	}
}

func TestPreviewConsolidationGroupsSortsAndFilters(t *testing.T) {
	store := &fakeStore{candidates: []*db.MemoryCandidate{
		consolidationCandidate(5, "clarity", "executive_summary", "en", "keep the summary concise", 1),
		consolidationCandidate(2, "accuracy", "findings", "en", "name the affected endpoint", 1),
		consolidationCandidate(3, "clarity", "executive_summary", "en", "cite the supporting evidence", 1),
		consolidationCandidate(9, "clarity", "executive_summary", "en", "unsupported guidance", 0),
		consolidationCandidate(1, "clarity", "executive_summary", "fr", "résumé concis", 1),
	}}

	got, err := New(store).PreviewConsolidation(42)
	if err != nil {
		t.Fatalf("PreviewConsolidation: %v", err)
	}
	wantSlots := [][3]string{
		{"accuracy", "findings", "en"},
		{"clarity", "executive_summary", "en"},
		{"clarity", "executive_summary", "fr"},
	}
	if len(got) != len(wantSlots) {
		t.Fatalf("groups = %d, want %d: %#v", len(got), len(wantSlots), got)
	}
	for i, want := range wantSlots {
		if got[i].Category != want[0] || got[i].Section != want[1] || got[i].Locale != want[2] {
			t.Fatalf("group %d slot = %s/%s/%s, want %s/%s/%s",
				i, got[i].Category, got[i].Section, got[i].Locale, want[0], want[1], want[2])
		}
	}
	enMembers := got[1].Members
	if len(enMembers) != 2 {
		t.Fatalf("clarity/en members = %d, want 2 (the unbacked revision is not support)", len(enMembers))
	}
	if enMembers[0].RevisionID != 3 || enMembers[1].RevisionID != 5 {
		t.Fatalf("member order = %d,%d, want ascending 3,5", enMembers[0].RevisionID, enMembers[1].RevisionID)
	}
	for _, group := range got {
		if group.SuggestedContent != "" {
			t.Fatalf("unrelated guidance suggested content %q", group.SuggestedContent)
		}
	}
	if len(store.saves) != 0 {
		t.Fatalf("preview saved %d candidates", len(store.saves))
	}
}

func TestPreviewConsolidationReturnsStoreError(t *testing.T) {
	want := errors.New("list failed")
	store := &fakeStore{candidatesErr: want}
	if _, err := New(store).PreviewConsolidation(7); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func equalSets(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}
