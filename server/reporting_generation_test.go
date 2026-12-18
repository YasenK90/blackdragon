package server

// Phase 7 generation-plan tests: the check that decides whether one verified
// owner-approved proposal may shape a generation is pure and fail-closed.

import (
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/report"
)

const (
	testReviewDigestA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testReviewDigestB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func reportingPlanFixture() (*reportlearning.Proposal, *report.Bundle) {
	prop := &reportlearning.Proposal{
		CompanyID: 7,
		Kind:      reportlearning.ProposalKindFormatting,
		Formats:   []string{"docx"},
		Locales:   []string{"en-US"},
		Changes: []reportlearning.ProposalChange{{
			Target: "skeleton/en-US/methodology.json",
			Before: `{"intro":"old","phases":[{"name":"P","desc":"d"}]}`,
			After:  `{"intro":"new","phases":[{"name":"P","desc":"d"}]}`,
		}},
		ReviewedAssetDigests: map[string]string{
			"skeleton/en-US/methodology.json": testReviewDigestA,
		},
	}
	bundle := &report.Bundle{
		SchemaVersion: report.BundleSchemaVersion,
		Locale:        "en-US",
		TemplateDigests: map[string]string{
			"skeleton/en-US/methodology.json": testReviewDigestA,
		},
	}
	return prop, bundle
}

// A fully matching proposal yields exactly one normalized change.
func TestReportingPresentationPlanAcceptsMatchingProposal(t *testing.T) {
	prop, bundle := reportingPlanFixture()
	changes, err := reportingPresentationPlan(prop, 7, bundle, "docx")
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("changes = %d, want 1", len(changes))
	}
	if changes[0].Target != "skeleton/en-US/methodology.json" || changes[0].Before != prop.Changes[0].Before || changes[0].After != prop.Changes[0].After {
		t.Fatalf("change = %+v", changes[0])
	}
}

// Format and locale are per-generation scope: a proposal that does not cover
// this generation cannot shape it.
func TestReportingPresentationPlanScope(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*reportlearning.Proposal)
		format string
	}{
		{"format not covered", func(p *reportlearning.Proposal) { p.Formats = []string{"md"} }, "docx"},
		{"unknown format", func(p *reportlearning.Proposal) {}, "pdf"},
		{"locale not covered", func(p *reportlearning.Proposal) { p.Locales = []string{"zh-CN"} }, "docx"},
		{"company mismatch", func(p *reportlearning.Proposal) { p.CompanyID = 8 }, "docx"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prop, bundle := reportingPlanFixture()
			tc.mutate(prop)
			if _, err := reportingPresentationPlan(prop, 7, bundle, tc.format); err == nil {
				t.Fatal("plan accepted an out-of-scope proposal")
			}
		})
	}
}

// Format aliases are normalized before the coverage check, and an absent
// format is the default DOCX path.
func TestReportingPresentationPlanNormalizesFormat(t *testing.T) {
	prop, bundle := reportingPlanFixture()
	prop.Formats = []string{"md"}
	if _, err := reportingPresentationPlan(prop, 7, bundle, "markdown"); err != nil {
		t.Fatalf("plan rejected the markdown alias: %v", err)
	}
	prop.Formats = []string{"docx"}
	if _, err := reportingPresentationPlan(prop, 7, bundle, ""); err != nil {
		t.Fatalf("plan rejected the default docx path: %v", err)
	}
}

