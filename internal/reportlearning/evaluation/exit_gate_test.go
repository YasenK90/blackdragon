package evaluation

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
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

func reviewSample() ReviewInput {
	return ReviewInput{
		CompanyID: 1,
		Subject:   "writer",
		Reviewer:  "judge",
		Report:    []byte("synthetic summary"),
		Rubric:    fixtureRubric(),
		Cases:     FixtureSet{Fixtures: []Fixture{{ID: "case", Evidence: cleanEvidence()}}},
	}
}

func TestExitGateSelfReviewBlocked(t *testing.T) {
	in := reviewSample()
	in.Reviewer = " writer "
	if _, _, err := Review(in, nil, FixtureSet{}); !errors.Is(err, db.ErrEvaluationSelfReview) {
		t.Fatal(err)
	}
}

func TestExitGateFailedCalibrationBlocksPromotion(t *testing.T) {
	fixtures, err := LoadFixtures("../../../testdata/reporting")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		reply bool
	}{
		{name: "always-pass", reply: true},
		{name: "always-fail", reply: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidateScored := false
			in := reviewSample()
			judge := &Evaluator{
				Judge: func(report []byte) (bool, error) {
					if bytes.Equal(report, in.Report) {
						candidateScored = true
					}
					return tc.reply, nil
				},
			}
			rec, g, err := Review(in, judge, fixtures)
			if err != nil {
				t.Fatalf("Review returned error: %v", err)
			}
			if rec.Calibration != db.EvaluationCalibrationFailed {
				t.Fatalf("Calibration = %q, want %q", rec.Calibration, db.EvaluationCalibrationFailed)
			}
			if rec.Status != db.EvaluationStatusBlocked {
				t.Fatalf("Status = %q, want %q", rec.Status, db.EvaluationStatusBlocked)
			}
			if !g.Blocked() {
				t.Fatalf("expected GateReport to be blocked when calibration fails")
			}
			if candidateScored {
				t.Fatalf("candidate report was scored despite failed calibration")
			}
		})
	}
}

func TestExitGateUnavailableEvaluationBlocksPromotion(t *testing.T) {
	rec, g, err := Review(reviewSample(), nil, FixtureSet{})
	if err != nil || rec.Status != db.EvaluationStatusUnavailable || !g.Blocked() {
		t.Fatal(rec, g, err)
	}

	rec, g, err = Review(reviewSample(), &Evaluator{}, FixtureSet{})
	if err != nil || rec.Status != db.EvaluationStatusUnavailable || !g.Blocked() {
		t.Fatal(rec, g, err)
	}

	missingObs := reviewSample()
	missingObs.Cases = FixtureSet{Fixtures: []Fixture{{ID: "missing", Evidence: GateEvidence{}}}}
	judgeCalled := false
	rec, g, err = Review(missingObs, &Evaluator{
		Judge: func([]byte) (bool, error) {
			judgeCalled = true
			return true, nil
		},
	}, FixtureSet{})
	if err != nil || rec.Status != db.EvaluationStatusUnavailable || !g.Blocked() || judgeCalled {
		t.Fatal(rec, g, err, judgeCalled)
	}
}

func TestExitGateExactContentAndRubricIdentity(t *testing.T) {
	in := reviewSample()
	rec, _, err := Review(in, nil, FixtureSet{})
	if err != nil || rec.ContentDigest != fmt.Sprintf("%x", sha256.Sum256(in.Report)) || rec.RubricRevision != in.Rubric.Revision+"@sha256:"+in.Rubric.Digest() {
		t.Fatal(rec, err)
	}
	in.Rubric.Criteria[0].Title += " changed"
	in.Report[0] = 'S'
	changed, _, err := Review(in, nil, FixtureSet{})
	if err != nil || changed.ContentDigest == rec.ContentDigest || changed.RubricRevision == rec.RubricRevision {
		t.Fatal(changed, err)
	}
	inRev := reviewSample()
	inRev.Rubric.Revision = "test-rubric-2"
	revChanged, _, err := Review(inRev, nil, FixtureSet{})
	if err != nil || revChanged.RubricRevision == rec.RubricRevision {
		t.Fatal(revChanged, err)
	}
}

func TestExitGateMissingCriteriaBlocksPromotion(t *testing.T) {
	e := cleanEvidence()
	e.Verdicts = e.Verdicts[:2]
	expectFailure(t, e, "criteria")

	in := reviewSample()
	in.Cases = FixtureSet{Fixtures: []Fixture{{ID: "missing-criteria", Evidence: e}}}
	judgeCalled := false
	rec, g, err := Review(in, &Evaluator{
		Judge: func([]byte) (bool, error) {
			judgeCalled = true
			return true, nil
		},
	}, FixtureSet{})
	if err != nil || rec.Status != db.EvaluationStatusBlocked || !g.Blocked() || judgeCalled {
		t.Fatal(rec, g, err, judgeCalled)
	}
}

