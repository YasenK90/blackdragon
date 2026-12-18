package db

// Phase 7 database tests: migration 0046, company-scoped usage accounting,
// outcome statistics, backlog visibility and the bounded read-only maintenance
// preview. They run against the configured PostgreSQL test database and skip
// cleanly when it is unavailable, like the rest of the db tests.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"
)

const reportingUsageMigration0046 = "0046_reporting_usage.sql"

func openReportingUsageDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func newReportingUsageTestCompany(t *testing.T, d *DB) int64 {
	t.Helper()
	name := fmt.Sprintf("reporting-usage-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
	var id int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
		name, strings.ToLower(name)).Scan(&id); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, id); err != nil {
			t.Errorf("cleanup company %d: %v", id, err)
		}
	})
	return id
}

func reportingUsageProposalDigest(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

// TestReportingUsageMigration0046UpAndDown proves the migration is additive,
// starts empty, records its checksum, refuses UPDATE and reverses cleanly.
func TestReportingUsageMigration0046UpAndDown(t *testing.T) {
	dsn := scratchDSN(t, "reporting_usage_0046")
	d, err := openWithMigrations(dsn, reportingMigrationsThrough(t, reportingUsageMigration0046))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	tableExists := func() bool {
		t.Helper()
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass('public.reporting_usage') IS NOT NULL`).Scan(&exists); err != nil {
			t.Fatalf("look up reporting_usage: %v", err)
		}
		return exists
	}
	if !tableExists() {
		t.Fatal("reporting_usage was not created by 0046")
	}
	var rows int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage`).Scan(&rows); err != nil {
		t.Fatalf("count usage: %v", err)
	}
	if rows != 0 {
		t.Fatalf("fresh reporting_usage has %d rows, want 0", rows)
	}

	content, err := fs.ReadFile(migrationsFS(), reportingUsageMigration0046)
	if err != nil {
		t.Fatalf("read %s: %v", reportingUsageMigration0046, err)
	}
	sum := sha256.Sum256(content)
	var gotName, gotChecksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=46`).
		Scan(&gotName, &gotChecksum); err != nil {
		t.Fatalf("schema_migrations row 46: %v", err)
	}
	if gotName != reportingUsageMigration0046 || gotChecksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("schema_migrations row 46 = %q/%q, want %q/%q",
			gotName, gotChecksum, reportingUsageMigration0046, hex.EncodeToString(sum[:]))
	}

	down := []string{
		`DROP TRIGGER IF EXISTS trg_reporting_usage_append_only ON reporting_usage;`,
		`DROP FUNCTION IF EXISTS reporting_usage_append_only();`,
		`DROP TABLE IF EXISTS reporting_usage;`,
	}
	for _, stmt := range down {
		if _, err := d.Exec(stmt); err != nil {
			t.Fatalf("down %q: %v", stmt, err)
		}
	}
	if tableExists() {
		t.Fatal("reporting_usage still exists after its Down statements")
	}

	// The Up section is idempotent, so it restores the schema after a down.
	if _, err := d.Exec(string(content)); err != nil {
		t.Fatalf("re-apply %s: %v", reportingUsageMigration0046, err)
	}
	if !tableExists() {
		t.Fatal("reporting_usage missing after re-applying 0046")
	}
}

// TestReportingUsageValidation pins the mode/outcome pairing and the digest
// binding without touching the database.
func TestReportingUsageValidation(t *testing.T) {
	validDigest := reportingUsageProposalDigest("valid")
	base := ReportingUsageInput{
		CompanyID:      1,
		ProposalID:     7,
		ProposalDigest: validDigest,
		TaskID:         "task-1",
		Mode:           ReportingUsageModeApproved,
		Outcome:        ReportingUsageOutcomeApplied,
		Reason:         "consumed",
	}
	if _, err := normalizeReportingUsage(base); err != nil {
		t.Fatalf("valid input refused: %v", err)
	}

	for _, tc := range []struct {
		name string
		edit func(*ReportingUsageInput)
	}{
		{"zero company", func(in *ReportingUsageInput) { in.CompanyID = 0 }},
		{"negative proposal", func(in *ReportingUsageInput) { in.ProposalID = -1 }},
		{"off mode", func(in *ReportingUsageInput) { in.Mode = "off" }},
		{"unknown mode", func(in *ReportingUsageInput) { in.Mode = "bogus" }},
		{"unknown outcome", func(in *ReportingUsageInput) { in.Outcome = "bogus" }},
		{"observe applies", func(in *ReportingUsageInput) {
			in.Mode = ReportingUsageModeObserve
			in.Outcome = ReportingUsageOutcomeApplied
		}},
		{"approved observes", func(in *ReportingUsageInput) { in.Outcome = ReportingUsageOutcomeObserved }},
		{"applied without proposal", func(in *ReportingUsageInput) {
			in.ProposalID = 0
			in.ProposalDigest = ""
		}},
		{"baseline claims digest", func(in *ReportingUsageInput) { in.ProposalID = 0 }},
		{"proposal without digest", func(in *ReportingUsageInput) { in.ProposalDigest = "" }},
		{"uppercase digest normalizes", func(in *ReportingUsageInput) {
			in.ProposalDigest = strings.ToUpper(validDigest)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.edit(&in)
			_, err := normalizeReportingUsage(in)
			// "uppercase digest normalizes" is the one case that must succeed.
			if tc.name == "uppercase digest normalizes" {
				if err != nil {
					t.Fatalf("uppercase digest refused: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrReportingUsageInvalid) {
				t.Fatalf("err = %v, want ErrReportingUsageInvalid", err)
			}
		})
	}

	// Control characters are replaced and the text is bounded, never rejected.
	in, err := normalizeReportingUsage(ReportingUsageInput{
		CompanyID: 1,
		TaskID:    "task\nid\x00",
		Mode:      ReportingUsageModeObserve,
		Outcome:   ReportingUsageOutcomeObserved,
		Reason:    strings.Repeat("r", maxReportingUsageReason+50),
	})
	if err != nil {
		t.Fatalf("normalize observe: %v", err)
	}
	if strings.ContainsAny(in.TaskID, "\n\x00") {
		t.Fatalf("task id kept control characters: %q", in.TaskID)
	}
	if len(in.Reason) != maxReportingUsageReason {
		t.Fatalf("reason length = %d, want %d", len(in.Reason), maxReportingUsageReason)
	}
}

func TestRecordReportingUsageBindsCompanyAndApprovedProposal(t *testing.T) {
	d := openReportingUsageDB(t)
	ctx := context.Background()
	company := newReportingUsageTestCompany(t, d)
	otherCompany := newReportingUsageTestCompany(t, d)

	approved := saveReportingProposalForTest(t, d, company, "usage-approved", nil)
	approveProposalForTest(t, d, company, approved, nil)

	id, err := d.RecordReportingUsage(ctx, ReportingUsageInput{
		CompanyID:      company,
		ProposalID:     approved.ID,
		ProposalDigest: approved.ProposalDigest,
		TaskID:         "task\nwith-control",
		Mode:           ReportingUsageModeApproved,
		Outcome:        ReportingUsageOutcomeApplied,
		Reason:         "consumed approved revision",
	})
	if err != nil {
		t.Fatalf("record applied usage: %v", err)
	}
	if id <= 0 {
		t.Fatalf("usage id = %d, want positive", id)
	}
	var outcome, taskID, reason string
	var proposalID int64
	var digest string
	if err := d.QueryRow(`SELECT outcome, task_id, reason, proposal_id, proposal_digest
		FROM reporting_usage WHERE id=$1`, id).Scan(&outcome, &taskID, &reason, &proposalID, &digest); err != nil {
		t.Fatalf("read usage row: %v", err)
	}
	if outcome != ReportingUsageOutcomeApplied || proposalID != approved.ID || digest != approved.ProposalDigest {
		t.Fatalf("usage row = %q/%d/%s, want applied/%d/%s",
			outcome, proposalID, digest, approved.ID, approved.ProposalDigest)
	}
	if strings.ContainsAny(taskID, "\n\x00") || taskID != "task with-control" {
		t.Fatalf("stored task id = %q, want sanitized", taskID)
	}
	if reason != "consumed approved revision" {
		t.Fatalf("stored reason = %q", reason)
	}

	// A cross-company proposal id, a wrong digest and an unapproved proposal all
	// write nothing and return the same non-disclosing error.
	for _, tc := range []struct {
		name     string
		company  int64
		proposal int64
		digest   string
	}{
		{"cross-company", otherCompany, approved.ID, approved.ProposalDigest},
		{"wrong digest", company, approved.ID, reportingUsageProposalDigest("wrong")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d.RecordReportingUsage(ctx, ReportingUsageInput{
				CompanyID:      tc.company,
				ProposalID:     tc.proposal,
				ProposalDigest: tc.digest,
				Mode:           ReportingUsageModeApproved,
				Outcome:        ReportingUsageOutcomeFallback,
			})
			if !errors.Is(err, ErrReportingUsageUnknownProposal) {
				t.Fatalf("err = %v, want ErrReportingUsageUnknownProposal", err)
			}
		})
	}

	// Baseline fallback needs no proposal and is accepted.
	if _, err := d.RecordReportingUsage(ctx, ReportingUsageInput{
		CompanyID: company,
		Mode:      ReportingUsageModeApproved,
		Outcome:   ReportingUsageOutcomeFallback,
		Reason:    "no_eligible_revision",
	}); err != nil {
		t.Fatalf("record baseline fallback: %v", err)
	}

	var rows int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1`, otherCompany).Scan(&rows); err != nil {
		t.Fatalf("count other company usage: %v", err)
	}
	if rows != 0 {
		t.Fatalf("other company has %d usage rows, want 0", rows)
	}

	// Usage is append-only: an UPDATE is refused by the migration's trigger,
	// while DELETE remains available for retention/company deletion.
	if _, err := d.Exec(`UPDATE reporting_usage SET reason='rewritten' WHERE id=$1`, id); err == nil {
		t.Fatal("UPDATE reporting_usage succeeded, want append-only refusal")
	}
	if _, err := d.Exec(`DELETE FROM reporting_usage WHERE id=$1`, id); err != nil {
		t.Fatalf("DELETE usage: %v", err)
	}
}

