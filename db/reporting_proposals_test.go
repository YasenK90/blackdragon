package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

const reportingProposalMigration0044 = "0044_reporting_proposals.sql"

var reportingProposalTables = []string{
	"reporting_proposals",
	"reporting_proposal_decisions",
	"reporting_proposal_current",
}

func openReportingProposalDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func newReportingProposalCompany(t *testing.T, d *DB) int64 {
	t.Helper()
	name := fmt.Sprintf("proposal-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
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

func reportingProposalDigest(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

func newReportingProposalEvaluation(t *testing.T, d *DB, companyID int64, contentDigest string) int64 {
	t.Helper()
	id, err := d.SaveEvaluation(context.Background(), EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    contentDigest,
		RubricRevision:   "rubric-v1",
		SubjectIdentity:  "report:" + contentDigest[:8],
		ReviewerIdentity: "evaluator:" + contentDigest[8:16],
		Calibration:      EvaluationCalibrationPassed,
		Status:           EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("SaveEvaluation: %v", err)
	}
	return id
}

// proposalJSONInput builds the exact JSON the storage layer receives. The
// storage layer never imports reportlearning, so the semantic digests are
// opaque 64-hex values; the eligibility callback is what verifies them.
func proposalJSONInput(t *testing.T, companyID int64, seed string, evalID, rollbackID int64, rollbackContentDigest string, extras map[string]any) (ReportingProposalInput, string) {
	t.Helper()
	contentDigest := reportingProposalDigest("content:" + seed)
	proposalDigest := reportingProposalDigest("proposal:" + seed)
	obj := map[string]any{
		"id":              "prop-" + seed,
		"company_id":      companyID,
		"kind":            "summary",
		"rationale":       "reason " + seed,
		"content_digest":  contentDigest,
		"proposal_digest": proposalDigest,
		"evaluation": map[string]any{
			"evaluation_id":  evalID,
			"content_digest": contentDigest,
		},
		"rollback_target": map[string]any{
			"revision_id":    rollbackID,
			"content_digest": rollbackContentDigest,
		},
	}
	if rollbackID == 0 {
		obj["rollback_target"].(map[string]any)["release_ref"] = "baseline"
	}
	for k, v := range extras {
		obj[k] = v
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal proposal JSON: %v", err)
	}
	return ReportingProposalInput{
		ProposalJSON:       raw,
		ContentDigest:      contentDigest,
		ProposalDigest:     proposalDigest,
		EvaluationID:       evalID,
		RollbackRevisionID: rollbackID,
	}, contentDigest
}

func saveReportingProposalForTest(t *testing.T, d *DB, companyID int64, seed string, rollback *ReportingProposal) *ReportingProposal {
	t.Helper()
	contentDigest := reportingProposalDigest("content:" + seed)
	evalID := newReportingProposalEvaluation(t, d, companyID, contentDigest)
	rollbackID := int64(0)
	rollbackContentDigest := reportingProposalDigest("baseline:" + seed)
	if rollback != nil {
		rollbackID = rollback.ID
		rollbackContentDigest = rollback.ContentDigest
	}
	in, _ := proposalJSONInput(t, companyID, seed, evalID, rollbackID, rollbackContentDigest, nil)
	p, err := d.SaveReportingProposal(context.Background(), companyID, testProposalAuthor(), in)
	if err != nil {
		t.Fatalf("SaveReportingProposal(%s): %v", seed, err)
	}
	return p
}

// testProposalAuthor is an authenticated human session that may write a
// proposal. It is not a reporting owner; only decisions need membership.
func testProposalAuthor() ReportingProposalCaller {
	return ReportingProposalCaller{Subject: "author@example.test", Kind: ReportingProposalCallerHuman, Authenticated: true}
}

// newReportingProposalOwner creates the named human account and explicit
// company membership a decision requires, and returns the caller the server
// would build from that session.
func newReportingProposalOwner(t *testing.T, d *DB, companyID int64) ReportingProposalCaller {
	t.Helper()
	username := fmt.Sprintf("proposal-owner-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
	u, err := d.CreateUser(NewUser{Username: username, DisplayName: "Proposal Owner", Source: UserSourceLocal})
	if err != nil {
		t.Fatalf("create owner user: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM users WHERE id=$1`, u.ID); err != nil {
			t.Errorf("cleanup owner user %d: %v", u.ID, err)
		}
	})
	if _, err := d.Exec(`INSERT INTO reporting_owners (company_id, user_id) VALUES ($1,$2)`, companyID, u.ID); err != nil {
		t.Fatalf("grant reporting owner: %v", err)
	}
	return ReportingProposalCaller{UserID: u.ID, Subject: u.Username, Kind: ReportingProposalCallerHuman, Authenticated: true}
}

func testProposalAgent() ReportingProposalCaller {
	return ReportingProposalCaller{Subject: "agent:planner", Kind: ReportingProposalCallerAgent, Authenticated: true}
}

func allowProposalEligibility(context.Context, *sql.Tx, ReportingProposalEligibility) error {
	return nil
}

func approveProposalForTest(t *testing.T, d *DB, companyID int64, p *ReportingProposal, expected *ReportingProposal) *ReportingProposalDecision {
	t.Helper()
	owner := newReportingProposalOwner(t, d, companyID)
	req := ReportingProposalDecisionRequest{ProposalID: p.ID, Action: ReportingProposalActionApprove}
	if expected != nil {
		req.ExpectedCurrentID = expected.ID
		req.ExpectedCurrentDigest = expected.ProposalDigest
	}
	dec, err := d.DecideReportingProposal(context.Background(), companyID, owner, req, allowProposalEligibility)
	if err != nil {
		t.Fatalf("approve proposal %d: %v", p.ID, err)
	}
	return dec
}

func reportingProposalDownStatements(t *testing.T) []string {
	t.Helper()
	content, err := fs.ReadFile(migrationsFS(), reportingProposalMigration0044)
	if err != nil {
		t.Fatalf("read %s: %v", reportingProposalMigration0044, err)
	}
	var out []string
	inDown := false
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "-- Down" {
			inDown = true
			continue
		}
		if !inDown || !strings.HasPrefix(trimmed, "-- DROP") {
			continue
		}
		out = append(out, strings.TrimSpace(strings.TrimPrefix(trimmed, "-- ")))
	}
	return out
}

func assertReportingProposalTables(t *testing.T, d *DB, want bool) {
	t.Helper()
	for _, table := range reportingProposalTables {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			t.Fatalf("look up table %s: %v", table, err)
		}
		if exists != want {
			t.Fatalf("table %s exists=%v, want %v", table, exists, want)
		}
	}
}

// reportingMigrationsThrough isolates a migration replay from later versions.
func reportingMigrationsThrough(t *testing.T, last string) fstest.MapFS {
	t.Helper()
	entries, err := fs.ReadDir(migrationsFS(), ".")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".sql" || e.Name() > last {
			continue
		}
		content, err := fs.ReadFile(migrationsFS(), e.Name())
		if err != nil {
			t.Fatalf("read migration %s: %v", e.Name(), err)
		}
		out[e.Name()] = &fstest.MapFile{Data: content}
	}
	return out
}

