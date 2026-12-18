package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
)

func phase11AdminDSN(t *testing.T, baseDSN string) string {
	t.Helper()
	u, err := url.Parse(strings.TrimSpace(baseDSN))
	if err != nil || u.Scheme == "" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		t.Skipf("BLACKDRAGON_PG_DSN is not a usable PostgreSQL URL: %q", baseDSN)
	}
	u.Path = "/postgres"
	return u.String()
}

func phase11DatabaseName(t *testing.T, baseDSN, prefix string) string {
	t.Helper()
	u, err := url.Parse(strings.TrimSpace(baseDSN))
	if err != nil {
		t.Fatalf("parse test DSN: %v", err)
	}
	base := strings.Trim(u.Path, "/")
	if base == "" {
		base = "postgres"
	}
	clean := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	name := fmt.Sprintf("%s_p11%s_%d", clean(base), clean(prefix), time.Now().UnixNano())
	if len(name) > 60 {
		name = name[len(name)-60:]
	}
	return name
}

func phase11WithDSN(t *testing.T, baseDSN, database string) string {
	t.Helper()
	u, err := url.Parse(strings.TrimSpace(baseDSN))
	if err != nil {
		t.Fatalf("parse test DSN: %v", err)
	}
	u.Path = "/" + database
	return u.String()
}

func phase11CreateScratchDatabase(t *testing.T, baseDSN, prefix string) string {
	t.Helper()
	admin := phase11AdminDSN(t, baseDSN)
	conn, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		db.SkipPGUnavailable(t, err)
	}
	name := phase11DatabaseName(t, baseDSN, prefix)
	if _, err := conn.Exec(`CREATE DATABASE "` + name + `"`); err != nil {
		conn.Close()
		t.Fatalf("create scratch database %s: %v", name, err)
	}
	t.Cleanup(func() {
		conn, err := sql.Open("pgx", admin)
		if err != nil {
			t.Errorf("open admin cleanup connection: %v", err)
			return
		}
		defer conn.Close()
		if _, err := conn.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`); err != nil {
			t.Errorf("drop scratch database %s: %v", name, err)
		}
	})
	return phase11WithDSN(t, baseDSN, name)
}

// phase11CloneDatabase snapshots sourceDatabase into a fresh isolated database
// with CREATE DATABASE ... TEMPLATE, exercising a full schema+data restore.
func phase11CloneDatabase(t *testing.T, baseDSN, sourceDSN, prefix string) string {
	t.Helper()
	admin := phase11AdminDSN(t, baseDSN)
	conn, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		db.SkipPGUnavailable(t, err)
	}
	src, err := url.Parse(strings.TrimSpace(sourceDSN))
	if err != nil {
		conn.Close()
		t.Fatalf("parse source DSN: %v", err)
	}
	sourceName := strings.Trim(src.Path, "/")
	targetName := phase11DatabaseName(t, baseDSN, prefix)
	// A template copy requires no other sessions on the source database.
	if _, err := conn.Exec(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = $1 AND pid <> pg_backend_pid()`, sourceName); err != nil {
		conn.Close()
		t.Fatalf("terminate source sessions: %v", err)
	}
	if _, err := conn.Exec(`CREATE DATABASE "` + targetName + `" WITH TEMPLATE "` + sourceName + `"`); err != nil {
		conn.Close()
		t.Fatalf("clone database %s -> %s: %v", sourceName, targetName, err)
	}
	conn.Close()
	t.Cleanup(func() {
		conn, err := sql.Open("pgx", admin)
		if err != nil {
			t.Errorf("open admin cleanup connection: %v", err)
			return
		}
		defer conn.Close()
		if _, err := conn.Exec(`DROP DATABASE IF EXISTS "` + targetName + `" WITH (FORCE)`); err != nil {
			t.Errorf("drop restored database %s: %v", targetName, err)
		}
	})
	return phase11WithDSN(t, baseDSN, targetName)
}

