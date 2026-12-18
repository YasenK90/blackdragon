package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"testing"
	"time"
)

func reportingAssetTestFile(path, body string) ReportingAssetFile {
	content := []byte(body)
	return ReportingAssetFile{Path: path, Digest: sha256HexReporting(content), Content: content}
}

func TestReportingAssetBundleImmutableAndProtectedRetention(t *testing.T) {
	d := openEvaluationDB(t)
	company := newEvaluationCompany(t, d)
	ctx := context.Background()
	baselineFile := reportingAssetTestFile("skeleton/en-US/methodology.json", `{"intro":"base"}`)
	baselineManifest := ReportingAssetManifest{
		SchemaVersion: ReportingAssetManifestSchemaVersion, CompanyID: company, Kind: ReportingAssetKindBaseline,
		GitRevision: "rev-1", GitReviewDigest: evaluationTestDigest("review-1"),
		Locales: []string{"en-US"}, Formats: []string{"md"},
		Assets:    []ReportingAssetRef{{Path: baselineFile.Path, Digest: baselineFile.Digest, Size: len(baselineFile.Content)}},
		CreatedBy: "owner",
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := SaveReportingAssetBundleTx(ctx, tx, baselineManifest, []ReportingAssetFile{baselineFile})
	if err != nil {
		t.Fatalf("Save baseline: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if loaded, err := d.GetReportingBaselineBundle(ctx, company); err != nil || loaded == nil || loaded.ID != baseline.ID {
		t.Fatalf("GetReportingBaselineBundle = %+v, %v", loaded, err)
	}

	// Manifests and file bytes are immutable.
	if _, err := d.Exec(`UPDATE reporting_asset_bundles SET manifest_text='{}' WHERE id=$1`, baseline.ID); err == nil {
		t.Fatal("bundle manifest UPDATE succeeded")
	}
	if _, err := d.Exec(`UPDATE reporting_asset_files SET content='x' WHERE bundle_id=$1`, baseline.ID); err == nil {
		t.Fatal("asset file UPDATE succeeded")
	}

	// Linked revision bundle + orphan revision bundle.
	linkedProposal := saveReportingProposalForTest(t, d, company, "asset-linked", nil)
	orphanProposal := saveReportingProposalForTest(t, d, company, "asset-orphan", nil)
	revFile := reportingAssetTestFile("skeleton/en-US/methodology.json", `{"intro":"rev"}`)
	revManifest := ReportingAssetManifest{
		SchemaVersion: ReportingAssetManifestSchemaVersion, CompanyID: company, Kind: ReportingAssetKindRevision,
		ProposalID: linkedProposal.ID, ParentProposalID: 0, ParentBundleID: baseline.ID, ParentBundleDigest: baseline.ManifestDigest,
		ProposalDigest: linkedProposal.ProposalDigest, ContentDigest: linkedProposal.ContentDigest,
		GitRevision: "rev-1", GitReviewDigest: evaluationTestDigest("review-1"),
		EvaluationID: 1, EvaluationContentDigest: linkedProposal.ContentDigest,
		EvaluationEvidenceDigest: evaluationTestDigest("ev"), RubricRevision: "r@sha256:" + evaluationTestDigest("rubric"), RubricHash: evaluationTestDigest("rubric"),
		CorpusID: "corpus", CorpusDigest: evaluationTestDigest("corpus"), ControlsDigest: evaluationTestDigest("controls"),
		Locales: []string{"en-US"}, Formats: []string{"md"},
		Assets:    []ReportingAssetRef{{Path: revFile.Path, Digest: revFile.Digest, Size: len(revFile.Content)}},
		CreatedBy: "owner",
	}
	tx, err = d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := SaveReportingAssetBundleTx(ctx, tx, revManifest, []ReportingAssetFile{revFile})
	if err != nil {
		t.Fatalf("Save linked revision: %v", err)
	}
	if err := AttachReportingProposalBundleTx(ctx, tx, company, linkedProposal.ID, rev.ID); err != nil {
		t.Fatalf("Attach proposal bundle: %v", err)
	}
	orphanManifest := revManifest
	orphanManifest.ProposalID = orphanProposal.ID
	orphanManifest.ProposalDigest = orphanProposal.ProposalDigest
	orphanManifest.ContentDigest = orphanProposal.ContentDigest
	orphan, err := SaveReportingAssetBundleTx(ctx, tx, orphanManifest, []ReportingAssetFile{revFile})
	if err != nil {
		t.Fatalf("Save orphan revision: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if loaded, err := d.GetReportingProposalBundle(ctx, company, linkedProposal.ID); err != nil || loaded == nil || loaded.ID != rev.ID {
		t.Fatalf("GetReportingProposalBundle = %+v, %v", loaded, err)
	}

	// Protected retention cleanup removes only the unreferenced orphan bundle.
	removed, err := d.DeleteUnreferencedReportingAssetBundles(ctx, company, time.Now().Add(time.Hour))
	if err != nil || removed != 1 {
		t.Fatalf("prune removed=%d err=%v, want 1", removed, err)
	}
	if b, err := d.GetReportingAssetBundle(ctx, company, orphan.ID); err != nil || b != nil {
		t.Fatalf("orphan bundle survived: %+v, %v", b, err)
	}
	if b, err := d.GetReportingProposalBundle(ctx, company, linkedProposal.ID); err != nil || b == nil || b.ID != rev.ID {
		t.Fatalf("linked revision bundle was pruned: %+v, %v", b, err)
	}
	if b, err := d.GetReportingBaselineBundle(ctx, company); err != nil || b == nil || b.ID != baseline.ID {
		t.Fatalf("baseline bundle was pruned: %+v, %v", b, err)
	}
}

func TestReportingDecisionAuditWriteFailureIsAtomic(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	ctx := context.Background()
	base := saveReportingProposalForTest(t, d, company, "audit-base", nil)
	owner := newReportingProposalOwner(t, d, company)
	approveProposalForTest(t, d, company, base, nil)
	second := saveReportingProposalForTest(t, d, company, "audit-second", base)

	fn := "test_fail_reporting_decision_insert"
	trg := "trg_" + fn
	if _, err := d.Exec(`CREATE OR REPLACE FUNCTION ` + fn + `() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'injected decision audit failure';
END;
$$ LANGUAGE plpgsql`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DROP TRIGGER IF EXISTS ` + trg + ` ON reporting_proposal_decisions`)
		_, _ = d.Exec(`DROP FUNCTION IF EXISTS ` + fn + `()`)
	})
	if _, err := d.Exec(`CREATE TRIGGER ` + trg + ` BEFORE INSERT ON reporting_proposal_decisions
		FOR EACH ROW EXECUTE FUNCTION ` + fn + `()`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: second.ID, Action: ReportingProposalActionApprove,
		ExpectedCurrentID: base.ID, ExpectedCurrentDigest: base.ProposalDigest,
	}, allowProposalEligibility); err == nil {
		t.Fatal("approve succeeded despite injected audit-write failure")
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != base.ID {
		t.Fatalf("pointer changed after injected audit failure: %+v, %v", current, err)
	}
	got, err := d.GetReportingProposal(ctx, company, second.ID)
	if err != nil || got == nil || got.Status != ReportingProposalStatusPending {
		t.Fatalf("proposal status after audit failure = %+v, %v; want pending", got, err)
	}
	var decisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE proposal_id=$1`, second.ID).Scan(&decisions); err != nil || decisions != 0 {
		t.Fatalf("decisions after audit failure = %d, %v", decisions, err)
	}
}

func TestReportingAssetMigration0048Recorded(t *testing.T) {
	d := openEvaluationDB(t)
	content, err := fs.ReadFile(migrationsFS(), "0048_reporting_asset_bundles.sql")
	if err != nil {
		t.Fatalf("read 0048: %v", err)
	}
	sum := sha256.Sum256(content)
	var name, checksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=48`).Scan(&name, &checksum); err != nil {
		t.Fatalf("schema_migrations row 48: %v", err)
	}
	if name != "0048_reporting_asset_bundles.sql" || checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("migration 48 = %q/%q, want checksum %s", name, checksum, hex.EncodeToString(sum[:]))
	}
	for _, table := range []string{"reporting_asset_bundles", "reporting_asset_files", "reporting_proposal_bundles", "reporting_restore_state", "reporting_baseline_restore_decisions", "reporting_integrity_events"} {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s exists=%v err=%v", table, exists, err)
		}
	}
}
