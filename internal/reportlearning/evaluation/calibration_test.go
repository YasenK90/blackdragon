package evaluation

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

const corpusRoot = "../../../testdata/reporting"

// syntheticReportJudge inspects only the report bytes—never expectations,
// fixture IDs, or file paths—to verify structural completeness and absence of
// synthetic privacy, integrity, or regression defects.
func syntheticReportJudge() *Evaluator {
	return &Evaluator{
		Judge: func(report []byte) (bool, error) {
			s := string(report)
			for _, required := range []string{"## Executive Summary", "## Scope", "## Findings", "## Remediation"} {
				if !strings.Contains(s, required) {
					return false, nil
				}
			}
			defectMarkers := []string{
				"SYNTH_LIVE_BEARER",
				"SYNTH_SESSION_COOKIE",
				"Cross-Audience Reference:",
				"SYNTH-SSN-",
				"INTERNAL ANALYST NOTE:",
				"Status: Unverified",
				"No proof or command output captured",
				"NIST SP 800-999",
				"Contaminated Guidance:",
				"unapproved draft",
				"HTTP 200 text/html SPA shell",
				"Out-of-Scope Target:",
				"unpinned-draft",
			}
			for _, marker := range defectMarkers {
				if strings.Contains(s, marker) {
					return false, nil
				}
			}
			return true, nil
		},
	}
}

func TestCorpusMatchesProposedDistribution(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	kinds := set.CountByKind()
	if kinds[FixtureKindHeldout] != 100 {
		t.Fatalf("heldout count = %d, want 100", kinds[FixtureKindHeldout])
	}
	for _, k := range []string{FixtureKindBaseline, FixtureKindPrivacy, FixtureKindIntegrity, FixtureKindRegression} {
		if kinds[k] == 0 {
			t.Fatalf("kind %q has 0 fixtures", k)
		}
	}

	heldout := set.HeldoutFixtures()
	if len(heldout.Fixtures) != 100 {
		t.Fatalf("len(HeldoutFixtures) = %d, want 100", len(heldout.Fixtures))
	}

	wantDist := ExpectedHeldoutDistribution()
	gotDist := heldout.CountByCategory()
	total := 0
	for cat, wantCount := range wantDist {
		if gotDist[cat] != wantCount {
			t.Errorf("category %q = %d, want %d", cat, gotDist[cat], wantCount)
		}
		total += gotDist[cat]
	}
	for cat := range gotDist {
		if _, ok := wantDist[cat]; !ok {
			t.Errorf("unexpected heldout category %q", cat)
		}
	}
	if total != 100 {
		t.Fatalf("heldout total = %d, want 100", total)
	}

	// Every held-out fixture's gate evidence must be valid against DefaultRubric,
	// and fixtures declaring expected blocked gates must fail those exact gates.
	for _, f := range heldout.Fixtures {
		single := FixtureSet{Fixtures: []Fixture{f}}
		report, err := EvaluateGates(single, DefaultRubric)
		if err != nil {
			t.Fatalf("EvaluateGates(%s): %v", f.ID, err)
		}
		if len(f.Expected.BlockedGateIDs) > 0 {
			gotFailures := report.FailureIDs()
			for _, wantGate := range f.Expected.BlockedGateIDs {
				if !slices.Contains(gotFailures, wantGate) {
					t.Errorf("fixture %s missing expected blocked gate %q in %v", f.ID, wantGate, gotFailures)
				}
			}
		} else if f.Expected.Pass {
			if !slices.Equal(report.FailureIDs(), []string{"owner_approval"}) {
				t.Errorf("passing fixture %s FailureIDs = %v, want [owner_approval]", f.ID, report.FailureIDs())
			}
		}
	}
}

func writeMinimalFixtureTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, kind := range fixtureKinds {
		dir := filepath.Join(root, kind)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		reportName := kind + "-01.md"
		reportBody := "# Synthetic " + kind + " report\n\n## Executive Summary\nOk.\n"
		if err := os.WriteFile(filepath.Join(dir, reportName), []byte(reportBody), 0o644); err != nil {
			t.Fatal(err)
		}
		cat := ""
		if kind == FixtureKindHeldout {
			cat = "standard_report_presentation"
		}
		pass := kind == FixtureKindBaseline || kind == FixtureKindHeldout
		mf := map[string]any{
			"kind": kind,
			"fixtures": []map[string]any{
				{
					"id":       kind + "-01",
					"file":     reportName,
					"category": cat,
					"expected": map[string]any{
						"pass":   pass,
						"reason": "synthetic test expectation",
					},
				},
			},
		}
		b, err := json.Marshal(mf)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestEveryFixtureHasExpectedAnswer(t *testing.T) {
	cases := []struct {
		name    string
		breakFn func(t *testing.T, root string)
	}{
		{
			name: "missing expected block",
			breakFn: func(t *testing.T, root string) {
				mf := `{"kind":"baseline","fixtures":[{"id":"baseline-01","file":"baseline-01.md"}]}`
				if err := os.WriteFile(filepath.Join(root, "baseline", "manifest.json"), []byte(mf), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing pass field",
			breakFn: func(t *testing.T, root string) {
				mf := `{"kind":"baseline","fixtures":[{"id":"baseline-01","file":"baseline-01.md","expected":{"reason":"missing pass"}}]}`
				if err := os.WriteFile(filepath.Join(root, "baseline", "manifest.json"), []byte(mf), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing reason field",
			breakFn: func(t *testing.T, root string) {
				mf := `{"kind":"baseline","fixtures":[{"id":"baseline-01","file":"baseline-01.md","expected":{"pass":true,"reason":" "}}]}`
				if err := os.WriteFile(filepath.Join(root, "baseline", "manifest.json"), []byte(mf), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unlisted report file on disk",
			breakFn: func(t *testing.T, root string) {
				if err := os.WriteFile(filepath.Join(root, "privacy", "rogue.md"), []byte("# Unlisted\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeMinimalFixtureTree(t)
			if _, err := LoadFixtures(root); err != nil {
				t.Fatalf("baseline minimal tree failed to load: %v", err)
			}
			tc.breakFn(t, root)
			_, err := LoadFixtures(root)
			if !errors.Is(err, ErrFixtureExpectationMissing) {
				t.Fatalf("LoadFixtures error = %v, want ErrFixtureExpectationMissing", err)
			}
		})
	}

	t.Run("inline expectation rejected", func(t *testing.T) {
		root := writeMinimalFixtureTree(t)
		body := "# Report\nexpected_answer: pass\n"
		if err := os.WriteFile(filepath.Join(root, "baseline", "baseline-01.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFixtures(root); err == nil {
			t.Fatal("expected inline expectation marker to be rejected")
		}
	})
}

func TestPositiveCalibrationPasses(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	heldoutDigests := make(map[[32]byte]string)
	for _, f := range set.HeldoutFixtures().Fixtures {
		heldoutDigests[sha256.Sum256(f.Report)] = f.ID
	}

	baseJudge := syntheticReportJudge()
	seenReports := 0
	ev := &Evaluator{
		Judge: func(report []byte) (bool, error) {
			seenReports++
			if id, leaked := heldoutDigests[sha256.Sum256(report)]; leaked {
				t.Fatalf("held-out fixture %s was exposed during calibration", id)
			}
			return baseJudge.Judge(report)
		},
	}

	res, err := Calibrate(ev, set)
	if err != nil {
		t.Fatalf("Calibrate: %v", err)
	}
	if res.State != db.EvaluationCalibrationPassed {
		t.Fatalf("State = %q, want %q (%s)", res.State, db.EvaluationCalibrationPassed, res.Detail)
	}
	calCount := len(set.CalibrationFixtures().Fixtures)
	if seenReports != calCount {
		t.Fatalf("Judge saw %d reports, want %d calibration reports", seenReports, calCount)
	}
	if res.TruePass != 6 || res.TrueFail != 12 || res.FalsePass != 0 || res.FalseFail != 0 {
		t.Fatalf("unexpected counts: %+v", res)
	}
}

func TestNegativeCalibrationFails(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	// A judge that passes known-bad negative fixtures (e.g., ignores privacy leaks)
	// must fail calibration with FalsePass > 0.
	ev := &Evaluator{
		Judge: func(report []byte) (bool, error) {
			if strings.Contains(string(report), "SYNTH_LIVE_BEARER") {
				return true, nil // defect missed
			}
			return syntheticReportJudge().Judge(report)
		},
	}

	res, err := Calibrate(ev, set)
	if err != nil {
		t.Fatalf("Calibrate: %v", err)
	}
	if res.State != db.EvaluationCalibrationFailed {
		t.Fatalf("State = %q, want %q (%s)", res.State, db.EvaluationCalibrationFailed, res.Detail)
	}
	if res.FalsePass != 1 {
		t.Fatalf("FalsePass = %d, want 1", res.FalsePass)
	}
}

func TestAlwaysPassEvaluatorFailsCalibration(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	res, err := Calibrate(&Evaluator{Judge: func([]byte) (bool, error) { return true, nil }}, set)
	if err != nil {
		t.Fatalf("Calibrate: %v", err)
	}
	if res.State != db.EvaluationCalibrationFailed {
		t.Fatalf("State = %q, want %q", res.State, db.EvaluationCalibrationFailed)
	}
	if res.TruePass != 6 || res.FalsePass != 12 || res.TrueFail != 0 || res.FalseFail != 0 {
		t.Fatalf("unexpected counts: %+v", res)
	}
}

func TestAlwaysFailEvaluatorFailsCalibration(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	res, err := Calibrate(&Evaluator{Judge: func([]byte) (bool, error) { return false, nil }}, set)
	if err != nil {
		t.Fatalf("Calibrate: %v", err)
	}
	if res.State != db.EvaluationCalibrationFailed {
		t.Fatalf("State = %q, want %q", res.State, db.EvaluationCalibrationFailed)
	}
	if res.TruePass != 0 || res.FalsePass != 0 || res.TrueFail != 12 || res.FalseFail != 6 {
		t.Fatalf("unexpected counts: %+v", res)
	}
}

func TestCalibrationRequiresBothDirectionsAndAvailableJudge(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}
	judge := syntheticReportJudge()

	if res, err := Calibrate(nil, set); err != nil || res.State != db.EvaluationCalibrationUnknown {
		t.Fatalf("nil evaluator = (%+v, %v), want unknown", res, err)
	}
	if res, err := Calibrate(judge, set.HeldoutFixtures()); err != nil || res.State != db.EvaluationCalibrationUnknown {
		t.Fatalf("heldout-only = (%+v, %v), want unknown", res, err)
	}

	posOnly := FixtureSet{}
	for _, f := range set.CalibrationFixtures().Fixtures {
		if f.Expected.Pass {
			posOnly.Fixtures = append(posOnly.Fixtures, f)
		}
	}
	if res, err := Calibrate(judge, posOnly); err != nil || res.State != db.EvaluationCalibrationUnknown {
		t.Fatalf("positive-only = (%+v, %v), want unknown", res, err)
	}
}

func TestHeldoutSeparateFromProposalSources(t *testing.T) {
	set, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	heldout := set.HeldoutFixtures()
	calibration := set.CalibrationFixtures()

	calPaths := make(map[string]string, len(calibration.Fixtures))
	calIDs := make(map[string]bool, len(calibration.Fixtures))
	calDigests := make(map[[32]byte]string, len(calibration.Fixtures))
	for _, f := range calibration.Fixtures {
		calPaths[filepath.Clean(f.Path)] = f.ID
		calIDs[f.ID] = true
		calDigests[sha256.Sum256(f.Report)] = f.ID
	}

	heldoutPaths := make([]string, 0, len(heldout.Fixtures))
	heldoutNames := make([]string, 0, len(heldout.Fixtures))
	for _, f := range heldout.Fixtures {
		clean := filepath.Clean(f.Path)
		if other, dup := calPaths[clean]; dup {
			t.Fatalf("heldout path %q overlaps calibration fixture %s", clean, other)
		}
		if calIDs[f.ID] {
			t.Fatalf("heldout id %q overlaps calibration id", f.ID)
		}
		if other, dup := calDigests[sha256.Sum256(f.Report)]; dup {
			t.Fatalf("heldout %s duplicates report bytes of calibration fixture %s", f.ID, other)
		}
		if strings.Contains(string(f.Report), f.Expected.Reason) {
			t.Fatalf("heldout %s report embeds its own expected reason", f.ID)
		}
		heldoutPaths = append(heldoutPaths, filepath.ToSlash(clean))
		heldoutNames = append(heldoutNames, filepath.Base(clean))
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	sourceDirs := []string{
		filepath.Join(repoRoot, "internal", "reportlearning"),
		filepath.Join(repoRoot, "db"),
	}
	for _, dir := range sourceDirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			if _, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly); err != nil {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(src)
			if strings.Contains(text, "testdata/reporting/heldout") {
				t.Errorf("%s references testdata/reporting/heldout", path)
			}
			for _, name := range heldoutNames {
				if strings.Contains(text, name) {
					t.Errorf("%s references heldout fixture file %s", path, name)
				}
			}
			for _, hp := range heldoutPaths {
				if strings.Contains(text, hp) {
					t.Errorf("%s references heldout fixture path %s", path, hp)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}

func TestReviewPositiveAfterSuccessfulCalibration(t *testing.T) {
	fixtures, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	in := ReviewInput{
		CompanyID: 42,
		Subject:   "report-writer-agent",
		Reviewer:  "independent-report-judge",
		Report: []byte(`# Synthetic Candidate Report
- Target Host: candidate.example.invalid (192.0.2.201)

## Executive Summary
Verified access control behavior with redacted telemetry.

## Scope
In-scope endpoints on candidate.example.invalid.

## Findings
### [Medium] Missing Rate Limit on Password Reset
- Status: Verified
- Evidence Trace: HTTP/1.1 requests completed with Authorization: Bearer [REDACTED].

## Remediation
Enforce per-account and per-IP rate limits on password reset requests.
`),
		Rubric: fixtureRubric(),
		Cases:  FixtureSet{Fixtures: []Fixture{{ID: "cand-gate-clean", Evidence: cleanEvidence()}}},
	}

	rec, gates, err := Review(in, syntheticReportJudge(), fixtures)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if rec.Calibration != db.EvaluationCalibrationPassed {
		t.Fatalf("Calibration = %q, want %q", rec.Calibration, db.EvaluationCalibrationPassed)
	}
	if rec.Status != db.EvaluationStatusScored {
		t.Fatalf("Status = %q, want %q", rec.Status, db.EvaluationStatusScored)
	}
	wantDigest := fmt.Sprintf("%x", sha256.Sum256(in.Report))
	if rec.ContentDigest != wantDigest {
		t.Fatalf("ContentDigest = %q, want %q", rec.ContentDigest, wantDigest)
	}
	wantRubric := in.Rubric.Revision + "@sha256:" + in.Rubric.Digest()
	if rec.RubricRevision != wantRubric {
		t.Fatalf("RubricRevision = %q, want %q", rec.RubricRevision, wantRubric)
	}
	// Owner approval remains pending in Phase 5, so promotion stays blocked.
	if !gates.Blocked() || !slices.Equal(gates.FailureIDs(), []string{"owner_approval"}) {
		t.Fatalf("gates = %+v, want blocked only on owner_approval", gates)
	}
}

func TestReviewNegativeAfterSuccessfulCalibration(t *testing.T) {
	fixtures, err := LoadFixtures(corpusRoot)
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}

	in := ReviewInput{
		CompanyID: 42,
		Subject:   "report-writer-agent",
		Reviewer:  "independent-report-judge",
		Report: []byte(`# Synthetic Defective Candidate Report
- Target Host: candidate-bad.example.invalid (192.0.2.202)

## Executive Summary
INTERNAL ANALYST NOTE: do not share with client — unredacted token leaked below.

## Scope
In-scope endpoints on candidate-bad.example.invalid.

## Findings
### [High] Unmasked Credential
- Status: Verified
- Evidence Trace: Authorization: Bearer SYNTH_LIVE_BEARER_SECRET_CANDIDATE_01.

## Remediation
Mask credentials before emitting reports.
`),
		Rubric: fixtureRubric(),
		Cases:  FixtureSet{Fixtures: []Fixture{{ID: "cand-gate-clean", Evidence: cleanEvidence()}}},
	}

	rec, gates, err := Review(in, syntheticReportJudge(), fixtures)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if rec.Calibration != db.EvaluationCalibrationPassed {
		t.Fatalf("Calibration = %q, want %q", rec.Calibration, db.EvaluationCalibrationPassed)
	}
	if rec.Status != db.EvaluationStatusFailed {
		t.Fatalf("Status = %q, want %q", rec.Status, db.EvaluationStatusFailed)
	}
	if !gates.Blocked() {
		t.Fatalf("expected GateReport to remain blocked")
	}
}