// TestPhase11RecoveryBackupRestoreAndEmergencyDisable snapshots a populated
// reporting-learning database into an isolated copy, verifies retained assets
// and history survived, confirms approved generation still uses the retained
// revision, then rehearses emergency disable and asserts the next generation
// uses baseline inputs with no new usage rows.
func TestPhase11RecoveryBackupRestoreAndEmergencyDisable(t *testing.T) {
	baseDSN := strings.TrimSpace(os.Getenv("BLACKDRAGON_PG_DSN"))
	if baseDSN == "" {
		t.Skip("BLACKDRAGON_PG_DSN is not set; recovery rehearsal requires a disposable PostgreSQL instance")
	}
	sourceDSN := phase11CreateScratchDatabase(t, baseDSN, "recovery_src")
	t.Setenv("BLACKDRAGON_PG_DSN", sourceDSN)
	s, d, dir := newPhase9Server(t)
	phase8SetRBAC(t, d, false)
	company := newReportingOwnerServerCompany(t, d)
	ownerToken, _ := phase9Owner(t, s, d, company)
	ctx := context.Background()

	const (
		recoveryTaskID   = "phase11-recovery-source"
		recoveryManifest = "phase11-recovery-manifest"
	)
	// Populate history and retained assets: baseline + approved A, usage,
	// decisions, a generation manifest and a failed attempt metric.
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "off")
	baseline := phase9Generate(t, s, dir, company, recoveryTaskID+"-baseline", "off")
	if baseline.intro != "Baseline Intro" {
		t.Fatalf("baseline intro = %q", baseline.intro)
	}
	a := phase9CreateAndApprove(t, s, d, company, ownerToken, "phase11-recovery-eval-a",
		phase9Draft(t, d, company, "skeleton/en-US/methodology.json", phase9BaseMeth, phase9RevAMeth, nil), 0, "")
	originalGenA := phase9Generate(t, s, dir, company, recoveryTaskID, "approved")
	if originalGenA.intro != "Revision A Intro" {
		t.Fatalf("original approved A intro = %q", originalGenA.intro)
	}

	// Add generation manifest/metric history (failed first attempt + delivered).
	manifestInput := &report.GenInput{SkillDir: dir, Locale: "en-US"}
	report.ResolveGenInput(manifestInput)
	artifactPath := filepath.Join(t.TempDir(), "synthetic-report.docx")
	artifactBytes := []byte("phase11-recovery-artifact-bytes")
	if err := os.WriteFile(artifactPath, artifactBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	s.recordReportingGenerationFailure(ctx, &Task{ID: recoveryManifest, CompanyIDs: []int64{company}},
		recoveryManifest, "docx", "en-US", "approved", "rendering", "render_failed", true, time.Now())
	manifest := s.finishReportingGeneration(ctx, reportingGenerationSuccess{
		Task:   &Task{ID: recoveryManifest, CompanyIDs: []int64{company}},
		TaskID: recoveryManifest, Format: "docx", Mode: "approved", UsageOutcome: "applied",
		Input: manifestInput, OutputPath: artifactPath,
		SnapshotIntegrity: db.ReportingSnapshotIntegrityOK, StartedAt: time.Now(),
	})
	if manifest == nil {
		t.Fatal("recovery fixture did not record a generation manifest")
	}

	baseBundleBefore, err := d.GetReportingBaselineBundle(ctx, company)
	if err != nil || baseBundleBefore == nil {
		t.Fatalf("source baseline bundle = %+v, %v", baseBundleBefore, err)
	}
	aBundleBefore, err := d.GetReportingProposalBundle(ctx, company, a.ID)
	if err != nil || aBundleBefore == nil {
		t.Fatalf("source A bundle = %+v, %v", aBundleBefore, err)
	}
	var sourceCounts struct {
		proposals, decisions, usage, manifests, metrics, bundles, files, evaluations int
	}
	if err := d.QueryRow(`SELECT
		(SELECT count(*) FROM reporting_proposals WHERE company_id=$1),
		(SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1),
		(SELECT count(*) FROM reporting_usage WHERE company_id=$1),
		(SELECT count(*) FROM reporting_generation_manifests WHERE company_id=$1),
		(SELECT count(*) FROM reporting_generation_metrics WHERE company_id=$1),
		(SELECT count(*) FROM reporting_asset_bundles WHERE company_id=$1),
		(SELECT count(*) FROM reporting_asset_files f JOIN reporting_asset_bundles b ON b.id=f.bundle_id WHERE b.company_id=$1),
		(SELECT count(*) FROM reporting_evaluations WHERE company_id=$1)`, company).
		Scan(&sourceCounts.proposals, &sourceCounts.decisions, &sourceCounts.usage,
			&sourceCounts.manifests, &sourceCounts.metrics, &sourceCounts.bundles,
			&sourceCounts.files, &sourceCounts.evaluations); err != nil {
		t.Fatalf("read source counts: %v", err)
	}
	if sourceCounts.proposals == 0 || sourceCounts.decisions == 0 || sourceCounts.usage == 0 ||
		sourceCounts.manifests == 0 || sourceCounts.metrics == 0 ||
		sourceCounts.bundles < 2 || sourceCounts.files == 0 || sourceCounts.evaluations == 0 {
		t.Fatalf("source fixture incomplete: %+v", sourceCounts)
	}

	// Terminate source sessions, clone into an isolated database and verify the
	// full state survived. The source manager's pool reconnects only for its
	// deferred test cleanup, which runs before the scratch database is dropped.
	restoreDSN := phase11CloneDatabase(t, baseDSN, sourceDSN, "recovery_restore")
	t.Setenv("BLACKDRAGON_PG_DSN", restoreDSN)
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "off")
	restoredManager, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatalf("open restored manager: %v", err)
	}
	t.Cleanup(func() { _ = restoredManager.Close() })
	restored := &Server{m: restoredManager, jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	restored.reportingRelease = func(context.Context) (string, string, error) {
		return "test-git-revision", strings.Repeat("a", 64), nil
	}
	restored.skillDir = dir
	restoredDB := restoredManager.pg

	var restoredCounts struct {
		proposals, decisions, usage, manifests, metrics, bundles, files, evaluations int
	}
	if err := restoredDB.QueryRow(`SELECT
		(SELECT count(*) FROM reporting_proposals WHERE company_id=$1),
		(SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1),
		(SELECT count(*) FROM reporting_usage WHERE company_id=$1),
		(SELECT count(*) FROM reporting_generation_manifests WHERE company_id=$1),
		(SELECT count(*) FROM reporting_generation_metrics WHERE company_id=$1),
		(SELECT count(*) FROM reporting_asset_bundles WHERE company_id=$1),
		(SELECT count(*) FROM reporting_asset_files f JOIN reporting_asset_bundles b ON b.id=f.bundle_id WHERE b.company_id=$1),
		(SELECT count(*) FROM reporting_evaluations WHERE company_id=$1)`, company).
		Scan(&restoredCounts.proposals, &restoredCounts.decisions, &restoredCounts.usage,
			&restoredCounts.manifests, &restoredCounts.metrics, &restoredCounts.bundles,
			&restoredCounts.files, &restoredCounts.evaluations); err != nil {
		t.Fatalf("read restored counts: %v", err)
	}
	if restoredCounts != sourceCounts {
		t.Fatalf("restored counts = %+v, want %+v", restoredCounts, sourceCounts)
	}
	current, err := restoredDB.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != a.ID || current.ProposalDigest != a.ProposalDigest {
		t.Fatalf("restored current pointer = %+v, %v; want A", current, err)
	}
	baseBundleAfter, err := restoredDB.GetReportingBaselineBundle(ctx, company)
	if err != nil || baseBundleAfter == nil || baseBundleAfter.ManifestDigest != baseBundleBefore.ManifestDigest ||
		len(baseBundleAfter.Files) != len(baseBundleBefore.Files) {
		t.Fatalf("restored baseline bundle = %+v, %v", baseBundleAfter, err)
	}
	aBundleAfter, err := restoredDB.GetReportingProposalBundle(ctx, company, a.ID)
	if err != nil || aBundleAfter == nil || aBundleAfter.ManifestDigest != aBundleBefore.ManifestDigest ||
		len(aBundleAfter.Files) != len(aBundleBefore.Files) {
		t.Fatalf("restored A bundle = %+v, %v", aBundleAfter, err)
	}
	for i := range aBundleBefore.Files {
		if string(aBundleAfter.Files[i].Content) != string(aBundleBefore.Files[i].Content) ||
			aBundleAfter.Files[i].Digest != aBundleBefore.Files[i].Digest {
			t.Fatalf("restored asset %s differs from source", aBundleBefore.Files[i].Path)
		}
	}
	restoredManifest, err := restoredDB.GetReportingGenerationManifest(ctx, company, manifest.ID)
	if err != nil || restoredManifest == nil || restoredManifest.OutputDigest != manifest.OutputDigest ||
		restoredManifest.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("restored generation manifest = %+v, %v", restoredManifest, err)
	}
	history, err := restoredDB.ListRecentReportingDecisions(ctx, company, 10)
	if err != nil || len(history) != sourceCounts.decisions || history[0].ProposalID != a.ID {
		t.Fatalf("restored decision history = %+v, %v", history, err)
	}

	// Approved generation after restore still consumes retained A assets.
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "approved")
	restoredGenA := phase9Generate(t, restored, dir, company, "phase11-recovery-target", "approved")
	if restoredGenA.intro != "Revision A Intro" {
		t.Fatalf("restored approved generation intro = %q", restoredGenA.intro)
	}
	if string(restoredGenA.docJSON) != string(originalGenA.docJSON) {
		t.Fatal("restored generation rendered a different document than the source approved A")
	}
	usageAfterRestoreGen := phase11UsageCount(t, restoredDB, company)
	if usageAfterRestoreGen != sourceCounts.usage+1 {
		t.Fatalf("restored approved generation usage rows = %d, want %d", usageAfterRestoreGen, sourceCounts.usage+1)
	}

	// Emergency disable rehearsal: off must use baseline inputs and record nothing.
	t.Setenv("BLACKDRAGON_REPORT_LEARNING", "off")
	offGen := phase9Generate(t, restored, dir, company, "phase11-recovery-off", "off")
	if offGen.intro != "Baseline Intro" {
		t.Fatalf("emergency-disable generation intro = %q, want baseline", offGen.intro)
	}
	if got := phase11UsageCount(t, restoredDB, company); got != usageAfterRestoreGen {
		t.Fatalf("emergency disable wrote usage: %d -> %d", usageAfterRestoreGen, got)
	}
	current, err = restoredDB.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != a.ID {
		t.Fatalf("emergency disable should keep history/pointer: %+v, %v", current, err)
	}
	var approvals, baselineRestores int
	if err := restoredDB.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, company).Scan(&approvals); err != nil {
		t.Fatal(err)
	}
	if err := restoredDB.QueryRow(`SELECT count(*) FROM reporting_baseline_restore_decisions WHERE company_id=$1`, company).Scan(&baselineRestores); err != nil {
		t.Fatal(err)
	}
	if approvals != sourceCounts.decisions || baselineRestores != 0 {
		t.Fatalf("decision history changed during recovery/disable: approvals=%d restores=%d", approvals, baselineRestores)
	}
}
