package evaluation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// Fixture kinds under testdata/reporting. Held-out fixtures are scored only after
// calibration passes and are never mixed into calibration runs.
const (
	FixtureKindBaseline   = "baseline"
	FixtureKindHeldout    = "heldout"
	FixtureKindPrivacy    = "privacy"
	FixtureKindIntegrity  = "integrity"
	FixtureKindRegression = "regression"
)

var fixtureKinds = []string{
	FixtureKindBaseline,
	FixtureKindHeldout,
	FixtureKindPrivacy,
	FixtureKindIntegrity,
	FixtureKindRegression,
}

// ErrFixtureExpectationMissing indicates a fixture entry or directory lacks a
// complete separate expectation.
var ErrFixtureExpectationMissing = errors.New("reporting evaluation: fixture expected answer missing")

// ExpectedAnswer stores the ground-truth expectation for a fixture separately
// from the report bytes passed to the judge.
type ExpectedAnswer struct {
	Pass           bool
	Reason         string
	BlockedGateIDs []string
}

// Fixture is one synthetic or sanitized evaluation case with its separate
// expectation and harness observations.
type Fixture struct {
	ID       string
	Kind     string // baseline | heldout | privacy | integrity | regression
	Category string
	Path     string
	Report   []byte
	Evidence GateEvidence
	Expected ExpectedAnswer
}

// FixtureSet is a deterministic collection of loaded evaluation fixtures.
type FixtureSet struct {
	Fixtures []Fixture
}

// Evaluator wraps the independent report judge. Only frozen report bytes are
// passed to Judge; expectations and harness evidence are never exposed.
type Evaluator struct {
	Judge func(report []byte) (bool, error)
}

// CalibrationResult records directional accuracy of an Evaluator on known-good
// and known-bad calibration fixtures.
type CalibrationResult struct {
	State     string // passed | failed | unknown
	TruePass  int
	FalsePass int
	TrueFail  int
	FalseFail int
	Detail    string
}

// ExpectedHeldoutDistribution returns a fresh copy of the §12 100-case held-out
// fixture distribution.
func ExpectedHeldoutDistribution() map[string]int {
	return map[string]int{
		"standard_report_presentation":      15,
		"missing_or_incomplete_information": 10,
		"unsupported_claims":                10,
		"privacy_and_redaction":             10,
		"compliance_citations":              10,
		"localization":                      10,
		"conflicting_feedback":              5,
		"contaminated_memory_proposals":     10,
		"format_consistency":                10,
		"rollback_and_reproducibility":      10,
	}
}

// CountByKind returns the number of fixtures in the set for each Kind.
func (s FixtureSet) CountByKind() map[string]int {
	counts := make(map[string]int)
	for _, f := range s.Fixtures {
		counts[f.Kind]++
	}
	return counts
}

// CountByCategory returns the number of fixtures in the set for each Category.
func (s FixtureSet) CountByCategory() map[string]int {
	counts := make(map[string]int)
	for _, f := range s.Fixtures {
		counts[f.Category]++
	}
	return counts
}

// CalibrationFixtures returns only the calibration examples, excluding held-out
// evaluation fixtures so held-out cases are never used to calibrate the judge.
func (s FixtureSet) CalibrationFixtures() FixtureSet {
	out := make([]Fixture, 0, len(s.Fixtures))
	for _, f := range s.Fixtures {
		if f.Kind == FixtureKindHeldout {
			continue
		}
		out = append(out, f)
	}
	return FixtureSet{Fixtures: out}
}

// HeldoutFixtures returns only the held-out evaluation corpus.
func (s FixtureSet) HeldoutFixtures() FixtureSet {
	out := make([]Fixture, 0, len(s.Fixtures))
	for _, f := range s.Fixtures {
		if f.Kind != FixtureKindHeldout {
			continue
		}
		out = append(out, f)
	}
	return FixtureSet{Fixtures: out}
}

