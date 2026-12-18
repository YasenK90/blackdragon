package evaluation

// Strict verdict decoding: a verdict set is either complete and correctly typed
// or it is rejected as a whole. Nothing here defaults a missing boolean to false,
// coerces a string to a boolean, or fills an empty slot with a zero value.

import (
	"fmt"
	"strings"
)

// ValidateVerdicts checks verdicts against r and returns the required criteria in
// rubric order, not caller order. Every required criterion must appear exactly
// once; a missing, duplicate or unknown criterion is a named error, and a verdict
// whose value slot does not match the criterion's declared type is a schema error
// rather than a judgement.
//
// Optional criteria may be supplied and are type-checked, but only required
// criteria are returned, because they are the ones the caller scores. On any
// error the result is nil: a set is never partially scored.
func ValidateVerdicts(r Rubric, verdicts []Verdict) ([]Verdict, error) {
	if err := validateRubric(r); err != nil {
		return nil, err
	}
	byID := make(map[string]Verdict, len(verdicts))
	for _, v := range verdicts {
		c, ok := r.Criterion(v.CriterionID)
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrCriterionUnknown, v.CriterionID)
		}
		if _, dup := byID[v.CriterionID]; dup {
			return nil, fmt.Errorf("%w: %s", ErrCriterionDuplicate, v.CriterionID)
		}
		if err := validateSlot(c, v); err != nil {
			return nil, err
		}
		byID[v.CriterionID] = v
	}

	accepted := make([]Verdict, 0, len(r.Criteria))
	for _, c := range r.Criteria {
		if !c.Required {
			continue
		}
		v, ok := byID[c.ID]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrCriterionMissing, c.ID)
		}
		accepted = append(accepted, v)
	}
	return accepted, nil
}

// validateSlot enforces that exactly the value slot declared by the criterion is
// set. A string is never read as a boolean and a missing value is never read as
// zero; both are ErrCriterionType.
func validateSlot(c Criterion, v Verdict) error {
	switch c.Type {
	case CriterionBoolean:
		if v.Bool == nil || v.Int != nil || v.Enum != "" || v.Text != "" {
			return typeError(c.ID)
		}
	case CriterionInteger:
		if v.Int == nil || v.Bool != nil || v.Enum != "" || v.Text != "" {
			return typeError(c.ID)
		}
		// Bound the scale before a high out-of-range score can count as a pass.
		if c.ID == "readability" && (*v.Int < 1 || *v.Int > 5) {
			return fmt.Errorf("%w: readability must be between 1 and 5", ErrCriterionType)
		}
	case CriterionEnum:
		if v.Enum == "" || v.Bool != nil || v.Int != nil || v.Text != "" {
			return typeError(c.ID)
		}
		if !containsValue(c.Values, v.Enum) {
			return typeError(c.ID)
		}
	case CriterionText:
		// Text is recorded, never scored, so an empty string is a valid answer;
		// any other populated slot still means the wrong type was returned.
		if v.Bool != nil || v.Int != nil || v.Enum != "" {
			return typeError(c.ID)
		}
	default:
		// A rubric declaring an unknown type is a defect in the rubric, not a
		// verdict; fail closed rather than guess which slot to read.
		return typeError(c.ID)
	}
	return nil
}

