package server

// Structured human feedback, Phase 2: accept a reviewer's assessment of one
// report without letting untrusted free text into the database.
//
// Two rules govern this file:
//   - free text is redacted before storage, never after ("sanitize then store");
//   - a request is validated against fixed vocabularies and size limits, and a
//     verdict that asserts a problem must say why.
//
// Nothing here consults or mutates report content, finding state or the
// verification gates.

import (
	"errors"
	"regexp"
	"strings"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/privacy"
)

// placeholderCountRE matches the placeholders privacy's vault emits
// (e.g. URL_001, IP_PRIVATE_012). Counting them tells a reader how many values
// were replaced; the vault itself only replaces.
var placeholderCountRE = regexp.MustCompile(`\b(?:IP_PRIVATE|IP_PUBLIC|HOST_INTERNAL|DOMAIN|URL|EMAIL|PATH|USER|CRED)_[0-9]{3,}\b`)

// maxFeedbackText bounds one free-text field. Longer input is refused rather
// than truncated: a silent cut would store a sentence the reviewer did not
// write.
const maxFeedbackText = 4000

// feedbackRequest is the wire form of one feedback submission. Reviewer
// identity is NOT part of it — it comes from the session token, so a caller
// cannot claim to be someone else.
type feedbackRequest struct {
	SnapshotID    int64  `json:"snapshot_id"`
	Category      string `json:"category"`
	Verdict       string `json:"verdict"`
	Reason        string `json:"reason"`
	Correction    string `json:"correction"`
	Source        string `json:"source"`
	RedactedCount int    `json:"-"` // computed, never accepted from the body
}

// sanitizeFeedback replaces detectable sensitive values (URLs, emails, IPs,
// internal hosts) with deterministic placeholders and reports how many values it
// replaced. The placeholders are deliberately NOT rehydrated: stored feedback
// must not be a path back to a secret.
func sanitizeFeedback(text string) (string, int) {
	if strings.TrimSpace(text) == "" {
		return "", 0
	}
	v := privacy.NewVault(privacy.DefaultCategories)
	out := v.Tokenize(text)
	return out, len(placeholderCountRE.FindAllString(out, -1))
}

// redactProblemVerdicts are the verdicts that assert something is wrong with
// the report. They require a reason: an assertion with no explanation cannot be
// acted on and would later read as an unexplained accusation.
var redactProblemVerdicts = map[string]bool{"incorrect": true, "fail": true, "present": true}

// validateFeedbackInput trims, bounds, redacts and vocabulary-checks one
// submission. It returns the form the caller must store — already redacted, so
// the raw text cannot reach the database through a later mistake.
func validateFeedbackInput(in feedbackRequest) (feedbackRequest, error) {
	in.Category = strings.TrimSpace(in.Category)
	in.Verdict = strings.TrimSpace(in.Verdict)
	in.Reason = strings.TrimSpace(in.Reason)
	in.Correction = strings.TrimSpace(in.Correction)
	in.Source = strings.TrimSpace(in.Source)

	if in.SnapshotID <= 0 {
		return in, errors.New("feedback must name the snapshot it is about")
	}
	if !db.ValidFeedbackCategory(in.Category) {
		return in, errors.New("unknown feedback category")
	}
	if !db.ValidFeedbackCategoryFor(in.Category, in.Verdict) {
		return in, errors.New("verdict does not apply to this category")
	}
	if in.Source == "" {
		in.Source = db.FeedbackSourceHuman
	}
	if !db.ValidFeedbackSource(in.Source) {
		return in, errors.New("unknown feedback source")
	}
	if len(in.Reason) > maxFeedbackText || len(in.Correction) > maxFeedbackText {
		return in, errors.New("feedback text is too long")
	}
	if redactProblemVerdicts[in.Verdict] && in.Reason == "" {
		return in, errors.New("this verdict needs a reason")
	}

	var reasonN, correctionN int
	in.Reason, reasonN = sanitizeFeedback(in.Reason)
	in.Correction, correctionN = sanitizeFeedback(in.Correction)
	in.RedactedCount = reasonN + correctionN
	return in, nil
}