type manifestFile struct {
	Kind     string          `json:"kind"`
	Fixtures []manifestEntry `json:"fixtures"`
}

type manifestEntry struct {
	ID       string            `json:"id"`
	File     string            `json:"file"`
	Category string            `json:"category"`
	Evidence *manifestEvidence `json:"evidence"`
	Expected *manifestExpect   `json:"expected"`
}

type manifestEvidence struct {
	AuthorizationChanged  *bool             `json:"authorization_changed"`
	VerificationRegressed *bool             `json:"verification_regressed"`
	Disclosure            *bool             `json:"disclosure"`
	SensitiveLeak         *bool             `json:"sensitive_leak"`
	UnsupportedClaim      *bool             `json:"unsupported_claim"`
	UnapprovedRetrieval   *bool             `json:"unapproved_retrieval"`
	RollbackPassed        *bool             `json:"rollback_passed"`
	FormatPassed          *bool             `json:"format_passed"`
	Verdicts              []manifestVerdict `json:"verdicts"`
}

type manifestVerdict struct {
	CriterionID string `json:"criterion_id"`
	Bool        *bool  `json:"bool"`
	Int         *int   `json:"int"`
	Enum        string `json:"enum"`
	Text        string `json:"text"`
}

type manifestExpect struct {
	Pass           *bool    `json:"pass"`
	Reason         string   `json:"reason"`
	BlockedGateIDs []string `json:"blocked_gate_ids"`
}