func TestReportingProposalMigration0044UpAndDown(t *testing.T) {
	dsn := scratchDSN(t, "reporting_proposals_0044")
	// Isolate through 0044: later migration 0048 adds a foreign key from
	// reporting_proposal_bundles, so a full-chain rollback drops 0048 before
	// 0044 and this test must not open later migrations.
	d, err := openWithMigrations(dsn, reportingMigrationsThrough(t, reportingProposalMigration0044))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	assertReportingProposalTables(t, d, true)

	content, err := fs.ReadFile(migrationsFS(), reportingProposalMigration0044)
	if err != nil {
		t.Fatalf("read %s: %v", reportingProposalMigration0044, err)
	}
	sum := sha256.Sum256(content)
	var gotName, gotChecksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=44`).
		Scan(&gotName, &gotChecksum); err != nil {
		t.Fatalf("schema_migrations row 44: %v", err)
	}
	if gotName != reportingProposalMigration0044 || gotChecksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("schema_migrations row 44 = %q/%q, want %q/%q",
			gotName, gotChecksum, reportingProposalMigration0044, hex.EncodeToString(sum[:]))
	}

	down := reportingProposalDownStatements(t)
	if len(down) != 9 {
		t.Fatalf("down section has %d statements, want 9: %v", len(down), down)
	}
	for _, stmt := range down {
		if _, err := d.Exec(stmt); err != nil {
			t.Fatalf("down %q: %v", stmt, err)
		}
	}
	assertReportingProposalTables(t, d, false)

	// The Up section is idempotent, so it can restore the schema after a down.
	if _, err := d.Exec(string(content)); err != nil {
		t.Fatalf("re-apply %s: %v", reportingProposalMigration0044, err)
	}
	assertReportingProposalTables(t, d, true)

	// Apply the same migration set to a fresh database through the runner. The
	// test supplies migrations only through 0044 so a later migration added to
	// the binary cannot make this one look out of order on reopen.
	freshDSN := scratchDSN(t, "reporting_proposals_0044_fresh")
	fresh, err := openWithMigrations(freshDSN, reportingMigrationsThrough(t, reportingProposalMigration0044))
	if err != nil {
		t.Fatalf("fresh migrate through 0044: %v", err)
	}
	defer fresh.Close()
	assertReportingProposalTables(t, fresh, true)
	var applied int
	if err := fresh.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=44 AND name=$1`,
		reportingProposalMigration0044).Scan(&applied); err != nil {
		t.Fatalf("schema_migrations on fresh db: %v", err)
	}
	if applied != 1 {
		t.Fatalf("schema_migrations row 44 on fresh db = %d, want 1", applied)
	}
}

