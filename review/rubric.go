package review

import (
	"context"
	"strings"
)

// Rubric is Dark-Moon's false-positive downgrade discipline as data (from
// conf/agents/pentest.md, status qualification block, translated). A "confirmed"
// that is really only a lead is downgraded, not reported at face value.
//
// Each rule is a set of substrings; a claim matching a rule is a downgrade
// candidate. The list is deliberately conservative: real exploits (OOB callback,
// IDOR returning PII) name their proof and do not match these phrasings alone.

type downgradeRule struct {
	id      string
	why     string
	markers []string // all-of groups: any group fully present -> match
}

var downgradeRules = []downgradeRule{
	{id: "spa-200", why: "a bare HTTP 200 on an SPA route proves nothing (client-rendered)",
		markers: []string{"200", "spa"}},
	{id: "differential", why: "a differential response alone is not a demonstrated effect",
		markers: []string{"differential"}},
	{id: "stored-not-executed", why: "stored XSS that is persisted but not executed is not proven",
		markers: []string{"stored", "not executed"}},
	{id: "served-not-run", why: "a file served but not executed is information, not code execution",
		markers: []string{"served", "not executed"}},
	{id: "public-key", why: "a public-by-design key (Stripe pk_, Sentry DSN, NEXT_PUBLIC_) is not a secret",
		markers: []string{"pk_"}},
	{id: "sentry-dsn", why: "a Sentry DSN is public by design",
		markers: []string{"sentry dsn"}},
	{id: "next-public", why: "NEXT_PUBLIC_ values ship to the browser by design",
		markers: []string{"next_public_"}},
	{id: "demo-disclaimer", why: "a value carrying an in-band demo/example disclaimer is intentional",
		markers: []string{"demo"}},
	{id: "example-disclaimer", why: "a value marked example/sample is intentional",
		markers: []string{"example"}},
}

// RuleDowngrade returns the matching rule for a claim, or nil when the claim is
// not a rubric false-positive. Two markers are AND-ed only when the rule needs
// both; a single marker matches alone.
func RuleDowngrade(claim string) *downgradeRule {
	c := strings.ToLower(claim)
	for i := range downgradeRules {
		r := &downgradeRules[i]
		all := true
		for _, m := range r.markers {
			if !strings.Contains(c, m) {
				all = false
				break
			}
		}
		if all {
			return r
		}
	}
	return nil
}

// LLMReviewer wraps a model reviewer with the two hard guarantees the chain
// needs: the numeric score is a floor it cannot raise above, and the rubric
// downgrades known false-positive shapes. The model stays the semantic authority
// between the floor and the rubric ceiling.
type LLMReviewer struct {
	model Reviewer
}

// NewLLMReviewer wraps an inner model reviewer.
func NewLLMReviewer(model Reviewer) *LLMReviewer { return &LLMReviewer{model: model} }

// Review applies the floor first: a score below ScoreFloor forbids acceptance
// regardless of what the model says. Above the floor the model's verdict stands,
// but the rubric can still downgrade a known false-positive shape. A model error
// fails closed (Reject).
func (r *LLMReviewer) Review(ctx context.Context, in ReviewInput) (Verdict, string, error) {
	// 1) The floor only forbids: it can force a Reject, never an Accept.
	if in.Score > 0 && in.Score < ScoreFloor {
		return Reject, "evidence score " + itoa(in.Score) + " is below the floor " + itoa(ScoreFloor) + "; the finding cannot be accepted regardless of the reviewer", nil
	}
	// 2) The model judges above the floor.
	v, reason, err := r.model.Review(ctx, in)
	if err != nil {
		return Reject, "review unavailable (fail-closed): " + err.Error(), nil
	}
	// 3) The rubric downgrades a "confirmed" that is really a lead.
	if rule := RuleDowngrade(in.Claim); rule != nil && v == Accept {
		return Downgrade, "rubric " + rule.id + ": " + rule.why + " (" + reason + ")", nil
	}
	return v, reason, nil
}

// itoa is strconv.Itoa without importing strconv into this file's top block twice.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