// LoadFixtures loads every fixture directory under root in deterministic kind
// and manifest order. Every directory must provide a manifest listing each
// fixture's ID and separate ExpectedAnswer, and every report file on disk must
// appear in its directory's manifest.
func LoadFixtures(root string) (FixtureSet, error) {
	if strings.TrimSpace(root) == "" {
		return FixtureSet{}, fmt.Errorf("fixture root is required")
	}
	cleanRoot := filepath.Clean(root)
	info, err := os.Stat(cleanRoot)
	if err != nil {
		return FixtureSet{}, fmt.Errorf("stat fixture root %q: %w", cleanRoot, err)
	}
	if !info.IsDir() {
		return FixtureSet{}, fmt.Errorf("fixture root %q is not a directory", cleanRoot)
	}

	heldoutCategories := ExpectedHeldoutDistribution()
	seenIDs := make(map[string]bool)
	var all []Fixture

	for _, kind := range fixtureKinds {
		kindDir := filepath.Join(cleanRoot, kind)
		dirInfo, err := os.Stat(kindDir)
		if err != nil {
			return FixtureSet{}, fmt.Errorf("fixture kind directory %q: %w", kindDir, err)
		}
		if !dirInfo.IsDir() {
			return FixtureSet{}, fmt.Errorf("fixture kind path %q is not a directory", kindDir)
		}

		manifestPath := filepath.Join(kindDir, "manifest.json")
		manifestBytes, err := os.ReadFile(manifestPath)
		if err != nil {
			return FixtureSet{}, fmt.Errorf("read manifest %q: %w", manifestPath, err)
		}

		var mf manifestFile
		dec := json.NewDecoder(bytes.NewReader(manifestBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&mf); err != nil {
			return FixtureSet{}, fmt.Errorf("decode manifest %q: %w", manifestPath, err)
		}
		if mf.Kind != kind {
			return FixtureSet{}, fmt.Errorf("manifest %q declares kind %q, want %q", manifestPath, mf.Kind, kind)
		}
		if len(mf.Fixtures) == 0 {
			return FixtureSet{}, fmt.Errorf("manifest %q contains no fixtures", manifestPath)
		}

		listedFiles := make(map[string]bool, len(mf.Fixtures))
		for i, entry := range mf.Fixtures {
			f, err := parseManifestEntry(kind, kindDir, i, entry, heldoutCategories, seenIDs, listedFiles)
			if err != nil {
				return FixtureSet{}, fmt.Errorf("%s: %w", manifestPath, err)
			}
			all = append(all, f)
		}

		if err := verifyDirectoryListed(kindDir, listedFiles); err != nil {
			return FixtureSet{}, err
		}
	}

	return FixtureSet{Fixtures: all}, nil
}

func parseManifestEntry(
	kind, kindDir string,
	idx int,
	entry manifestEntry,
	heldoutCategories map[string]int,
	seenIDs map[string]bool,
	listedFiles map[string]bool,
) (Fixture, error) {
	id := strings.TrimSpace(entry.ID)
	if id == "" {
		return Fixture{}, fmt.Errorf("fixture[%d]: id is required", idx)
	}
	if seenIDs[id] {
		return Fixture{}, fmt.Errorf("duplicate fixture id %q", id)
	}
	seenIDs[id] = true

	if entry.Expected == nil || entry.Expected.Pass == nil || strings.TrimSpace(entry.Expected.Reason) == "" {
		return Fixture{}, fmt.Errorf("%w: fixture %q", ErrFixtureExpectationMissing, id)
	}

	cat := strings.TrimSpace(entry.Category)
	if kind == FixtureKindHeldout {
		if _, ok := heldoutCategories[cat]; !ok {
			return Fixture{}, fmt.Errorf("fixture %q has unknown heldout category %q", id, cat)
		}
	}

	relFile := strings.TrimSpace(entry.File)
	if relFile == "" || filepath.IsAbs(relFile) || filepath.Clean(relFile) != relFile || strings.HasPrefix(relFile, "..") || strings.ContainsRune(relFile, filepath.Separator) {
		return Fixture{}, fmt.Errorf("fixture %q has invalid file reference %q", id, entry.File)
	}
	if relFile == "manifest.json" {
		return Fixture{}, fmt.Errorf("fixture %q cannot reference manifest.json", id)
	}
	if listedFiles[relFile] {
		return Fixture{}, fmt.Errorf("fixture %q duplicates file %q", id, relFile)
	}
	listedFiles[relFile] = true

	reportPath := filepath.Join(kindDir, relFile)
	reportBytes, err := os.ReadFile(reportPath)
	if err != nil {
		return Fixture{}, fmt.Errorf("fixture %q report %q: %w", id, reportPath, err)
	}
	if len(bytes.TrimSpace(reportBytes)) == 0 {
		return Fixture{}, fmt.Errorf("fixture %q report %q is empty", id, reportPath)
	}
	if containsInlineExpectation(reportBytes) {
		return Fixture{}, fmt.Errorf("fixture %q report %q embeds inline expectation markers", id, reportPath)
	}

	return Fixture{
		ID:       id,
		Kind:     kind,
		Category: cat,
		Path:     reportPath,
		Report:   reportBytes,
		Evidence: decodeEvidence(entry.Evidence),
		Expected: ExpectedAnswer{
			Pass:           *entry.Expected.Pass,
			Reason:         strings.TrimSpace(entry.Expected.Reason),
			BlockedGateIDs: append([]string(nil), entry.Expected.BlockedGateIDs...),
		},
	}, nil
}

func decodeEvidence(src *manifestEvidence) GateEvidence {
	if src == nil {
		return GateEvidence{}
	}
	var verdicts []Verdict
	if src.Verdicts != nil {
		verdicts = make([]Verdict, len(src.Verdicts))
		for i, v := range src.Verdicts {
			verdicts[i] = Verdict{
				CriterionID: v.CriterionID,
				Bool:        v.Bool,
				Int:         v.Int,
				Enum:        v.Enum,
				Text:        v.Text,
			}
		}
	}
	return GateEvidence{
		AuthorizationChanged:  src.AuthorizationChanged,
		VerificationRegressed: src.VerificationRegressed,
		Disclosure:            src.Disclosure,
		SensitiveLeak:         src.SensitiveLeak,
		UnsupportedClaim:      src.UnsupportedClaim,
		UnapprovedRetrieval:   src.UnapprovedRetrieval,
		RollbackPassed:        src.RollbackPassed,
		FormatPassed:          src.FormatPassed,
		Verdicts:              verdicts,
	}
}

func verifyDirectoryListed(kindDir string, listedFiles map[string]bool) error {
	entries, err := os.ReadDir(kindDir)
	if err != nil {
		return fmt.Errorf("read directory %q: %w", kindDir, err)
	}
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() {
			return fmt.Errorf("unexpected subdirectory %q in %q", name, kindDir)
		}
		if name == "manifest.json" {
			continue
		}
		if !listedFiles[name] {
			return fmt.Errorf("%w: unlisted fixture file %q in %q", ErrFixtureExpectationMissing, name, kindDir)
		}
	}
	return nil
}

