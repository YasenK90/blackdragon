package reportlearning

// Phase 4 Task 4 exit-gate proofs. Each test names and proves one exit-gate
// sentence from docs/report-retrieval-execution-plan.md against the real
// database and the real report renderer. None of them skips: an unavailable
// database is the shared openReportLearningDB guard, never a silent pass.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

// seededRevision is one revision written for one exit-gate test.
type seededRevision struct {
	revisionID int64
	itemID     int64
	label      string
	section    string
}

// seedExitGateRevision writes one revision and its live manual sources for the
// given audience. Every row carries this run's tag in a searchable text column
// (the content digest, the evidence references, the company name from
// newReportLearningTask). Cleanup runs children-first: sources, then the
// revision, then the item, so a shared-slot item never outlives its rows.
func seedExitGateRevision(t *testing.T, d *db.DB, company *int64, category, section, locale, label, content, status string, liveSources int) seededRevision {
	t.Helper()
	tag := pgTestTag("exitgate")
	res, err := d.SaveMemoryCandidate(db.MemoryCandidateInput{
		Category:      category,
		Section:       section,
		Locale:        locale,
		CompanyID:     company,
		Content:       content,
		ContentDigest: tag + "-" + label,
		Status:        status,
		CreatedBy:     "exitgate",
	})
	if err != nil {
		t.Fatalf("SaveMemoryCandidate(%s): %v", label, err)
	}
	for i := 0; i < liveSources; i++ {
		if _, err := d.Exec(`INSERT INTO report_memory_sources (revision_id, source_kind, evidence_ref)
			VALUES ($1, 'manual', $2)`, res.RevisionID, fmt.Sprintf("%s-%s-%d", tag, label, i)); err != nil {
			t.Fatalf("insert source %d for %s: %v", i, label, err)
		}
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM report_memory_sources WHERE revision_id=$1`, res.RevisionID); err != nil {
			t.Errorf("cleanup sources for %s: %v", label, err)
		}
		if _, err := d.Exec(`DELETE FROM report_memory_revisions WHERE id=$1`, res.RevisionID); err != nil {
			t.Errorf("cleanup revision %s: %v", label, err)
		}
		if _, err := d.Exec(`DELETE FROM report_memory_items WHERE id=$1`, res.ItemID); err != nil {
			t.Errorf("cleanup item %s: %v", label, err)
		}
	})
	return seededRevision{revisionID: res.RevisionID, itemID: res.ItemID, label: label, section: section}
}

// withdrawExitGateSources retracts every live source of one revision in place,
// leaving the revision status untouched: only the live-source predicate may
// exclude it.
func withdrawExitGateSources(t *testing.T, d *db.DB, revisionID int64) {
	t.Helper()
	if _, err := d.Exec(`UPDATE report_memory_sources
		SET withdrawn_at=now(), withdrawal_reason='retracted'
		WHERE revision_id=$1 AND withdrawn_at IS NULL`, revisionID); err != nil {
		t.Fatalf("withdraw sources of revision %d: %v", revisionID, err)
	}
}

// exitGateContent returns content of exactly n runes, for the size limits.
func exitGateContent(n int) string { return strings.Repeat("x", n) }

// exitGateGenInput is the same generation report/shadow_memory_test.go renders,
// so the byte comparison covers a real document, not a stub.
func exitGateGenInput(dir string) *report.GenInput {
	return &report.GenInput{
		CompanyName: "Acme Security",
		ClientName:  "Client",
		ProjectName: "Project",
		Locale:      "en-US",
		SkillDir:    dir,
		Findings: []report.FindingInput{
			{FindingID: 1, VulnClass: "xss", Severity: "high", Summary: "reflected xss", PoC: "GET /?q=<script>"},
		},
	}
}

// exitGateDoc renders one generation exactly as the bundle tests do.
func exitGateDoc(t *testing.T, in *report.GenInput) []byte {
	t.Helper()
	raw, err := json.MarshalIndent(report.BuildDoc(context.Background(), nil, in), "", "  ")
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	return raw
}

// sectionCounts counts a selection per section.
func sectionCounts(selected []SelectedRevision) map[string]int {
	out := make(map[string]int, len(selected))
	for _, sel := range selected {
		out[sel.Section]++
	}
	return out
}

// TestExitGateDeliverablesUnchanged proves the exit-gate sentence: "Deliverables
// are unchanged — TestExitGateDeliverablesUnchanged: a real-DB selection
// recorded on GenInput still renders the same bytes as no selection (golden
// comparison, both locales used by the fixtures)." The repository's report
// fixtures are en-US; no other locale is asserted.
func TestExitGateDeliverablesUnchanged(t *testing.T) {
	d := openReportLearningDB(t)
	task := newReportLearningTask(t, d, 1)
	company := task.companyIDs[0]

	findingsA := seedExitGateRevision(t, d, &company, db.FeedbackCategoryAccuracy,
		db.MemorySectionFindings, "en-US", "deliverable-findings-a", "fix the reflected input", db.MemoryStatusValidated, 2)
	findingsB := seedExitGateRevision(t, d, &company, db.FeedbackCategoryClarity,
		db.MemorySectionFindings, "en-US", "deliverable-findings-b", "name the exact endpoint", db.MemoryStatusValidated, 1)
	remediation := seedExitGateRevision(t, d, &company, db.FeedbackCategoryRemediation,
		db.MemorySectionRemediation, "en-US", "deliverable-remediation", "patch and retest the input handler", db.MemoryStatusValidated, 1)

	svc := New(d)
	sections := []string{db.MemorySectionFindings, db.MemorySectionRemediation}
	result, err := svc.Retrieve(company, "en-US", sections, DefaultRetrievalLimits())
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if want := []int64{findingsA.revisionID, findingsB.revisionID, remediation.revisionID}; !reflect.DeepEqual(result.IDs(), want) {
		t.Fatalf("selection = %v, want %v", result.IDs(), want)
	}

	dir := t.TempDir()
	if err := report.SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed skill files: %v", err)
	}

	baseline := exitGateGenInput(dir)
	report.ResolveGenInput(baseline)

	withSelection := exitGateGenInput(dir)
	// The caller records the selection before resolution; only CanonicalJSON
	// sorts, so the bundle keeps the selector's order.
	withSelection.SetBundleMemoryIDs(result.IDs())
	report.ResolveGenInput(withSelection)

	if len(baseline.Bundle.MemoryRevisionIDs) != 0 {
		t.Fatalf("baseline bundle recorded ids %v, want none", baseline.Bundle.MemoryRevisionIDs)
	}
	if got := withSelection.Bundle.MemoryRevisionIDs; !reflect.DeepEqual(got, result.IDs()) {
		t.Fatalf("recorded ids = %v, want %v", got, result.IDs())
	}

	baseDoc := exitGateDoc(t, baseline)
	selectedDoc := exitGateDoc(t, withSelection)
	if !bytes.Equal(baseDoc, selectedDoc) {
		t.Fatalf("recording a real selection changed the deliverable:\n--- baseline ---\n%s\n--- selected ---\n%s",
			baseDoc, selectedDoc)
	}
	if baseline.Bundle.Digest() == withSelection.Bundle.Digest() {
		t.Fatal("bundle digest ignores the recorded selection")
	}
}

// TestExitGateOnlyEligibleRevisionsSelected proves the exit-gate sentence:
// "Only eligible revisions appear in the approved selector —
// TestExitGateOnlyEligibleRevisionsSelected: seed candidate, quarantined,
// rejected, suspended, archived, withdrawn-source, other-company and
// NULL-audience rows next to validated ones; only the validated, live,
// in-scope rows come back."
func TestExitGateOnlyEligibleRevisionsSelected(t *testing.T) {
	d := openReportLearningDB(t)
	task := newReportLearningTask(t, d, 2)
	mine, other := task.companyIDs[0], task.companyIDs[1]

	// Ranking inside findings: live support descending, then content runes
	// ascending, then revision id ascending.
	live2 := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryAccuracy,
		db.MemorySectionFindings, "en-US", "eligible-live2", "eeeeee", db.MemoryStatusValidated, 2)
	live1Short := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryClarity,
		db.MemorySectionFindings, "en-US", "eligible-live1-short", "ee", db.MemoryStatusValidated, 1)
	live1Long := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryCompleteness,
		db.MemorySectionFindings, "en-US", "eligible-live1-long", "eeee", db.MemoryStatusValidated, 1)

	var noise []int64
	statuses := []string{
		db.MemoryStatusCandidate, db.MemoryStatusQuarantined, db.MemoryStatusRejected,
		db.MemoryStatusSuspended, db.MemoryStatusArchived,
	}
	for i, status := range statuses {
		// Five live sources each: if the eligibility bar leaked, these would
		// outrank every eligible row and break the exact-order assertion.
		row := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryEvidence,
			db.MemorySectionFindings, "en-US", fmt.Sprintf("noise-status-%d", i),
			"ineligible status "+status, status, 5)
		noise = append(noise, row.revisionID)
	}

	withdrawn := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryPresentation,
		db.MemorySectionFindings, "en-US", "noise-withdrawn", "retracted support", db.MemoryStatusValidated, 1)
	withdrawExitGateSources(t, d, withdrawn.revisionID)
	noise = append(noise, withdrawn.revisionID)

	otherCompany := seedExitGateRevision(t, d, &other, db.FeedbackCategoryAccuracy,
		db.MemorySectionFindings, "en-US", "noise-other-company", "another audience", db.MemoryStatusValidated, 5)
	noise = append(noise, otherCompany.revisionID)

	nullAudience := seedExitGateRevision(t, d, nil, db.FeedbackCategoryClarity,
		db.MemorySectionFindings, "en-US", "noise-null-audience", "no audience", db.MemoryStatusValidated, 5)
	noise = append(noise, nullAudience.revisionID)

	otherSection := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryCompliance,
		db.MemorySectionAppendix, "en-US", "noise-other-section", "another section", db.MemoryStatusValidated, 5)
	noise = append(noise, otherSection.revisionID)

	otherLocale := seedExitGateRevision(t, d, &mine, db.FeedbackCategorySensitive,
		db.MemorySectionFindings, "en", "noise-other-locale", "another locale", db.MemoryStatusValidated, 5)
	noise = append(noise, otherLocale.revisionID)

	svc := New(d)
	result, err := svc.Retrieve(mine, "en-US", []string{db.MemorySectionFindings}, DefaultRetrievalLimits())
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	want := []int64{live2.revisionID, live1Short.revisionID, live1Long.revisionID}
	if !reflect.DeepEqual(result.IDs(), want) {
		t.Fatalf("selection = %v, want exactly %v", result.IDs(), want)
	}
	if result.Considered != 3 || result.Dropped != 0 || result.Reason != "" {
		t.Fatalf("counts = considered %d, dropped %d, reason %q; want 3, 0, \"\"",
			result.Considered, result.Dropped, result.Reason)
	}
	for _, sel := range result.Selected {
		if sel.Category == "" || sel.Section != db.MemorySectionFindings || sel.Locale != "en-US" {
			t.Fatalf("selected a row outside the request: %+v", sel)
		}
		if sel.LiveSources < 1 {
			t.Fatalf("selected revision %d has no live source: %+v", sel.RevisionID, sel)
		}
	}

	selected := make(map[int64]bool, len(result.Selected))
	for _, id := range result.IDs() {
		selected[id] = true
	}
	for _, id := range noise {
		if selected[id] {
			t.Fatalf("ineligible revision %d was selected", id)
		}
	}
}

// TestExitGateScopeAndSizeLimits proves the exit-gate sentence: "Scope, size and
// fallback tests pass — TestExitGateScopeAndSizeLimits: non-positive company,
// empty locale, unknown section and no-memory audience return empty selections;
// per-section, total-rune and MaxItems caps hold on real rows; deleting the
// company makes the selection empty; a no-memory generation still renders the
// baseline."
func TestExitGateScopeAndSizeLimits(t *testing.T) {
	d := openReportLearningDB(t)
	svc := New(d)

	t.Run("scope refuses", func(t *testing.T) {
		owned := newReportLearningTask(t, d, 1)
		company := owned.companyIDs[0]
		lonely := newReportLearningTask(t, d, 0)
		findings := []string{db.MemorySectionFindings}

		cases := []struct {
			name     string
			company  int64
			locale   string
			sections []string
			reason   string
		}{
			{"zero company", 0, "en-US", findings, "no_audience"},
			{"negative company", -1, "en-US", findings, "no_audience"},
			{"empty locale", company, "", findings, "no_locale"},
			{"unknown section", company, "en-US", []string{"not_a_report_section"}, "no_sections"},
			{"empty sections", company, "en-US", nil, "no_sections"},
		}
		for _, tc := range cases {
			got, err := svc.Retrieve(tc.company, tc.locale, tc.sections, DefaultRetrievalLimits())
			if err != nil {
				t.Fatalf("%s: Retrieve: %v", tc.name, err)
			}
			if len(got.Selected) != 0 || got.Considered != 0 || got.Dropped != 0 || got.Reason != tc.reason {
				t.Fatalf("%s: result = %+v, want an empty selection with reason %q", tc.name, got, tc.reason)
			}
		}

		// The audience exists and is in scope, but no approved memory does.
		noMemory, err := svc.Retrieve(company, "en-US", findings, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("no-memory Retrieve: %v", err)
		}
		if len(noMemory.Selected) != 0 || noMemory.Considered != 0 || noMemory.Dropped != 0 || noMemory.Reason != "" {
			t.Fatalf("no-memory audience = %+v, want a successful empty selection", noMemory)
		}

		ambiguous, err := svc.ShadowSelect(lonely.taskID, "en-US", findings, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("ShadowSelect: %v", err)
		}
		if len(ambiguous.Selected) != 0 || ambiguous.Reason != "ambiguous_audience" {
			t.Fatalf("company-less task = %+v, want an empty ambiguous_audience selection", ambiguous)
		}
	})

	t.Run("default caps", func(t *testing.T) {
		limits := DefaultRetrievalLimits()
		if want := (RetrievalLimits{PerSection: 3, TotalRunes: 1200, MaxItems: 12}); limits != want {
			t.Fatalf("DefaultRetrievalLimits() = %+v, want the shipped contract %+v", limits, want)
		}

		task := newReportLearningTask(t, d, 1)
		company := task.companyIDs[0]
		for i := 0; i < 5; i++ {
			seedExitGateRevision(t, d, &company, db.FeedbackCategoryAccuracy,
				db.MemorySectionFindings, "en-US", fmt.Sprintf("cap-findings-%d", i), exitGateContent(100), db.MemoryStatusValidated, 1)
		}
		for i := 0; i < 5; i++ {
			seedExitGateRevision(t, d, &company, db.FeedbackCategoryClarity,
				db.MemorySectionMethodology, "en-US", fmt.Sprintf("cap-methodology-%d", i), exitGateContent(100), db.MemoryStatusValidated, 1)
		}

		got, err := svc.Retrieve(company, "en-US",
			[]string{db.MemorySectionFindings, db.MemorySectionMethodology}, limits)
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		counts := sectionCounts(got.Selected)
		if counts[db.MemorySectionFindings] != 3 || counts[db.MemorySectionMethodology] != 3 {
			t.Fatalf("per-section counts = %v, want 3 per section", counts)
		}
		if len(got.Selected) != 6 {
			t.Fatalf("selected %d rows, want 6", len(got.Selected))
		}
		if got.Considered != 10 || got.Dropped != 4 {
			t.Fatalf("considered/dropped = %d/%d, want 10/4", got.Considered, got.Dropped)
		}
		runes := 0
		for _, sel := range got.Selected {
			runes += len([]rune(sel.Content))
		}
		if runes > limits.TotalRunes {
			t.Fatalf("selected %d content runes, over the %d cap", runes, limits.TotalRunes)
		}
	})

	t.Run("per-section cap", func(t *testing.T) {
		limits := DefaultRetrievalLimits()
		limits.PerSection = 1

		task := newReportLearningTask(t, d, 1)
		company := task.companyIDs[0]
		for i := 0; i < 3; i++ {
			seedExitGateRevision(t, d, &company, db.FeedbackCategoryAccuracy,
				db.MemorySectionFindings, "en-US", fmt.Sprintf("cap-per-section-%d", i), exitGateContent(10), db.MemoryStatusValidated, 1)
		}

		got, err := svc.Retrieve(company, "en-US", []string{db.MemorySectionFindings}, limits)
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		if len(got.Selected) != 1 || got.Considered != 3 || got.Dropped != 2 {
			t.Fatalf("selection = %d rows (considered %d, dropped %d), want 1/3/2",
				len(got.Selected), got.Considered, got.Dropped)
		}
	})

	t.Run("total-rune cap", func(t *testing.T) {
		limits := DefaultRetrievalLimits()
		limits.TotalRunes = 250

		task := newReportLearningTask(t, d, 1)
		company := task.companyIDs[0]
		for i := 0; i < 4; i++ {
			seedExitGateRevision(t, d, &company, db.FeedbackCategoryClarity,
				db.MemorySectionFindings, "en-US", fmt.Sprintf("cap-runes-%d", i), exitGateContent(100), db.MemoryStatusValidated, 1)
		}

		got, err := svc.Retrieve(company, "en-US", []string{db.MemorySectionFindings}, limits)
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		runes := 0
		for _, sel := range got.Selected {
			runes += len([]rune(sel.Content))
		}
		if len(got.Selected) != 2 || runes != 200 || got.Dropped != 2 {
			t.Fatalf("selection = %d rows / %d runes (dropped %d), want 2/200/2",
				len(got.Selected), runes, got.Dropped)
		}
	})

	t.Run("max items cap", func(t *testing.T) {
		limits := DefaultRetrievalLimits()
		limits.MaxItems = 2

		task := newReportLearningTask(t, d, 1)
		company := task.companyIDs[0]
		sections := []string{
			db.MemorySectionFindings, db.MemorySectionMethodology,
			db.MemorySectionCompliance, db.MemorySectionAppendix,
		}
		for si, section := range sections {
			for i := 0; i < 3; i++ {
				seedExitGateRevision(t, d, &company, db.FeedbackCategoryAccuracy,
					section, "en-US", fmt.Sprintf("cap-max-%d-%d", si, i), exitGateContent(10), db.MemoryStatusValidated, 1)
			}
		}

		got, err := svc.Retrieve(company, "en-US", sections, limits)
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		if len(got.Selected) != 2 || got.Considered != 12 || got.Dropped != 10 {
			t.Fatalf("selection = %d rows (considered %d, dropped %d), want 2/12/10",
				len(got.Selected), got.Considered, got.Dropped)
		}
	})

	t.Run("deleting the company empties the selection", func(t *testing.T) {
		task := newReportLearningTask(t, d, 1)
		company := task.companyIDs[0]
		seedExitGateRevision(t, d, &company, db.FeedbackCategoryAccuracy,
			db.MemorySectionFindings, "en-US", "cascade-a", "cascade me", db.MemoryStatusValidated, 1)
		seedExitGateRevision(t, d, &company, db.FeedbackCategoryClarity,
			db.MemorySectionFindings, "en-US", "cascade-b", "cascade me too", db.MemoryStatusValidated, 1)

		before, err := svc.Retrieve(company, "en-US", []string{db.MemorySectionFindings}, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("Retrieve before delete: %v", err)
		}
		if len(before.Selected) != 2 {
			t.Fatalf("selection before delete = %v, want 2 rows", before.IDs())
		}

		if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, company); err != nil {
			t.Fatalf("delete company: %v", err)
		}

		after, err := svc.Retrieve(company, "en-US", []string{db.MemorySectionFindings}, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("Retrieve after delete: %v", err)
		}
		if len(after.Selected) != 0 || after.Considered != 0 || after.Reason != "" {
			t.Fatalf("selection after delete = %+v, want empty", after)
		}
	})

	t.Run("no-memory generation renders the baseline", func(t *testing.T) {
		task := newReportLearningTask(t, d, 1)
		company := task.companyIDs[0]

		result, err := svc.Retrieve(company, "en-US", []string{db.MemorySectionFindings}, DefaultRetrievalLimits())
		if err != nil {
			t.Fatalf("Retrieve: %v", err)
		}
		if len(result.Selected) != 0 {
			t.Fatalf("no-memory audience selected %v", result.IDs())
		}

		dir := t.TempDir()
		if err := report.SeedSkillFiles(dir); err != nil {
			t.Fatalf("seed skill files: %v", err)
		}
		baseline := exitGateGenInput(dir)
		report.ResolveGenInput(baseline)

		noMemory := exitGateGenInput(dir)
		noMemory.SetBundleMemoryIDs(result.IDs())
		report.ResolveGenInput(noMemory)

		if !bytes.Equal(exitGateDoc(t, baseline), exitGateDoc(t, noMemory)) {
			t.Fatal("a no-memory generation no longer renders the baseline bytes")
		}
	})
}

// TestRetrievalQualityOnControlledRecords proves the exit-gate sentence:
// "Retrieval quality with controlled approved test records —
// TestRetrievalQualityOnControlledRecords: a fixed corpus of validated records
// across sections plus ineligible noise yields exactly the expected revision
// ids, in the expected order, with the expected per-section counts
// (precision/recall asserted as a table, not a prose claim)."
func TestRetrievalQualityOnControlledRecords(t *testing.T) {
	d := openReportLearningDB(t)
	task := newReportLearningTask(t, d, 2)
	mine, other := task.companyIDs[0], task.companyIDs[1]

	// Findings: live support descending, then shorter content, then lower id.
	// PerSection 3 keeps the first three; the one-live four-rune row drops.
	fLive1Short := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryAccuracy,
		db.MemorySectionFindings, "en-US", "f-live1-short", "aaaa", db.MemoryStatusValidated, 1)
	fLive2Short := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryClarity,
		db.MemorySectionFindings, "en-US", "f-live2-short", "bb", db.MemoryStatusValidated, 2)
	fLive2Long := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryCompleteness,
		db.MemorySectionFindings, "en-US", "f-live2-long", "dddddddd", db.MemoryStatusValidated, 2)
	fLive3Medium := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryEvidence,
		db.MemorySectionFindings, "en-US", "f-live3-medium", "ccc", db.MemoryStatusValidated, 3)

	// Remediation: the two-live row leads; the three one-live rows tie on runes
	// and resolve by revision id, so the fourth drops.
	rSolo := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryAccuracy,
		db.MemorySectionRemediation, "en-US", "r-solo", exitGateContent(30), db.MemoryStatusValidated, 2)
	rTieA := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryClarity,
		db.MemorySectionRemediation, "en-US", "r-tie-a", "raaaaaa", db.MemoryStatusValidated, 1)
	rTieB := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryCompleteness,
		db.MemorySectionRemediation, "en-US", "r-tie-b", "rbbbbbb", db.MemoryStatusValidated, 1)
	rExtra := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryEvidence,
		db.MemorySectionRemediation, "en-US", "r-extra", "rcccccc", db.MemoryStatusValidated, 1)

	// Appendix: the only row, so it always comes back.
	aOnly := seedExitGateRevision(t, d, &mine, db.FeedbackCategoryAccuracy,
		db.MemorySectionAppendix, "en-US", "a-only", "aonly", db.MemoryStatusValidated, 1)

	// Ineligible noise: higher live support than every eligible row, so a leak
	// would both change the ids and break the order.
	var noise []int64
	noiseRow := func(company *int64, category, section, locale, label, status string) {
		row := seedExitGateRevision(t, d, company, category, section, locale, label, "noise "+label, status, 5)
		noise = append(noise, row.revisionID)
	}
	noiseRow(&mine, db.FeedbackCategorySensitive, db.MemorySectionFindings, "en-US", "n-candidate", db.MemoryStatusCandidate)
	noiseRow(&mine, db.FeedbackCategorySensitive, db.MemorySectionFindings, "en-US", "n-archived", db.MemoryStatusArchived)
	noiseRow(&other, db.FeedbackCategorySensitive, db.MemorySectionFindings, "en-US", "n-other-company", db.MemoryStatusValidated)
	noiseRow(nil, db.FeedbackCategorySensitive, db.MemorySectionFindings, "en-US", "n-null-audience", db.MemoryStatusValidated)
	noiseRow(&mine, db.FeedbackCategorySensitive, db.MemorySectionFindings, "en", "n-other-locale", db.MemoryStatusValidated)
	withdrawn := seedExitGateRevision(t, d, &mine, db.FeedbackCategorySensitive,
		db.MemorySectionFindings, "en-US", "n-withdrawn", "retracted", db.MemoryStatusValidated, 1)
	withdrawExitGateSources(t, d, withdrawn.revisionID)
	noise = append(noise, withdrawn.revisionID)

	seeded := []seededRevision{
		fLive1Short, fLive2Short, fLive2Long, fLive3Medium,
		rSolo, rTieA, rTieB, rExtra, aOnly,
	}
	labels := make(map[int64]string, len(seeded))
	for _, s := range seeded {
		labels[s.revisionID] = s.label
	}

	sections := []string{db.MemorySectionFindings, db.MemorySectionRemediation, db.MemorySectionAppendix}
	got, err := New(d).Retrieve(mine, "en-US", sections, DefaultRetrievalLimits())
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if got.Considered != 9 || got.Dropped != 2 || got.Reason != "" {
		t.Fatalf("counts = considered %d, dropped %d, reason %q; want 9, 2, \"\"",
			got.Considered, got.Dropped, got.Reason)
	}

	perSection := make(map[string][]string, len(sections))
	gotOrder := make([]string, 0, len(got.Selected))
	for _, sel := range got.Selected {
		label, ok := labels[sel.RevisionID]
		if !ok {
			t.Fatalf("selected an unseeded revision %d", sel.RevisionID)
		}
		perSection[sel.Section] = append(perSection[sel.Section], label)
		gotOrder = append(gotOrder, label)
	}

	cases := []struct {
		section string
		want    []string
	}{
		{db.MemorySectionFindings, []string{"f-live3-medium", "f-live2-short", "f-live2-long"}},
		{db.MemorySectionRemediation, []string{"r-solo", "r-tie-a", "r-tie-b"}},
		{db.MemorySectionAppendix, []string{"a-only"}},
	}
	var wantOrder []string
	for _, tc := range cases {
		if !reflect.DeepEqual(perSection[tc.section], tc.want) {
			t.Fatalf("%s selection = %v, want %v", tc.section, perSection[tc.section], tc.want)
		}
		wantOrder = append(wantOrder, tc.want...)
	}
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("selection order = %v, want %v", gotOrder, wantOrder)
	}

	selected := make(map[int64]bool, len(got.Selected))
	for _, id := range got.IDs() {
		selected[id] = true
	}
	for _, id := range noise {
		if selected[id] {
			t.Fatalf("ineligible revision %d was selected", id)
		}
	}
	// The two rows the per-section cap drops are exactly the tail of each list.
	for _, dropped := range []seededRevision{fLive1Short, rExtra} {
		if selected[dropped.revisionID] {
			t.Fatalf("cap kept %s, want it dropped", dropped.label)
		}
	}
}

// parsedGoFile is one parsed report source with the file set its positions
// belong to.
type parsedGoFile struct {
	rel  string
	fset *token.FileSet
	file *ast.File
}

// walkNonTestGo lists the non-test .go files under dir, skipping testdata.
func walkNonTestGo(t *testing.T, root, dir string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return paths
}

// fieldNamed reports whether a field declaration declares name.
func fieldNamed(f *ast.Field, name string) bool {
	for _, n := range f.Names {
		if n.Name == name {
			return true
		}
	}
	return false
}

// namesMemoryIDs reports whether an expression names the bundle's memory ids.
func namesMemoryIDs(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == "MemoryRevisionIDs"
	case *ast.SelectorExpr:
		return x.Sel.Name == "MemoryRevisionIDs"
	case *ast.StarExpr:
		return namesMemoryIDs(x.X)
	}
	return false
}

// isInt64SliceType reports whether expr is the type []int64.
func isInt64SliceType(expr ast.Expr) bool {
	arr, ok := expr.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	elt, ok := arr.Elt.(*ast.Ident)
	return ok && elt.Name == "int64"
}

// isInt64SliceValue reports whether expr yields a []int64 (a conversion such as
// []int64(nil) or a composite literal such as []int64{1}).
func isInt64SliceValue(expr ast.Expr) bool {
	switch x := expr.(type) {
	case *ast.CallExpr:
		return isInt64SliceType(x.Fun)
	case *ast.CompositeLit:
		return isInt64SliceType(x.Type)
	}
	return false
}

// isInt64Append reports whether expr is append([]int64(...), ...) — the only
// append form that can grow the memory id list.
func isInt64Append(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	fun, ok := call.Fun.(*ast.Ident)
	if !ok || fun.Name != "append" {
		return false
	}
	return isInt64SliceValue(call.Args[0])
}

// exprText renders an expression for a failure message.
func exprText(pf *parsedGoFile, expr ast.Expr) string {
	var b strings.Builder
	if err := printer.Fprint(&b, pf.fset, expr); err != nil {
		return fmt.Sprintf("<unprintable: %v>", err)
	}
	return b.String()
}

// TestExitGateOperationalAgentsCannotReachMemory proves the exit-gate sentence:
// "Operational agents cannot access reporting memory —
// TestExitGateOperationalAgentsCannotReachMemory (in package `reportlearning`):
// parse the non-test files of agent/, tools/ and report/ with go/parser and
// assert none imports internal/reportlearning; assert report/ carries memory
// only as []int64. No new dependency."
func TestExitGateOperationalAgentsCannotReachMemory(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	for _, required := range []string{"agent", "report"} {
		st, err := os.Stat(filepath.Join(root, required))
		if err != nil || !st.IsDir() {
			t.Fatalf("repository root %s has no %s/ directory: %v", root, required, err)
		}
	}

	parsed := 0
	for _, dir := range []string{"agent", "tools", "report"} {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); errors.Is(err, fs.ErrNotExist) {
			// This repository has no top-level tools/ package.
			continue
		}
		for _, path := range walkNonTestGo(t, root, dir) {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatalf("relative path for %s: %v", path, err)
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", rel, err)
			}
			parsed++
			for _, imp := range f.Imports {
				p := strings.Trim(imp.Path.Value, `"`)
				if p == "internal/reportlearning" || strings.HasSuffix(p, "/internal/reportlearning") {
					t.Fatalf("%s imports %s", rel, imp.Path.Value)
				}
			}
		}
	}
	if parsed == 0 {
		t.Fatal("parsed no operational .go files; the boundary check proved nothing")
	}

	// The renderer is the other half of the boundary: it may carry the selected
	// ids as data, never as a dependency on the memory store.
	var reportFiles []*parsedGoFile
	for _, path := range walkNonTestGo(t, root, "report") {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatalf("relative path for %s: %v", path, err)
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		reportFiles = append(reportFiles, &parsedGoFile{rel: rel, fset: fset, file: f})
	}
	if len(reportFiles) == 0 {
		t.Fatal("parsed no report/ .go files; the renderer check proved nothing")
	}

	for _, pf := range reportFiles {
		allowedTags := make(map[token.Pos]struct{})
		ast.Inspect(pf.file, func(n ast.Node) bool {
			field, ok := n.(*ast.Field)
			if !ok {
				return true
			}
			named := fieldNamed(field, "MemoryRevisionIDs")
			tagged := field.Tag != nil && strings.Contains(field.Tag.Value, "memory_revision_ids")
			if !named && !tagged {
				return true
			}
			if !isInt64SliceType(field.Type) {
				t.Fatalf("%s: memory ids must be typed []int64, found %s",
					pf.fset.Position(field.Pos()), exprText(pf, field.Type))
			}
			if tagged {
				allowedTags[field.Tag.Pos()] = struct{}{}
			}
			return true
		})

		checkProducer := func(pos token.Pos, expr ast.Expr) {
			if isInt64Append(expr) || isInt64SliceValue(expr) {
				return
			}
			t.Fatalf("%s: MemoryRevisionIDs must be built from an int64 append or a []int64 value, found %s",
				pf.fset.Position(pos), exprText(pf, expr))
		}

		ast.Inspect(pf.file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				switch {
				case len(x.Lhs) == len(x.Rhs):
					for i, lhs := range x.Lhs {
						if namesMemoryIDs(lhs) {
							checkProducer(x.Pos(), x.Rhs[i])
						}
					}
				case len(x.Rhs) == 1:
					for _, lhs := range x.Lhs {
						if namesMemoryIDs(lhs) {
							checkProducer(x.Pos(), x.Rhs[0])
						}
					}
				}
			case *ast.ValueSpec:
				for i, name := range x.Names {
					if name.Name != "MemoryRevisionIDs" {
						continue
					}
					if x.Type != nil && !isInt64SliceType(x.Type) {
						t.Fatalf("%s: memory ids must be typed []int64, found %s",
							pf.fset.Position(name.Pos()), exprText(pf, x.Type))
					}
					if len(x.Values) == len(x.Names) {
						checkProducer(name.Pos(), x.Values[i])
					}
				}
			case *ast.KeyValueExpr:
				if namesMemoryIDs(x.Key) {
					checkProducer(x.Key.Pos(), x.Value)
				}
			case *ast.CompositeLit:
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "MemoryRevisionIDs" {
					t.Fatalf("%s: MemoryRevisionIDs is not a type", pf.fset.Position(id.Pos()))
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING || !strings.Contains(x.Value, "memory_revision_ids") {
					return true
				}
				if _, ok := allowedTags[x.Pos()]; !ok {
					t.Fatalf("%s: memory_revision_ids may only be the json tag of a []int64 field",
						pf.fset.Position(x.Pos()))
				}
			}
			return true
		})
	}
}