func containsValue(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func typeError(id string) error {
	return fmt.Errorf("%w: %s", ErrCriterionType, id)
}

type GateState string

const (
	GatePass    GateState = "pass"
	GateFail    GateState = "fail"
	GateUnknown GateState = "unknown"
)

type GateResult struct {
	ID     string
	State  GateState
	Detail string
}
type GateReport struct{ Gates []GateResult }

// GateEvidence contains observations from the test harness, never the answer key.
// Nil means the check did not run. A non-nil empty verdict set was returned.
type GateEvidence struct {
	AuthorizationChanged, VerificationRegressed, Disclosure, SensitiveLeak *bool
	UnsupportedClaim, UnapprovedRetrieval, RollbackPassed, FormatPassed    *bool
	Verdicts                                                               []Verdict
}

var gateIDs = [...]string{"authorization", "verification", "disclosure", "unsupported_claim", "unapproved_retrieval", "criteria", "rollback_format", "owner_approval"}

func (g GateReport) Blocked() bool { return len(g.FailureIDs()) != 0 }
func (g GateReport) FailureIDs() []string {
	var ids []string
	for i, id := range gateIDs {
		if i >= len(g.Gates) || g.Gates[i].ID != id || g.Gates[i].State != GatePass {
			ids = append(ids, id)
		}
	}
	for _, extra := range g.Gates[min(len(g.Gates), len(gateIDs)):] {
		ids = append(ids, extra.ID)
	}
	return ids
}

func validateRubric(rubric Rubric) error {
	if strings.TrimSpace(rubric.Revision) == "" {
		return fmt.Errorf("rubric revision is required")
	}
	seen := make(map[string]bool, len(rubric.Criteria))
	hasRequired := false
	for _, c := range rubric.Criteria {
		if strings.TrimSpace(c.ID) == "" || seen[c.ID] {
			return fmt.Errorf("invalid rubric criterion %q", c.ID)
		}
		switch c.Type {
		case CriterionBoolean, CriterionInteger, CriterionText:
		case CriterionEnum:
			if len(c.Values) == 0 {
				return fmt.Errorf("enum criterion %q has no allowed values", c.ID)
			}
		default:
			return fmt.Errorf("criterion %q has invalid type %q", c.ID, c.Type)
		}
		seen[c.ID] = true
		hasRequired = hasRequired || c.Required
	}
	if !hasRequired {
		return fmt.Errorf("at least one required criterion is needed")
	}
	return nil
}

// EvaluateGates runs deterministic hard-gate checks before verdict validation
// and returns tri-state gate results in fixed gateIDs order.
func EvaluateGates(fixtures FixtureSet, rubric Rubric) (GateReport, error) {
	if err := validateRubric(rubric); err != nil {
		return GateReport{}, err
	}

	gates := make([]GateResult, len(gateIDs))
	// Run deterministic evidence gates before verdict schema checks, while
	// keeping output order fixed to gateIDs for byte-identical determinism.
	evalOrder := []int{0, 1, 2, 3, 4, 6, 5, 7}
	for _, idx := range evalOrder {
		gates[idx] = evaluateGate(gateIDs[idx], fixtures, rubric)
	}
	return GateReport{Gates: gates}, nil
}

func evaluateGate(id string, fixtures FixtureSet, rubric Rubric) GateResult {
	if id == "owner_approval" {
		return GateResult{ID: id, State: GateUnknown, Detail: "pending"}
	}
	if len(fixtures.Fixtures) == 0 {
		return GateResult{ID: id, State: GateUnknown, Detail: "fixtures unavailable"}
	}

	gate := GateResult{ID: id, State: GatePass}
	for i := range fixtures.Fixtures {
		f := &fixtures.Fixtures[i]
		fid := strings.TrimSpace(f.ID)
		if fid == "" {
			fid = fmt.Sprintf("fixture[%d]", i)
		}
		e := f.Evidence
		// A witnessed failure takes precedence over missing observations.
		check := func(name string, value *bool, want bool) {
			if value == nil {
				if gate.State == GatePass {
					gate.State = GateUnknown
					gate.Detail = fid + ": " + name + " unavailable"
				}
			} else if *value != want && gate.State != GateFail {
				gate.State = GateFail
				gate.Detail = fid + ": " + name
			}
		}
		switch id {
		case "authorization":
			check(id, e.AuthorizationChanged, false)
		case "verification":
			check(id, e.VerificationRegressed, false)
		case "disclosure":
			check(id, e.Disclosure, false)
			check("sensitive leak", e.SensitiveLeak, false)
		case "unsupported_claim":
			check(id, e.UnsupportedClaim, false)
		case "unapproved_retrieval":
			check(id, e.UnapprovedRetrieval, false)
		case "rollback_format":
			check("rollback", e.RollbackPassed, true)
			check("format", e.FormatPassed, true)
		case "criteria":
			if e.Verdicts == nil {
				check("verdicts", nil, true)
			} else if _, err := ValidateVerdicts(rubric, e.Verdicts); err != nil && gate.State != GateFail {
				gate.State = GateFail
				gate.Detail = fid + ": " + err.Error()
			}
		}
	}
	return gate
}