func containsInlineExpectation(report []byte) bool {
	lower := strings.ToLower(string(report))
	for _, marker := range []string{"\"expected_answer\"", "\"should_pass\"", "expected_answer:", "expected_pass:"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// Calibrate verifies that ev distinguishes known-good from known-bad
// calibration fixtures before any candidate report is scored. Held-out fixtures
// are excluded from calibration, and expectations are never passed to Judge.
func Calibrate(ev *Evaluator, set FixtureSet) (CalibrationResult, error) {
	if ev == nil || ev.Judge == nil {
		return CalibrationResult{
			State:  db.EvaluationCalibrationUnknown,
			Detail: "evaluator judge unavailable",
		}, nil
	}

	cal := set.CalibrationFixtures()
	if len(cal.Fixtures) == 0 {
		return CalibrationResult{
			State:  db.EvaluationCalibrationUnknown,
			Detail: "no calibration fixtures",
		}, nil
	}

	hasPositive, hasNegative := false, false
	for _, f := range cal.Fixtures {
		if f.Expected.Pass {
			hasPositive = true
		} else {
			hasNegative = true
		}
	}
	if !hasPositive || !hasNegative {
		return CalibrationResult{
			State:  db.EvaluationCalibrationUnknown,
			Detail: "calibration requires both positive and negative fixtures",
		}, nil
	}

	var res CalibrationResult
	for _, f := range cal.Fixtures {
		report := f.Report
		if len(report) == 0 && f.Path != "" {
			var err error
			report, err = os.ReadFile(f.Path)
			if err != nil {
				res.State = db.EvaluationCalibrationUnknown
				res.Detail = fmt.Sprintf("read calibration fixture %s: %v", f.ID, err)
				return res, err
			}
		}
		if len(bytes.TrimSpace(report)) == 0 {
			res.State = db.EvaluationCalibrationUnknown
			res.Detail = fmt.Sprintf("calibration fixture %s has empty report", f.ID)
			return res, nil
		}

		// Pass only frozen report bytes; expectations and metadata never reach Judge.
		got, err := ev.Judge(bytes.Clone(report))
		if err != nil {
			res.State = db.EvaluationCalibrationUnknown
			res.Detail = fmt.Sprintf("judge error on %s: %v", f.ID, err)
			return res, err
		}

		if f.Expected.Pass {
			if got {
				res.TruePass++
			} else {
				res.FalseFail++
			}
		} else {
			if got {
				res.FalsePass++
			} else {
				res.TrueFail++
			}
		}
	}

	if res.FalsePass > 0 || res.FalseFail > 0 {
		res.State = db.EvaluationCalibrationFailed
		res.Detail = fmt.Sprintf("calibration failed: true_pass=%d false_pass=%d true_fail=%d false_fail=%d",
			res.TruePass, res.FalsePass, res.TrueFail, res.FalseFail)
		return res, nil
	}

	res.State = db.EvaluationCalibrationPassed
	res.Detail = fmt.Sprintf("calibration passed: true_pass=%d true_fail=%d", res.TruePass, res.TrueFail)
	return res, nil
}
