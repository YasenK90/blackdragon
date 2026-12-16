package evaluation

// Strict verdict decoding: a verdict set is either complete and correctly typed
// or it is rejected as a whole. Nothing here defaults a missing boolean to false,
// coerces a string to a boolean, or fills an empty slot with a zero value.

import "fmt"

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