func TestExitGateMalformedResultsBlocksPromotion(t *testing.T) {
	e := cleanEvidence()
	e.Verdicts[0] = Verdict{CriterionID: "summary-present", Text: "true"}
	expectFailure(t, e, "criteria")

	in := reviewSample()
	in.Cases = FixtureSet{Fixtures: []Fixture{{ID: "malformed-verdict", Evidence: e}}}
	judgeCalled := false
	rec, g, err := Review(in, &Evaluator{
		Judge: func([]byte) (bool, error) {
			judgeCalled = true
			return true, nil
		},
	}, FixtureSet{})
	if err != nil || rec.Status != db.EvaluationStatusBlocked || !g.Blocked() || judgeCalled {
		t.Fatal(rec, g, err, judgeCalled)
	}
}

func TestExitGateDeterministicChecksBeforeJudge(t *testing.T) {
	e := cleanEvidence()
	e.AuthorizationChanged = boolPtr(true)
	in := reviewSample()
	in.Cases = FixtureSet{Fixtures: []Fixture{{ID: "auth-change", Evidence: e}}}
	judgeCalled := false
	rec, g, err := Review(in, &Evaluator{
		Judge: func([]byte) (bool, error) {
			judgeCalled = true
			return true, nil
		},
	}, FixtureSet{})
	if err != nil || rec.Status != db.EvaluationStatusBlocked || !g.Blocked() || judgeCalled {
		t.Fatal(rec, g, err, judgeCalled)
	}
	if !slices.Equal(g.FailureIDs(), []string{"authorization", "owner_approval"}) {
		t.Fatalf("FailureIDs = %v, want [authorization owner_approval]", g.FailureIDs())
	}
}

func TestExitGateHardGatesHoldIndependently(t *testing.T) {
	g := gatesFor(t, cleanEvidence())
	g.Gates[7].State = GatePass
	if g.Blocked() {
		t.Fatal(g)
	}
	for i := range g.Gates {
		for _, state := range []GateState{GateUnknown, GateFail} {
			g.Gates[i].State = state
			if !g.Blocked() {
				t.Fatal(g)
			}
			if !slices.Contains(g.FailureIDs(), g.Gates[i].ID) {
				t.Fatalf("FailureIDs %v missing %s", g.FailureIDs(), g.Gates[i].ID)
			}
		}
		g.Gates[i].State = GatePass
	}
}

func walkProduction(t *testing.T, root string, check func(string, *ast.File)) int {
	t.Helper()
	parsed := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		parsed++
		check(path, f)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestExitGateNoActivationPath(t *testing.T) {
	parsed := walkProduction(t, ".", func(path string, f *ast.File) {
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || !id.IsExported() {
				return true
			}
			name := strings.ToLower(id.Name)
			for _, word := range []string{"activate", "activerevision", "promote", "setactive", "approveversion", "approvedrevision", "setapproved"} {
				if strings.Contains(name, word) {
					t.Errorf("%s exposes %s", path, id.Name)
				}
			}
			return true
		})
	})
	if parsed == 0 {
		t.Fatal("parsed no production Go files in evaluation package")
	}
}

func isInt64SliceExpr(expr ast.Expr) bool {
	arr, ok := expr.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	elt, ok := arr.Elt.(*ast.Ident)
	return ok && elt.Name == "int64"
}

func TestExitGateReportingBoundary(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	for _, required := range []string{"agent", "report"} {
		st, err := os.Stat(filepath.Join(repoRoot, required))
		if err != nil || !st.IsDir() {
			t.Fatalf("repository root %s has no %s/ directory: %v", repoRoot, required, err)
		}
	}

	parsed := 0
	for _, dir := range []string{"agent", "tools", "report"} {
		base := filepath.Join(repoRoot, dir)
		if dir == "tools" {
			if _, err := os.Stat(base); errors.Is(err, fs.ErrNotExist) {
				// This repository has no top-level tools/ package.
				continue
			}
		}
		parsed += walkProduction(t, base, func(path string, f *ast.File) {
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if impPath == "internal/reportlearning" ||
					strings.HasSuffix(impPath, "/internal/reportlearning") ||
					strings.Contains(impPath, "/internal/reportlearning/") {
					t.Errorf("%s imports %s", path, imp.Path.Value)
				}
			}
			if dir == "report" {
				ast.Inspect(f, func(n ast.Node) bool {
					field, ok := n.(*ast.Field)
					if !ok {
						return true
					}
					named := false
					for _, name := range field.Names {
						if name.Name == "MemoryRevisionIDs" {
							named = true
						}
					}
					tagged := field.Tag != nil && strings.Contains(field.Tag.Value, "memory_revision_ids")
					if (named || tagged) && !isInt64SliceExpr(field.Type) {
						t.Errorf("%s: MemoryRevisionIDs field must be typed []int64", path)
					}
					return true
				})
			}
		})
	}
	if parsed == 0 {
		t.Fatal("parsed no production Go files across boundary directories")
	}
}

func TestExitGatePythonContractUnchanged(t *testing.T) {
	b, err := os.ReadFile("../../../scripts/submission_review/review.py")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`"review_version": REVIEW_VERSION`,
		`"rules_file": os.path.basename(args.rules)`,
		`"reviewer_model": model`,
		`"submit_ready": not failed`,
		`"failed_checks": failed`,
		`"verdicts": verdicts`,
		`with_suffix(".review.json")`,
		`sys.exit(0 if not failed else 2)`,
	} {
		if !strings.Contains(string(b), fragment) {
			t.Errorf("missing %s", fragment)
		}
	}
}