// Every change target must be a supported skeleton presentation file with a
// reviewed digest that matches the frozen bundle.
func TestReportingPresentationPlanTargets(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*reportlearning.Proposal)
	}{
		{"prompt target", func(p *reportlearning.Proposal) {
			p.Changes[0].Target = "prompts/report-level.tmpl"
		}},
		{"guidance target", func(p *reportlearning.Proposal) {
			p.Changes[0].Target = "guidance/executive_summary"
		}},
		{"unrelated bucket", func(p *reportlearning.Proposal) {
			p.Changes[0].Target = "formatting/header.md"
		}},
		{"other locale target", func(p *reportlearning.Proposal) {
			p.Changes[0].Target = "skeleton/zh-CN/methodology.json"
			p.ReviewedAssetDigests = map[string]string{"skeleton/zh-CN/methodology.json": testReviewDigestA}
		}},
		{"change locale scope", func(p *reportlearning.Proposal) {
			p.Changes[0].Locale = "zh-CN"
		}},
		{"section-scoped change", func(p *reportlearning.Proposal) {
			p.Changes[0].Section = "executive_summary"
		}},
		{"no reviewed digest", func(p *reportlearning.Proposal) {
			p.ReviewedAssetDigests = map[string]string{"skeleton/en-US/tools.json": testReviewDigestA}
		}},
		{"reviewed digest mismatch", func(p *reportlearning.Proposal) {
			p.ReviewedAssetDigests["skeleton/en-US/methodology.json"] = testReviewDigestB
		}},
		{"target not in frozen bundle", func(p *reportlearning.Proposal) {
			p.Changes[0].Target = "skeleton/en-US/tools.json"
			p.ReviewedAssetDigests = map[string]string{"skeleton/en-US/tools.json": testReviewDigestA}
		}},
		{"missing reviewed dependency", func(p *reportlearning.Proposal) {
			p.ReviewedAssetDigests["skeleton/en-US/tools.json"] = testReviewDigestA
		}},
		{"unsupported reviewed dependency", func(p *reportlearning.Proposal) {
			p.ReviewedAssetDigests["guidance/executive_summary"] = testReviewDigestA
		}},
		{"stale reviewed asset elsewhere in bundle", func(p *reportlearning.Proposal) {
			p.ReviewedAssetDigests["skeleton/en-US/tools.json"] = testReviewDigestB
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prop, bundle := reportingPlanFixture()
			if tc.name == "stale reviewed asset elsewhere in bundle" {
				bundle.TemplateDigests["skeleton/en-US/tools.json"] = testReviewDigestA
			}
			tc.mutate(prop)
			if _, err := reportingPresentationPlan(prop, 7, bundle, "docx"); err == nil {
				t.Fatal("plan accepted an unsupported or stale change")
			}
		})
	}
}

// A "report-generation/" or "skills/report-generation/" prefix is the same
// asset; the plan records the bundle's relative path.
func TestReportingPresentationPlanNormalizesAssetPrefix(t *testing.T) {
	for _, target := range []string{
		"report-generation/skeleton/en-US/methodology.json",
		"skills/report-generation/skeleton/en-US/methodology.json",
	} {
		prop, bundle := reportingPlanFixture()
		prop.Changes[0].Target = target
		prop.ReviewedAssetDigests = map[string]string{target: testReviewDigestA}
		changes, err := reportingPresentationPlan(prop, 7, bundle, "docx")
		if err != nil {
			t.Fatalf("%s: plan: %v", target, err)
		}
		if changes[0].Target != "skeleton/en-US/methodology.json" {
			t.Fatalf("%s: target = %q", target, changes[0].Target)
		}
	}
}

// Ambiguous scope or no company is baseline: guidance is never widened.
func TestTaskReportingCompany(t *testing.T) {
	cases := []struct {
		name string
		task *Task
		want int64
	}{
		{"nil task", nil, 0},
		{"no company", &Task{}, 0},
		{"two companies", &Task{CompanyIDs: []int64{1, 2}}, 0},
		{"invalid id", &Task{CompanyIDs: []int64{0}}, 0},
		{"one company", &Task{CompanyIDs: []int64{42}}, 42},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := taskReportingCompany(tc.task)
			if got != tc.want {
				t.Fatalf("company = %d, want %d", got, tc.want)
			}
			if got == 0 && reason == "" {
				t.Fatal("a baseline decision recorded no reason")
			}
		})
	}
}

// The outcome names the mode for non-producing modes and the fallback for an
// approved-mode check that produced nothing.
func TestReportingModeOutcome(t *testing.T) {
	for mode, want := range map[string]string{
		"approved": reportingOutcomeFallback,
		"observe":  reportingOutcomeObserved,
		"shadow":   reportingOutcomeShadow,
		"off":      reportingOutcomeFallback,
	} {
		if got := reportingModeOutcome(mode); got != want {
			t.Errorf("reportingModeOutcome(%q) = %q, want %q", mode, got, want)
		}
	}
}

// A bundle without the changed asset is not a match.
func TestReportingPresentationPlanRejectsUnfrozenBundle(t *testing.T) {
	prop, _ := reportingPlanFixture()
	if _, err := reportingPresentationPlan(prop, 7, nil, "docx"); err == nil || !strings.Contains(err.Error(), "not frozen") {
		t.Fatalf("nil bundle error = %v", err)
	}
	empty := &report.Bundle{Locale: "en-US"}
	if _, err := reportingPresentationPlan(prop, 7, empty, "docx"); err == nil {
		t.Fatal("plan accepted a change with no frozen digest")
	}
}