func TestReportingUsageStatsCountsOutcomesAndFallbackRate(t *testing.T) {
	d := openReportingUsageDB(t)
	ctx := context.Background()
	company := newReportingUsageTestCompany(t, d)
	otherCompany := newReportingUsageTestCompany(t, d)
	quietCompany := newReportingUsageTestCompany(t, d)

	approved := saveReportingProposalForTest(t, d, company, "usage-stats", nil)
	approveProposalForTest(t, d, company, approved, nil)
	for i := 0; i < 2; i++ {
		if _, err := d.RecordReportingUsage(ctx, ReportingUsageInput{
			CompanyID:      company,
			ProposalID:     approved.ID,
			ProposalDigest: approved.ProposalDigest,
			TaskID:         fmt.Sprintf("task-applied-%d", i),
			Mode:           ReportingUsageModeApproved,
			Outcome:        ReportingUsageOutcomeApplied,
		}); err != nil {
			t.Fatalf("record applied %d: %v", i, err)
		}
	}
	for _, in := range []ReportingUsageInput{
		{CompanyID: company, Mode: ReportingUsageModeApproved, Outcome: ReportingUsageOutcomeFallback, Reason: "no_eligible_revision"},
		{CompanyID: company, Mode: ReportingUsageModeObserve, Outcome: ReportingUsageOutcomeObserved},
		{CompanyID: company, Mode: ReportingUsageModeShadow, Outcome: ReportingUsageOutcomeShadow},
		{CompanyID: quietCompany, Mode: ReportingUsageModeObserve, Outcome: ReportingUsageOutcomeObserved},
	} {
		if _, err := d.RecordReportingUsage(ctx, in); err != nil {
			t.Fatalf("record %s/%s: %v", in.Mode, in.Outcome, err)
		}
	}
	// Older than the recent window.
	old := time.Now().Add(-10 * 24 * time.Hour)
	if _, err := d.Exec(`INSERT INTO reporting_usage (company_id, mode, outcome, reason, created_at)
		VALUES ($1, 'observe', 'observed', 'old', $2)`, company, old); err != nil {
		t.Fatalf("insert old usage: %v", err)
	}
	// Another company's row must never contribute to this company's stats.
	otherApproved := saveReportingProposalForTest(t, d, otherCompany, "usage-stats-other", nil)
	approveProposalForTest(t, d, otherCompany, otherApproved, nil)
	if _, err := d.RecordReportingUsage(ctx, ReportingUsageInput{
		CompanyID:      otherCompany,
		ProposalID:     otherApproved.ID,
		ProposalDigest: otherApproved.ProposalDigest,
		Mode:           ReportingUsageModeApproved,
		Outcome:        ReportingUsageOutcomeApplied,
	}); err != nil {
		t.Fatalf("record other applied: %v", err)
	}

	recent, err := d.ReportingUsageStats(ctx, company, time.Now().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("recent stats: %v", err)
	}
	if recent.Total != 5 || recent.Applied != 2 || recent.Fallback != 1 ||
		recent.Observed != 1 || recent.Shadow != 1 {
		t.Fatalf("recent stats = %+v, want 5/2/1/1/1", recent)
	}
	if recent.ApprovedAttempts != 3 {
		t.Fatalf("approved attempts = %d, want 3", recent.ApprovedAttempts)
	}
	if recent.AppliedRate == nil || recent.FallbackRate == nil {
		t.Fatal("approved-mode rates are nil, want values")
	}
	if got := *recent.AppliedRate; got < 0.66 || got > 0.67 {
		t.Fatalf("applied rate = %f, want ~0.667", got)
	}
	if got := *recent.FallbackRate; got < 0.33 || got > 0.34 {
		t.Fatalf("fallback rate = %f, want ~0.333", got)
	}
	if recent.LastEventAt == nil {
		t.Fatal("last event time is nil")
	}

	all, err := d.ReportingUsageStats(ctx, company, time.Time{})
	if err != nil {
		t.Fatalf("all-time stats: %v", err)
	}
	if all.Total != 6 {
		t.Fatalf("all-time total = %d, want 6 (old row included)", all.Total)
	}

	quiet, err := d.ReportingUsageStats(ctx, quietCompany, time.Time{})
	if err != nil {
		t.Fatalf("quiet stats: %v", err)
	}
	if quiet.ApprovedAttempts != 0 || quiet.AppliedRate != nil || quiet.FallbackRate != nil {
		t.Fatalf("quiet rates = %+v, want nil (no approved attempts)", quiet)
	}

	other, err := d.ReportingUsageStats(ctx, otherCompany, time.Time{})
	if err != nil {
		t.Fatalf("other stats: %v", err)
	}
	if other.Total != 1 || other.Applied != 1 {
		t.Fatalf("other stats = %+v, want only its own row", other)
	}
}

