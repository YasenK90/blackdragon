// Package evaluation scores a report against a report rubric, separately from the
// finding-level review rubric. review/rubric.go encodes false-positive downgrade
// discipline for findings; this rubric scores a finished report. The shape is the
// same (rules as data, stable IDs), the content is not.
//
// A criterion's type is part of the rubric, so a verdict carrying the wrong value
// slot is a schema error, not a judgement. Validation rejects missing, duplicate,
// unknown and wrongly typed verdicts as a whole rather than scoring part of a
// set, and never defaults a missing boolean to false or coerces a string to one.
// Everything here is pure: no model, network or clock.
package evaluation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// CriterionType is the value slot a criterion declares. It is fixed by the
// rubric, not by the evaluator returning a verdict.
type CriterionType string

const (
	CriterionBoolean CriterionType = "boolean"
	CriterionInteger CriterionType = "integer"
	CriterionEnum    CriterionType = "enum"
	CriterionText    CriterionType = "text"
)

// Criterion is one scored or recorded property of a report. Values is the closed
// set for CriterionEnum and is ignored for every other type. Text criteria are
// recorded and never scored.
type Criterion struct {
	ID       string
	Title    string
	Type     CriterionType
	Values   []string // enum only; closed set
	Required bool
}

// Rubric is a revisioned, content-addressed set of criteria. Revision names the
// criteria set; Digest identifies the exact bytes. A change to either invalidates
// a prior approval bound to the old rubric instead of being silently ignored.
type Rubric struct {
	Revision string
	Criteria []Criterion
}

// Digest returns a stable SHA-256 of the rubric's content: the revision and every
// criterion in order, including ID, title, type, closed value set and required
// flag. The same rubric produces the same digest across runs and processes; any
// field change produces a different one.
func (r Rubric) Digest() string {
	var b strings.Builder
	writeDigestField(&b, r.Revision)
	b.WriteString(strconv.Itoa(len(r.Criteria)))
	b.WriteByte('\n')
	for _, c := range r.Criteria {
		writeDigestField(&b, c.ID)
		writeDigestField(&b, c.Title)
		writeDigestField(&b, string(c.Type))
		b.WriteString(strconv.Itoa(len(c.Values)))
		b.WriteByte('\n')
		for _, v := range c.Values {
			writeDigestField(&b, v)
		}
		if c.Required {
			b.WriteString("required\n")
		} else {
			b.WriteString("optional\n")
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// writeDigestField writes a length-prefixed field so that concatenation cannot
// make two different rubrics serialize to the same bytes.
func writeDigestField(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
	b.WriteByte('\n')
}

// Criterion returns the criterion with the given ID and true, or the zero
// Criterion and false when the rubric does not declare it.
func (r Rubric) Criterion(id string) (Criterion, bool) {
	for _, c := range r.Criteria {
		if c.ID == id {
			return c, true
		}
	}
	return Criterion{}, false
}

// Verdict is one evaluator answer. Exactly one slot carries the value, and which
// slot that is must match the criterion's declared type; the other slots stay
// empty. A verdict is not coerced between slots.
type Verdict struct {
	CriterionID string
	Bool        *bool
	Int         *int
	Enum        string
	Text        string
}

// Validation errors are named so a caller can classify a rejection without
// inspecting prose. Every error wraps the criterion ID.
var (
	ErrCriterionMissing   = errors.New("reporting evaluation: required criterion missing")
	ErrCriterionDuplicate = errors.New("reporting evaluation: criterion returned more than once")
	ErrCriterionUnknown   = errors.New("reporting evaluation: unknown criterion")
	ErrCriterionType      = errors.New("reporting evaluation: criterion value has the wrong type")
)

// DefaultRubric is the report rubric the evaluation subsystem scores against.
// Its criteria are report-level, drawn from the metrics the self-improvement plan
// asks the evaluator to report: accuracy, readability, completeness, evidence
// traceability, remediation clarity, citations and formatting. The closed enum
// sets are part of the rubric, so an out-of-set verdict is a schema error rather
// than a judgement call.
//
// The revision identifies this criteria set; Digest identifies these bytes. Both
// are persisted with an evaluation, and changing either invalidates a prior
// approval bound to the old rubric.
var DefaultRubric = Rubric{
	Revision: "report-rubric-1",
	Criteria: []Criterion{
		{
			ID:       "report-accuracy",
			Title:    "Every claim is supported by the cited evidence",
			Type:     CriterionEnum,
			Values:   []string{"supported", "partially-supported", "unsupported"},
			Required: true,
		},
		{
			ID:       "readability",
			Title:    "Executive summary and findings read clearly (1 poor to 5 clear)",
			Type:     CriterionInteger,
			Required: true,
		},
		{
			ID:       "completeness",
			Title:    "Report states scope, severity and disposition",
			Type:     CriterionEnum,
			Values:   []string{"complete", "minor-gaps", "major-gaps"},
			Required: true,
		},
		{
			ID:       "evidence-traceability",
			Title:    "Each finding traces to a recorded evidence item",
			Type:     CriterionEnum,
			Values:   []string{"traceable", "partial", "untraceable"},
			Required: true,
		},
		{
			ID:       "remediation-clarity",
			Title:    "Remediation steps are actionable",
			Type:     CriterionEnum,
			Values:   []string{"clear", "partial", "unclear", "not-applicable"},
			Required: true,
		},
		{
			ID:       "citations-valid",
			Title:    "External citations resolve and support the claim",
			Type:     CriterionBoolean,
			Required: true,
		},
		{
			ID:       "format-conforms",
			Title:    "Report follows the mandatory output format",
			Type:     CriterionBoolean,
			Required: true,
		},
		{
			ID:       "localization-conforms",
			Title:    "Wording matches the requested locale (when applicable)",
			Type:     CriterionEnum,
			Values:   []string{"not-applicable", "conforms", "nonconforming"},
			Required: false,
		},
		{
			ID:       "reviewer-note",
			Title:    "Free-form reviewer note (recorded, never scored)",
			Type:     CriterionText,
			Required: false,
		},
	},
}