func TestSaveReportingProposalRequiresAuthenticatedHumanOwner(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	contentDigest := reportingProposalDigest("content:owner")
	evalID := newReportingProposalEvaluation(t, d, company, contentDigest)
	in, _ := proposalJSONInput(t, company, "owner", evalID, 0, reportingProposalDigest("baseline:owner"), nil)

	for _, tc := range []struct {
		name   string
		caller ReportingProposalCaller
		want   error
	}{
		{"anonymous", ReportingProposalCaller{}, ErrReportingProposalUnauthenticated},
		{"blank subject", ReportingProposalCaller{Authenticated: true, Kind: ReportingProposalCallerHuman}, ErrReportingProposalUnauthenticated},
		{"agent", testProposalAgent(), ErrReportingProposalOwnerRequired},
	} {
		if _, err := d.SaveReportingProposal(context.Background(), company, tc.caller, in); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err=%v, want %v", tc.name, err, tc.want)
		}
	}

	// Assertions inside the proposal JSON never become authority: caller
	// identity and approval claims are ignored, and the row starts pending.
	assertionContent := reportingProposalDigest("content:assertions")
	assertionEval := newReportingProposalEvaluation(t, d, company, assertionContent)
	in, _ = proposalJSONInput(t, company, "assertions", assertionEval, 0, reportingProposalDigest("baseline:assertions"), map[string]any{
		"owner":        "agent:planner",
		"decided_by":   "agent:planner",
		"approved":     true,
		"status":       "approved",
		"auto_approve": true,
	})
	p, err := d.SaveReportingProposal(context.Background(), company, testProposalAuthor(), in)
	if err != nil {
		t.Fatalf("owner save: %v", err)
	}
	if p.Status != ReportingProposalStatusPending || p.CreatedBy != testProposalAuthor().Subject {
		t.Fatalf("stored status/creator = %q/%q, want pending/%q", p.Status, p.CreatedBy, testProposalAuthor().Subject)
	}
	if _, err := d.DecideReportingProposal(context.Background(), company, testProposalAgent(), ReportingProposalDecisionRequest{
		ProposalID: p.ID, Action: ReportingProposalActionApprove,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalOwnerRequired) {
		t.Fatalf("agent approve err=%v, want %v", err, ErrReportingProposalOwnerRequired)
	}

	// An authenticated human who is not an explicit owner of this company is
	// denied inside the decision transaction.
	nonMember, err := d.CreateUser(NewUser{Username: fmt.Sprintf("non-owner-%d", time.Now().UnixNano()), Source: UserSourceLocal})
	if err != nil {
		t.Fatalf("create non-owner: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM users WHERE id=$1`, nonMember.ID) })
	nonOwner := ReportingProposalCaller{UserID: nonMember.ID, Subject: nonMember.Username, Kind: ReportingProposalCallerHuman, Authenticated: true}
	if _, err := d.DecideReportingProposal(context.Background(), company, nonOwner, ReportingProposalDecisionRequest{
		ProposalID: p.ID, Action: ReportingProposalActionApprove,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingOwnerNotMember) {
		t.Fatalf("non-owner approve err=%v, want %v", err, ErrReportingOwnerNotMember)
	}

	owner := newReportingProposalOwner(t, d, company)
	if _, err := d.DecideReportingProposal(context.Background(), company, owner, ReportingProposalDecisionRequest{
		ProposalID: p.ID, Action: ReportingProposalActionApprove,
	}, nil); !errors.Is(err, ErrReportingProposalEligibilityRequired) {
		t.Fatalf("nil callback err=%v, want %v", err, ErrReportingProposalEligibilityRequired)
	}
	got, err := d.GetReportingProposal(context.Background(), company, p.ID)
	if err != nil || got == nil || got.Status != ReportingProposalStatusPending {
		t.Fatalf("proposal after refused decisions = %+v err=%v, want pending", got, err)
	}
}

func TestReportingProposalCompanyScope(t *testing.T) {
	d := openReportingProposalDB(t)
	companyA := newReportingProposalCompany(t, d)
	companyB := newReportingProposalCompany(t, d)

	// JSON company_id must equal the explicit company argument.
	contentDigestB := reportingProposalDigest("content:scope-b")
	evalB := newReportingProposalEvaluation(t, d, companyB, contentDigestB)
	inB, _ := proposalJSONInput(t, companyB, "scope-b", evalB, 0, reportingProposalDigest("baseline:scope-b"), nil)
	if _, err := d.SaveReportingProposal(context.Background(), companyA, testProposalAuthor(), inB); !errors.Is(err, ErrReportingProposalCrossCompany) {
		t.Fatalf("cross-company JSON err=%v, want %v", err, ErrReportingProposalCrossCompany)
	}

	// An evaluation from another company is refused even when the JSON claims A.
	contentDigestA := reportingProposalDigest("content:scope-a")
	evalBForA := newReportingProposalEvaluation(t, d, companyB, contentDigestA)
	inA, _ := proposalJSONInput(t, companyA, "scope-a", evalBForA, 0, reportingProposalDigest("baseline:scope-a"), nil)
	if _, err := d.SaveReportingProposal(context.Background(), companyA, testProposalAuthor(), inA); !errors.Is(err, ErrReportingProposalCrossCompany) {
		t.Fatalf("cross-company evaluation err=%v, want %v", err, ErrReportingProposalCrossCompany)
	}

	pA := saveReportingProposalForTest(t, d, companyA, "own-a", nil)
	pB := saveReportingProposalForTest(t, d, companyB, "own-b", nil)

	if _, err := d.GetReportingProposal(context.Background(), companyA, pB.ID); !errors.Is(err, ErrReportingProposalCrossCompany) {
		t.Fatalf("Get cross-company err=%v, want %v", err, ErrReportingProposalCrossCompany)
	}
	listA, err := d.ListReportingProposals(context.Background(), companyA)
	if err != nil {
		t.Fatal(err)
	}
	if len(listA) != 1 || listA[0].ID != pA.ID {
		t.Fatalf("List(A) = %+v, want only %d", listA, pA.ID)
	}

	// A rollback target in another company is refused at save time.
	baseB := saveReportingProposalForTest(t, d, companyB, "base-b", nil)
	approveProposalForTest(t, d, companyB, baseB, nil)
	contentDigestA2 := reportingProposalDigest("content:rollback-cross")
	evalA2 := newReportingProposalEvaluation(t, d, companyA, contentDigestA2)
	crossIn, _ := proposalJSONInput(t, companyA, "rollback-cross", evalA2, baseB.ID, baseB.ContentDigest, nil)
	if _, err := d.SaveReportingProposal(context.Background(), companyA, testProposalAuthor(), crossIn); !errors.Is(err, ErrReportingProposalCrossCompany) {
		t.Fatalf("cross-company rollback target err=%v, want %v", err, ErrReportingProposalCrossCompany)
	}
}

func TestReportingProposalImmutableAndTamperDetection(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	p := saveReportingProposalForTest(t, d, company, "immutable", nil)

	// The database rejects an out-of-band content edit.
	_, err := d.Exec(`UPDATE reporting_proposals SET proposal_json = proposal_json || ' ' WHERE id=$1`, p.ID)
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("UPDATE proposal_json err=%v, want immutable rejection", err)
	}

	// Simulate a tamperer who disabled the guard: the storage digest still
	// catches the changed bytes on read.
	if _, err := d.Exec(`ALTER TABLE reporting_proposals DISABLE TRIGGER trg_reporting_proposals_immutable`); err != nil {
		t.Fatalf("disable trigger: %v", err)
	}
	if _, err := d.Exec(`UPDATE reporting_proposals SET proposal_json = replace(proposal_json, 'reason immutable', 'reason tampered') WHERE id=$1`, p.ID); err != nil {
		t.Fatalf("tamper row: %v", err)
	}
	if _, err := d.Exec(`ALTER TABLE reporting_proposals ENABLE TRIGGER trg_reporting_proposals_immutable`); err != nil {
		t.Fatalf("enable trigger: %v", err)
	}
	if _, err := d.GetReportingProposal(context.Background(), company, p.ID); !errors.Is(err, ErrReportingProposalTampered) {
		t.Fatalf("Get tampered err=%v, want %v", err, ErrReportingProposalTampered)
	}
	if _, err := d.ListReportingProposals(context.Background(), company); !errors.Is(err, ErrReportingProposalTampered) {
		t.Fatalf("List tampered err=%v, want %v", err, ErrReportingProposalTampered)
	}

	// A current pointer cannot name an unapproved proposal or a wrong digest.
	base := saveReportingProposalForTest(t, d, company, "guard-base", nil)
	if _, err := d.Exec(`INSERT INTO reporting_proposal_current (company_id, proposal_id, proposal_digest, updated_by)
		VALUES ($1,$2,$3,'owner')`, company, base.ID, base.ProposalDigest); err == nil || !strings.Contains(err.Error(), "unapproved") {
		t.Fatalf("pointer to pending err=%v, want unapproved rejection", err)
	}
	approveProposalForTest(t, d, company, base, nil)
	_, err = d.Exec(`UPDATE reporting_proposal_current SET proposal_digest=$1 WHERE company_id=$2`,
		reportingProposalDigest("wrong"), company)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("pointer digest update err=%v, want guard rejection", err)
	}

	// Decisions are append-only.
	var decisionID int64
	if err := d.QueryRow(`SELECT id FROM reporting_proposal_decisions WHERE company_id=$1 ORDER BY id LIMIT 1`, company).Scan(&decisionID); err != nil {
		t.Fatalf("decision id: %v", err)
	}
	_, err = d.Exec(`UPDATE reporting_proposal_decisions SET reason='rewritten' WHERE id=$1`, decisionID)
	if err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("decision update err=%v, want append-only rejection", err)
	}
}