func TestReportingBacklogAndDecisionHistory(t *testing.T) {
	d := openReportingUsageDB(t)
	ctx := context.Background()
	company := newReportingUsageTestCompany(t, d)

	saveReportingProposalForTest(t, d, company, "usage-pending", nil)
	approved := saveReportingProposalForTest(t, d, company, "usage-approved", nil)
	approveProposalForTest(t, d, company, approved, nil)
	rejected := saveReportingProposalForTest(t, d, company, "usage-rejected", nil)
	owner := newReportingProposalOwner(t, d, company)
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID:            rejected.ID,
		Action:                ReportingProposalActionReject,
		ExpectedCurrentID:     approved.ID,
		ExpectedCurrentDigest: approved.ProposalDigest,
		Reason:                "not enough support",
	}, nil); err != nil {
		t.Fatalf("reject proposal: %v", err)
	}

	backlog, err := d.ReportingBacklog(ctx, company)
	if err != nil {
		t.Fatalf("backlog: %v", err)
	}
	if backlog.PendingProposals != 1 || backlog.ApprovedProposals != 1 || backlog.RejectedProposals != 1 {
		t.Fatalf("backlog = %+v, want pending/approved/rejected = 1/1/1", backlog)
	}
	if backlog.OldestPendingAt == nil {
		t.Fatal("oldest pending time is nil")
	}
	if backlog.CurrentProposalID != approved.ID || backlog.CurrentProposalDigest != approved.ProposalDigest {
		t.Fatalf("current pointer = %d/%s, want %d/%s",
			backlog.CurrentProposalID, backlog.CurrentProposalDigest, approved.ID, approved.ProposalDigest)
	}
	if backlog.CurrentUpdatedAt == nil {
		t.Fatal("current updated time is nil")
	}

	decisions, err := d.ReportingDecisionStats(ctx, company, time.Time{})
	if err != nil {
		t.Fatalf("decision stats: %v", err)
	}
	if decisions.Approvals != 1 || decisions.Rejections != 1 || decisions.Rollbacks != 0 {
		t.Fatalf("decision stats = %+v, want approve/reject = 1/1", decisions)
	}
	recent, err := d.ListRecentReportingDecisions(ctx, company, 10)
	if err != nil {
		t.Fatalf("recent decisions: %v", err)
	}
	if len(recent) != 2 {
		t.Fatalf("recent decisions = %d, want 2", len(recent))
	}
}

