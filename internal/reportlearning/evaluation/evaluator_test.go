package evaluation

import (
	"errors"
	"strings"
	"testing"
)

// fixtureRubric is a small rubric exercising all four criterion types: three
// required (boolean, integer, enum) and two optional (text, enum).
func fixtureRubric() Rubric {
	return Rubric{
		Revision: "test-rubric-1",
		Criteria: []Criterion{
			{ID: "summary-present", Title: "Executive summary present", Type: CriterionBoolean, Required: true},
			{ID: "unsupported-claims", Title: "Unsupported claim count", Type: CriterionInteger, Required: true},
			{ID: "evidence-traceability", Title: "Evidence traceability", Type: CriterionEnum,
				Values: []string{"strong", "adequate", "weak"}, Required: true},
			{ID: "localization-conforms", Title: "Locale wording", Type: CriterionEnum,
				Values: []string{"not-applicable", "conforms"}, Required: false},
			{ID: "presentation-note", Title: "Presentation note", Type: CriterionText, Required: false},
		},
	}
}

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

func completeVerdicts() []Verdict {
	return []Verdict{
		{CriterionID: "summary-present", Bool: boolPtr(true)},
		{CriterionID: "unsupported-claims", Int: intPtr(2)},
		{CriterionID: "evidence-traceability", Enum: "adequate"},
	}
}

func TestValidateAcceptsCompleteSet(t *testing.T) {
	// Caller order is deliberately scrambled; the result must be rubric order.
	verdicts := []Verdict{
		{CriterionID: "presentation-note", Text: "reviewed by hand"},
		{CriterionID: "evidence-traceability", Enum: "adequate"},
		{CriterionID: "summary-present", Bool: boolPtr(true)},
		{CriterionID: "unsupported-claims", Int: intPtr(2)},
	}

	got, err := ValidateVerdicts(fixtureRubric(), verdicts)
	if err != nil {
		t.Fatalf("ValidateVerdicts returned error: %v", err)
	}
	// Only required criteria are returned, so the optional two drop out.
	if len(got) != 3 {
		t.Fatalf("accepted %d verdicts, want 3 required", len(got))
	}
	wantOrder := []string{"summary-present", "unsupported-claims", "evidence-traceability"}
	for i, want := range wantOrder {
		if got[i].CriterionID != want {
			t.Errorf("accepted[%d] = %q, want %q (rubric order)", i, got[i].CriterionID, want)
		}
	}
	if got[0].Bool == nil || !*got[0].Bool {
		t.Errorf("boolean value not preserved: %+v", got[0])
	}
	if got[1].Int == nil || *got[1].Int != 2 {
		t.Errorf("integer value not preserved: %+v", got[1])
	}
	if got[2].Enum != "adequate" {
		t.Errorf("enum value not preserved: %+v", got[2])
	}
}

func TestValidateRejectsMissingCriterion(t *testing.T) {
	verdicts := completeVerdicts()
	verdicts = verdicts[:2] // drop the enum criterion

	got, err := ValidateVerdicts(fixtureRubric(), verdicts)
	if !errors.Is(err, ErrCriterionMissing) {
		t.Fatalf("error = %v, want ErrCriterionMissing", err)
	}
	if got != nil {
		t.Fatalf("accepted %d verdicts alongside an error; want nil", len(got))
	}
	if !strings.Contains(err.Error(), "evidence-traceability") {
		t.Errorf("error %q does not name the missing criterion", err)
	}
}

func TestValidateRejectsDuplicateCriterion(t *testing.T) {
	verdicts := append(completeVerdicts(), Verdict{CriterionID: "summary-present", Bool: boolPtr(false)})

	got, err := ValidateVerdicts(fixtureRubric(), verdicts)
	if !errors.Is(err, ErrCriterionDuplicate) {
		t.Fatalf("error = %v, want ErrCriterionDuplicate", err)
	}
	if got != nil {
		t.Fatalf("accepted %d verdicts alongside an error; want nil", len(got))
	}
}

func TestValidateRejectsUnknownCriterion(t *testing.T) {
	verdicts := append(completeVerdicts(), Verdict{CriterionID: "spa-200", Bool: boolPtr(true)})

	got, err := ValidateVerdicts(fixtureRubric(), verdicts)
	if !errors.Is(err, ErrCriterionUnknown) {
		t.Fatalf("error = %v, want ErrCriterionUnknown", err)
	}
	if got != nil {
		t.Fatalf("accepted %d verdicts alongside an error; want nil", len(got))
	}
	if !strings.Contains(err.Error(), "spa-200") {
		t.Errorf("error %q does not name the unknown criterion", err)
	}
}

func TestValidateRejectsStringForBoolean(t *testing.T) {
	// A boolean criterion answered through a string slot is a schema error. It is
	// not read as true regardless of the string's content.
	cases := []struct {
		name    string
		verdict Verdict
	}{
		{"enum slot", Verdict{CriterionID: "summary-present", Enum: "true"}},
		{"text slot", Verdict{CriterionID: "summary-present", Text: "true"}},
		{"no slot", Verdict{CriterionID: "summary-present"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verdicts := []Verdict{
				tc.verdict,
				{CriterionID: "unsupported-claims", Int: intPtr(0)},
				{CriterionID: "evidence-traceability", Enum: "strong"},
			}
			got, err := ValidateVerdicts(fixtureRubric(), verdicts)
			if !errors.Is(err, ErrCriterionType) {
				t.Fatalf("error = %v, want ErrCriterionType", err)
			}
			if got != nil {
				t.Fatalf("accepted %d verdicts alongside an error; want nil (no coercion)", len(got))
			}
		})
	}
}

func TestValidateRejectsEnumOutsideSet(t *testing.T) {
	verdicts := []Verdict{
		{CriterionID: "summary-present", Bool: boolPtr(true)},
		{CriterionID: "unsupported-claims", Int: intPtr(0)},
		{CriterionID: "evidence-traceability", Enum: "excellent"},
	}

	got, err := ValidateVerdicts(fixtureRubric(), verdicts)
	if !errors.Is(err, ErrCriterionType) {
		t.Fatalf("error = %v, want ErrCriterionType for an out-of-set enum", err)
	}
	if got != nil {
		t.Fatalf("accepted %d verdicts alongside an error; want nil", len(got))
	}
}

func TestValidateRejectsDuplicateRubricID(t *testing.T) {
	r := fixtureRubric()
	r.Criteria = append(r.Criteria, r.Criteria[0])
	if got, err := ValidateVerdicts(r, completeVerdicts()); err == nil || got != nil {
		t.Fatalf("one verdict satisfied duplicate criteria: %v, %v", got, err)
	}
}

func TestValidateReadabilityRange(t *testing.T) {
	c, ok := DefaultRubric.Criterion("readability")
	if !ok {
		t.Fatal("missing readability criterion")
	}
	r := Rubric{Revision: DefaultRubric.Revision, Criteria: []Criterion{c}}
	for _, n := range []int{-1, 0, 1, 3, 5, 6, 999} {
		got, err := ValidateVerdicts(r, []Verdict{{CriterionID: c.ID, Int: intPtr(n)}})
		if n >= 1 && n <= 5 {
			if err != nil || len(got) != 1 {
				t.Errorf("score %d: %v, %v", n, got, err)
			}
		} else if !errors.Is(err, ErrCriterionType) || got != nil {
			t.Errorf("accepted score %d: %v, %v", n, got, err)
		}
	}
}