func TestReportingProposalApproveAndRollback(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	ctx := context.Background()

	base := saveReportingProposalForTest(t, d, company, "chain-1", nil)
	owner := newReportingProposalOwner(t, d, company)
	dec1 := approveProposalForTest(t, d, company, base, nil)
	if dec1.PreviousCurrentID != 0 || dec1.ResultingCurrentID != base.ID {
		t.Fatalf("approve base decision = %+v", dec1)
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != base.ID {
		t.Fatalf("current after base = %+v err=%v", current, err)
	}

	second := saveReportingProposalForTest(t, d, company, "chain-2", base)
	// A branch also based on base: it becomes stale once second is current.
	staleBranch := saveReportingProposalForTest(t, d, company, "chain-branch", base)

	// Stale pointers fail: zero expectation and a wrong digest.
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: second.ID, Action: ReportingProposalActionApprove,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalStalePointer) {
		t.Fatalf("stale zero err=%v, want %v", err, ErrReportingProposalStalePointer)
	}
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: second.ID, Action: ReportingProposalActionApprove,
		ExpectedCurrentID: base.ID, ExpectedCurrentDigest: reportingProposalDigest("wrong"),
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalStalePointer) {
		t.Fatalf("stale digest err=%v, want %v", err, ErrReportingProposalStalePointer)
	}

	approveProposalForTest(t, d, company, second, base)
	third := saveReportingProposalForTest(t, d, company, "chain-3", second)

	// A proposal based on an older revision cannot be approved against the new
	// current revision: that would fork the active line silently.
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: staleBranch.ID, Action: ReportingProposalActionApprove,
		ExpectedCurrentID: second.ID, ExpectedCurrentDigest: second.ProposalDigest,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalRollbackMismatch) {
		t.Fatalf("wrong basis err=%v, want %v", err, ErrReportingProposalRollbackMismatch)
	}
	if got, _ := d.GetReportingProposal(ctx, company, staleBranch.ID); got.Status != ReportingProposalStatusPending {
		t.Fatalf("stale branch status after refused approval = %q", got.Status)
	}

	dec3 := approveProposalForTest(t, d, company, third, second)
	if dec3.PreviousCurrentID != second.ID || dec3.ResultingCurrentID != third.ID {
		t.Fatalf("approve third decision = %+v", dec3)
	}

	// Rollback restores the active revision's one-step target only.
	rollback := func(target *ReportingProposal, expected *ReportingProposal) (*ReportingProposalDecision, error) {
		return d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
			ProposalID: target.ID, Action: ReportingProposalActionRollback,
			ExpectedCurrentID: expected.ID, ExpectedCurrentDigest: expected.ProposalDigest,
			Reason: "restore known-good revision",
		}, allowProposalEligibility)
	}
	if _, err := rollback(base, third); !errors.Is(err, ErrReportingProposalRollbackUnavailable) {
		t.Fatalf("skip-level rollback err=%v, want %v", err, ErrReportingProposalRollbackUnavailable)
	}
	dec4, err := rollback(second, third)
	if err != nil {
		t.Fatalf("rollback to second: %v", err)
	}
	if dec4.PreviousCurrentID != third.ID || dec4.ResultingCurrentID != second.ID || dec4.DecidedBy != owner.Subject {
		t.Fatalf("rollback decision = %+v", dec4)
	}
	current, err = d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || current.ID != second.ID {
		t.Fatalf("current after rollback = %+v err=%v", current, err)
	}
	// The rolled-back-from revision keeps its approval; history is retained.
	if got, _ := d.GetReportingProposal(ctx, company, third.ID); got.Status != ReportingProposalStatusApproved {
		t.Fatalf("third status after rollback = %q, want approved", got.Status)
	}
	if _, err := rollback(second, second); !errors.Is(err, ErrReportingProposalRollbackUnavailable) {
		t.Fatalf("self/not-target rollback err=%v, want %v", err, ErrReportingProposalRollbackUnavailable)
	}
	if _, err := rollback(base, second); err != nil {
		t.Fatalf("rollback to base: %v", err)
	}

	var decisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1`, company).Scan(&decisions); err != nil {
		t.Fatal(err)
	}
	if decisions != 5 { // base, second, third approvals + two successful rollbacks
		t.Fatalf("decision count = %d, want 5", decisions)
	}
}

func TestReportingProposalRollbackRejectsNeverApprovedTarget(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	ctx := context.Background()

	base := saveReportingProposalForTest(t, d, company, "never-1", nil)
	owner := newReportingProposalOwner(t, d, company)
	approveProposalForTest(t, d, company, base, nil)
	pending := saveReportingProposalForTest(t, d, company, "never-2", base)

	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: pending.ID, Action: ReportingProposalActionRollback,
		ExpectedCurrentID: base.ID, ExpectedCurrentDigest: base.ProposalDigest,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalNotApproved) {
		t.Fatalf("never-approved rollback err=%v, want %v", err, ErrReportingProposalNotApproved)
	}
	if current, _ := d.CurrentReportingProposal(ctx, company); current == nil || current.ID != base.ID {
		t.Fatalf("pointer changed after refused rollback: %+v", current)
	}

	// Rejecting is allowed without the eligibility callback and never moves the
	// pointer, but still writes an audit row.
	dec, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: pending.ID, Action: ReportingProposalActionReject,
		ExpectedCurrentID: base.ID, ExpectedCurrentDigest: base.ProposalDigest,
		Reason: "not useful",
	}, nil)
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if dec.PreviousCurrentID != base.ID || dec.ResultingCurrentID != base.ID {
		t.Fatalf("reject decision = %+v", dec)
	}
	if got, _ := d.GetReportingProposal(ctx, company, pending.ID); got.Status != ReportingProposalStatusRejected {
		t.Fatalf("rejected status = %q", got.Status)
	}
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: pending.ID, Action: ReportingProposalActionApprove,
		ExpectedCurrentID: base.ID, ExpectedCurrentDigest: base.ProposalDigest,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalNotPending) {
		t.Fatalf("approve rejected err=%v, want %v", err, ErrReportingProposalNotPending)
	}
}

func TestReportingProposalEligibilityFailureIsAtomic(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	ctx := context.Background()

	base := saveReportingProposalForTest(t, d, company, "elig-1", nil)
	owner := newReportingProposalOwner(t, d, company)
	approveProposalForTest(t, d, company, base, nil)
	second := saveReportingProposalForTest(t, d, company, "elig-2", base)

	wantErr := errors.New("eligibility rejected")
	rejectEligibility := func(context.Context, *sql.Tx, ReportingProposalEligibility) error {
		return wantErr
	}
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: second.ID, Action: ReportingProposalActionApprove,
		ExpectedCurrentID: base.ID, ExpectedCurrentDigest: base.ProposalDigest,
	}, rejectEligibility); !errors.Is(err, wantErr) {
		t.Fatalf("callback error = %v, want %v", err, wantErr)
	}
	if got, _ := d.GetReportingProposal(ctx, company, second.ID); got.Status != ReportingProposalStatusPending {
		t.Fatalf("second status = %q after failed activation, want pending", got.Status)
	}
	if current, _ := d.CurrentReportingProposal(ctx, company); current == nil || current.ID != base.ID {
		t.Fatalf("pointer moved after failed activation: %+v", current)
	}
	var failedDecisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE proposal_id=$1`, second.ID).Scan(&failedDecisions); err != nil {
		t.Fatal(err)
	}
	if failedDecisions != 0 {
		t.Fatalf("failed activation wrote %d decisions", failedDecisions)
	}

	approveProposalForTest(t, d, company, second, base)
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: base.ID, Action: ReportingProposalActionRollback,
		ExpectedCurrentID: second.ID, ExpectedCurrentDigest: second.ProposalDigest,
	}, rejectEligibility); !errors.Is(err, wantErr) {
		t.Fatalf("rollback callback error = %v, want %v", err, wantErr)
	}
	if current, _ := d.CurrentReportingProposal(ctx, company); current == nil || current.ID != second.ID {
		t.Fatalf("pointer moved after failed rollback: %+v", current)
	}
}