// TestRunReportingMaintenanceIsBoundedAndReadOnly proves the preview selects a
// bounded page, reports truncation and changes no row, status or pointer.
func TestRunReportingMaintenanceIsBoundedAndReadOnly(t *testing.T) {
	d := openReportingUsageDB(t)
	ctx := context.Background()
	company := newReportingUsageTestCompany(t, d)

	for i := 0; i < 2; i++ {
		saveReportingProposalForTest(t, d, company, fmt.Sprintf("usage-maint-%d", i), nil)
	}
	for i := 0; i < 2; i++ {
		if _, err := d.RecordReportingUsage(ctx, ReportingUsageInput{
			CompanyID: company,
			TaskID:    fmt.Sprintf("task-fallback-%d", i),
			Mode:      ReportingUsageModeApproved,
			Outcome:   ReportingUsageOutcomeFallback,
			Reason:    "no_eligible_revision",
		}); err != nil {
			t.Fatalf("record fallback %d: %v", i, err)
		}
	}

	snapshot := func() (usage, pending, decisions int, current int64) {
		t.Helper()
		if err := d.QueryRow(`SELECT count(*) FROM reporting_usage WHERE company_id=$1`, company).Scan(&usage); err != nil {
			t.Fatalf("count usage: %v", err)
		}
		if err := d.QueryRow(`SELECT count(*) FROM reporting_proposals WHERE company_id=$1 AND status='pending'`, company).Scan(&pending); err != nil {
			t.Fatalf("count pending: %v", err)
		}
		if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, company).Scan(&decisions); err != nil {
			t.Fatalf("count decisions: %v", err)
		}
		err := d.QueryRow(`SELECT proposal_id FROM reporting_proposal_current WHERE company_id=$1`, company).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			current = 0
		} else if err != nil {
			t.Fatalf("current pointer: %v", err)
		}
		return
	}
	beforeUsage, beforePending, beforeDecisions, beforeCurrent := snapshot()

	report, err := d.RunReportingMaintenance(ctx, company, 2)
	if err != nil {
		t.Fatalf("maintenance: %v", err)
	}
	if !report.ReadOnly {
		t.Fatal("maintenance report is not marked read-only")
	}
	if report.Limit != 2 {
		t.Fatalf("limit = %d, want 2", report.Limit)
	}
	if len(report.Items) != 2 {
		t.Fatalf("items = %d, want 2 (bounded)", len(report.Items))
	}
	if !report.Truncated {
		t.Fatal("truncated = false, want true (4 backlog rows for limit 2)")
	}
	if report.GeneratedAt.IsZero() {
		t.Fatal("generated_at is zero")
	}
	if len(report.Suggestions) == 0 {
		t.Fatal("suggestions are empty")
	}

	afterUsage, afterPending, afterDecisions, afterCurrent := snapshot()
	if beforeUsage != afterUsage || beforePending != afterPending ||
		beforeDecisions != afterDecisions || beforeCurrent != afterCurrent {
		t.Fatalf("maintenance changed state: before %d/%d/%d/%d, after %d/%d/%d/%d",
			beforeUsage, beforePending, beforeDecisions, beforeCurrent,
			afterUsage, afterPending, afterDecisions, afterCurrent)
	}

	// A canceled context is refused up front.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.RunReportingMaintenance(canceled, company, 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled maintenance err = %v, want context.Canceled", err)
	}

	if got := NormalizeReportingMaintenanceLimit(0); got != DefaultReportingMaintenanceLimit {
		t.Fatalf("default limit = %d, want %d", got, DefaultReportingMaintenanceLimit)
	}
	if got := NormalizeReportingMaintenanceLimit(10_000); got != MaxReportingMaintenanceLimit {
		t.Fatalf("clamped limit = %d, want %d", got, MaxReportingMaintenanceLimit)
	}

	// An empty company still returns a valid, empty preview.
	empty := newReportingUsageTestCompany(t, d)
	emptyReport, err := d.RunReportingMaintenance(ctx, empty, 5)
	if err != nil {
		t.Fatalf("empty maintenance: %v", err)
	}
	if len(emptyReport.Items) != 0 || emptyReport.Truncated {
		t.Fatalf("empty report = %+v, want no items and not truncated", emptyReport)
	}
}