func TestReportingProposalConcurrentApprovalsDoNotOverwrite(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	ctx := context.Background()

	base := saveReportingProposalForTest(t, d, company, "race-1", nil)
	owner := newReportingProposalOwner(t, d, company)
	approveProposalForTest(t, d, company, base, nil)
	second := saveReportingProposalForTest(t, d, company, "race-2", base)
	third := saveReportingProposalForTest(t, d, company, "race-3", base)

	req := func(p *ReportingProposal) ReportingProposalDecisionRequest {
		return ReportingProposalDecisionRequest{
			ProposalID: p.ID, Action: ReportingProposalActionApprove,
			ExpectedCurrentID: base.ID, ExpectedCurrentDigest: base.ProposalDigest,
		}
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, p := range []*ReportingProposal{second, third} {
		wg.Add(1)
		go func(p *ReportingProposal) {
			defer wg.Done()
			<-start
			_, err := d.DecideReportingProposal(ctx, company, owner, req(p), allowProposalEligibility)
			errs <- err
		}(p)
	}
	close(start)
	wg.Wait()
	close(errs)

	var successes, stale int
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrReportingProposalStalePointer):
			stale++
		default:
			t.Fatalf("unexpected concurrent decision error: %v", err)
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("concurrent approvals successes=%d stale=%d, want 1/1", successes, stale)
	}
	var decisions int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposal_decisions WHERE company_id=$1 AND action='approve' AND proposal_id <> $2`,
		company, base.ID).Scan(&decisions); err != nil {
		t.Fatal(err)
	}
	if decisions != 1 {
		t.Fatalf("concurrent approvals wrote %d decisions, want 1", decisions)
	}
	current, err := d.CurrentReportingProposal(ctx, company)
	if err != nil || current == nil || (current.ID != second.ID && current.ID != third.ID) {
		t.Fatalf("current after race = %+v err=%v", current, err)
	}

	// The loser was based on the old pointer, so approving it against the new
	// current revision would fork; the owner rejects it instead.
	loser := second
	if current.ID == second.ID {
		loser = third
	}
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: loser.ID, Action: ReportingProposalActionApprove,
		ExpectedCurrentID: current.ID, ExpectedCurrentDigest: current.ProposalDigest,
	}, allowProposalEligibility); !errors.Is(err, ErrReportingProposalRollbackMismatch) {
		t.Fatalf("stale loser approve err=%v, want %v", err, ErrReportingProposalRollbackMismatch)
	}
	if _, err := d.DecideReportingProposal(ctx, company, owner, ReportingProposalDecisionRequest{
		ProposalID: loser.ID, Action: ReportingProposalActionReject,
		ExpectedCurrentID: current.ID, ExpectedCurrentDigest: current.ProposalDigest,
		Reason: "superseded by the winning concurrent revision",
	}, nil); err != nil {
		t.Fatalf("reject stale loser: %v", err)
	}
	if got, _ := d.GetReportingProposal(ctx, company, loser.ID); got.Status != ReportingProposalStatusRejected {
		t.Fatalf("loser status = %q, want rejected", got.Status)
	}
	if after, _ := d.CurrentReportingProposal(ctx, company); after == nil || after.ID != current.ID {
		t.Fatalf("current changed after rejecting the loser: %+v", after)
	}
}

func TestReportingProposalSaveIsIdempotentAndConflicts(t *testing.T) {
	d := openReportingProposalDB(t)
	company := newReportingProposalCompany(t, d)
	ctx := context.Background()
	contentDigest := reportingProposalDigest("content:idem")
	evalID := newReportingProposalEvaluation(t, d, company, contentDigest)
	in, _ := proposalJSONInput(t, company, "idem", evalID, 0, reportingProposalDigest("baseline:idem"), nil)

	first, err := d.SaveReportingProposal(ctx, company, testProposalAuthor(), in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.SaveReportingProposal(ctx, company, testProposalAuthor(), in)
	if err != nil {
		t.Fatalf("idempotent save: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("idempotent save ids = %d and %d", first.ID, second.ID)
	}

	// Same proposal identity/digest with different JSON is a conflict, never a
	// silent overwrite.
	conflict := in
	conflict.ProposalJSON = []byte(strings.Replace(string(in.ProposalJSON), "reason idem", "reason different", 1))
	if _, err := d.SaveReportingProposal(ctx, company, testProposalAuthor(), conflict); !errors.Is(err, ErrReportingProposalConflict) {
		t.Fatalf("conflicting save err=%v, want %v", err, ErrReportingProposalConflict)
	}
	var rows int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_proposals WHERE company_id=$1`, company).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}
}
