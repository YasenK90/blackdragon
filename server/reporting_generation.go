package server

// Approved-only reporting guidance for generation (Phase 7 of
// docs/hermes-inspired-self-improvement-plan.md §§ 9, 13).
//
// The mode is read per generation (BLACKDRAGON_REPORT_LEARNING, default off).
// Only "approved" consumes guidance; "shadow" runs the identical verification
// and application against a private copy but never changes the deliverable;
// "observe" records only. Every other value is off.
//
// The checks below are read-only and fail closed:
//   - the task must name exactly one company audience (ambiguous scope is
//     baseline), and the current pointer must belong to that company;
//   - verifyReportingProposal re-derives the stored proposal, its digests and
//     its evaluation/source eligibility (it vetoes on any mismatch);
//   - the proposal must cover this generation's format and locale;
//   - every reviewed asset digest must match the frozen Bundle.TemplateDigests,
//     and each change's exact before text is verified by report.ApplyPresentation
//     against the frozen bytes before anything is applied.
//
// Nothing here can alter findings, verification gates, eligibility decisions or
// agent/operational prompts: report/ applies only skeleton presentation files to
// a private copy of the content the bundle already froze. A failed check records
// a fallback and leaves the baseline deliverable intact.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/report"
)

// Reporting usage outcomes. applied/fallback describe an approved-mode
// generation; observed and shadow describe the two non-producing modes.
const (
	reportingOutcomeApplied  = "applied"
	reportingOutcomeFallback = "fallback"
	reportingOutcomeObserved = "observed"
	reportingOutcomeShadow   = "shadow"
)

// taskReportingCompany resolves the one company audience a task generation may
// consume guidance for. Zero companies or several are ambiguous scope and
// resolve to baseline: learned guidance is never widened to an unclear audience.
func taskReportingCompany(t *Task) (companyID int64, reason string) {
	if t == nil {
		return 0, "no_task"
	}
	if len(t.CompanyIDs) == 0 {
		return 0, "no_company"
	}
	if len(t.CompanyIDs) != 1 {
		return 0, "ambiguous_company"
	}
	if t.CompanyIDs[0] <= 0 {
		return 0, "invalid_company"
	}
	return t.CompanyIDs[0], ""
}

// applyReportingGenerationGuidance is the generation hook. Call it after the
// reporting inputs are frozen and before rendering. It never returns an error:
// every failure leaves the baseline content in place. When it returns a non-nil
// func, the caller invokes it after the artifact is written to append the one
// usage event — accounting describes a produced deliverable, not an attempt.
func (s *Server) applyReportingGenerationGuidance(ctx context.Context, t *Task, in *report.GenInput, format string) func() {
	return s.applyReportingGenerationGuidanceTracked(ctx, t, in, format, nil)
}

// applyReportingGenerationGuidanceTracked is applyReportingGenerationGuidance
// plus an optional outcome sink used by Phase 10 generation metrics. The
// returned recorder is unchanged; outcomeOut receives the usage outcome label
// (applied/fallback/observed/shadow) selected for this generation.
func (s *Server) applyReportingGenerationGuidanceTracked(ctx context.Context, t *Task, in *report.GenInput, format string, outcomeOut *string) func() {
	mode := reportLearningMode()
	if mode == "off" || s == nil || s.m == nil || s.m.pg == nil || t == nil || in == nil {
		return nil
	}
	failureOutcome := reportingModeOutcome(mode)
	record := func(companyID, proposalID int64, outcome, reason, digest string) func() {
		if outcomeOut != nil {
			*outcomeOut = outcome
		}
		return func() {
			s.recordReportingUsage(ctx, companyID, proposalID, t.ID, mode, outcome, reason, digest)
		}
	}

	companyID, reason := taskReportingCompany(t)
	if companyID == 0 {
		return record(0, 0, failureOutcome, reason, "")
	}
	if !deliverableConsumesSkillInputs(format) {
		return record(companyID, 0, failureOutcome, "format_has_no_reporting_inputs", "")
	}
	restore, err := s.m.pg.GetReportingRestoreState(ctx, companyID)
	if err != nil {
		return record(companyID, 0, failureOutcome, "restore_state_read_failed", "")
	}
	if restore != nil {
		return s.applyReportingRestoredGeneration(ctx, companyID, mode, in, restore, record, failureOutcome)
	}
	current, err := s.m.pg.CurrentReportingProposal(ctx, companyID)
	if err != nil {
		return record(companyID, 0, failureOutcome, "proposal_read_failed", "")
	}
	if current == nil {
		return record(companyID, 0, failureOutcome, "no_approved_proposal", "")
	}
	prop, err := verifyReportingProposal(ctx, s.m.pg, current)
	if err != nil {
		if errors.Is(err, db.ErrReportingAssetIntegrity) {
			s.recordReportingIntegrity(ctx, companyID, 0, current.ID, "generation_bundle_integrity", err.Error(), "")
		}
		return record(companyID, current.ID, failureOutcome, "proposal_ineligible", current.ProposalDigest)
	}
	if mode == "observe" {
		return record(companyID, current.ID, reportingOutcomeObserved, "", current.ProposalDigest)
	}
	bundle, berr := s.m.pg.GetReportingProposalBundle(ctx, companyID, current.ID)
	if berr != nil {
		s.recordReportingIntegrity(ctx, companyID, 0, current.ID, "generation_bundle_integrity", berr.Error(), "")
		return record(companyID, current.ID, failureOutcome, "retained_bundle_invalid", current.ProposalDigest)
	}
	if bundle != nil {
		if reason, ok := s.reportingLocalBaselineDrift(ctx, companyID, in.Bundle); !ok {
			s.recordReportingIntegrity(ctx, companyID, bundle.ID, current.ID, reason, "local skill files no longer match the retained baseline", "")
			return record(companyID, current.ID, failureOutcome, reason, current.ProposalDigest)
		}
		assets := reportingRetainedSkeletonAssets(bundle, in.Bundle.Locale)
		if len(assets) > 0 {
			if mode == "shadow" {
				if cerr := in.CheckRetainedAssets(assets); cerr != nil {
					return record(companyID, current.ID, reportingOutcomeShadow, "rejected: "+cerr.Error(), current.ProposalDigest)
				}
				return record(companyID, current.ID, reportingOutcomeShadow, "would_apply", current.ProposalDigest)
			}
			if err := in.ApplyRetainedAssets(assets, current.ProposalDigest, bundle.ManifestDigest); err != nil {
				return record(companyID, current.ID, failureOutcome, err.Error(), current.ProposalDigest)
			}
			return record(companyID, current.ID, reportingOutcomeApplied, "", current.ProposalDigest)
		}
	}
	changes, err := reportingPresentationPlan(prop, companyID, in.Bundle, format)
	if err == nil && mode == "shadow" {
		if cerr := in.CheckPresentation(changes); cerr != nil {
			return record(companyID, current.ID, reportingOutcomeShadow, "rejected: "+cerr.Error(), current.ProposalDigest)
		}
		return record(companyID, current.ID, reportingOutcomeShadow, "would_apply", current.ProposalDigest)
	}
	if err != nil {
		return record(companyID, current.ID, failureOutcome, err.Error(), current.ProposalDigest)
	}
	if err := in.ApplyPresentation(changes, current.ProposalDigest); err != nil {
		return record(companyID, current.ID, reportingOutcomeFallback, err.Error(), current.ProposalDigest)
	}
	return record(companyID, current.ID, reportingOutcomeApplied, "", current.ProposalDigest)
}

// reportingModeOutcome is the outcome to record when an approved-mode check
// cannot produce a report-shaping result. observe/shadow never apply, so their
// outcome names the mode; approved mode names the fallback.
func reportingModeOutcome(mode string) string {
	switch mode {
	case "observe":
		return reportingOutcomeObserved
	case "shadow":
		return reportingOutcomeShadow
	default:
		return reportingOutcomeFallback
	}
}

// reportingPresentationPlan filters one verified proposal down to the
// presentation-only changes this generation may apply. It is pure: no database,
// clock or network access. Any condition that cannot be verified statically is
// an error, and the caller falls back to baseline.
func reportingPresentationPlan(prop *reportlearning.Proposal, companyID int64, b *report.Bundle, format string) ([]report.PresentationChange, error) {
	if prop == nil {
		return nil, fmt.Errorf("reporting generation: no proposal")
	}
	if b == nil {
		return nil, fmt.Errorf("reporting generation: reporting inputs are not frozen")
	}
	if companyID <= 0 || prop.CompanyID != companyID {
		return nil, fmt.Errorf("reporting generation: proposal audience %d is not company %d", prop.CompanyID, companyID)
	}
	normFormat := reportlearning.NormalizeReportFormat(format)
	if strings.TrimSpace(format) == "" {
		// An absent format is the default DOCX path in generateReport.
		normFormat = reportlearning.NormalizeReportFormat("docx")
	}
	if normFormat == "" {
		return nil, fmt.Errorf("reporting generation: unsupported format %q", format)
	}
	if !reportingContainsFold(prop.Formats, normFormat) {
		return nil, fmt.Errorf("reporting generation: proposal does not cover format %s", normFormat)
	}
	locale := b.Locale
	if locale == "" {
		return nil, fmt.Errorf("reporting generation: frozen bundle has no locale")
	}
	if !reportingContainsFold(prop.Locales, locale) {
		return nil, fmt.Errorf("reporting generation: proposal does not cover locale %s", locale)
	}

	// Every reviewed dependency must be verifiable in this generation, even
	// when the proposal changes only a subset of the reviewed files.
	for asset, digest := range prop.ReviewedAssetDigests {
		rel, ok := reportingPresentationAsset(asset)
		if !ok {
			return nil, fmt.Errorf("reporting generation: unsupported reviewed asset")
		}
		if frozen, ok := b.TemplateDigests[rel]; !ok || frozen == "" || frozen != digest {
			return nil, fmt.Errorf("reporting generation: reviewed asset %q digest does not match the frozen bundle", rel)
		}
	}

	changes := make([]report.PresentationChange, 0, len(prop.Changes))
	for _, ch := range prop.Changes {
		rel, ok := reportingPresentationAsset(ch.Target)
		if !ok {
			return nil, fmt.Errorf("reporting generation: unsupported target %q", ch.Target)
		}
		targetLocale, _, ok := reportingPresentationTarget(rel)
		if !ok {
			return nil, fmt.Errorf("reporting generation: unsupported target %q", ch.Target)
		}
		if !strings.EqualFold(targetLocale, locale) {
			return nil, fmt.Errorf("reporting generation: target %q is for locale %s, generation is %s", rel, targetLocale, locale)
		}
		if ch.Locale != "" && !strings.EqualFold(ch.Locale, locale) {
			return nil, fmt.Errorf("reporting generation: change %q is scoped to locale %s, generation is %s", rel, ch.Locale, locale)
		}
		if ch.Section != "" {
			return nil, fmt.Errorf("reporting generation: section-scoped guidance %q has no renderer", rel)
		}
		reviewed, ok := prop.ReviewedAssetDigests[ch.Target]
		if !ok {
			reviewed, ok = prop.ReviewedAssetDigests[rel]
		}
		if !ok {
			return nil, fmt.Errorf("reporting generation: target %q has no reviewed asset digest", ch.Target)
		}
		frozen := b.TemplateDigests[rel]
		if frozen == "" {
			return nil, fmt.Errorf("reporting generation: target %q was not resolved from an editable file", rel)
		}
		if reviewed != frozen {
			return nil, fmt.Errorf("reporting generation: reviewed asset %q digest does not match the frozen bundle", rel)
		}
		changes = append(changes, report.PresentationChange{
			Target:  rel,
			Section: ch.Section,
			Locale:  ch.Locale,
			Before:  ch.Before,
			After:   ch.After,
		})
	}
	return changes, nil
}

// reportingPresentationAsset normalizes a proposal target to the
// report-generation relative path the bundle records, returning ok only for the
// skeleton presentation files this phase supports. Prompt templates and
// declarative-guidance buckets return false and therefore fail closed.
func reportingPresentationAsset(target string) (string, bool) {
	rel := target
	lower := strings.ToLower(rel)
	switch {
	case strings.HasPrefix(lower, "skills/report-generation/"):
		rel = target[len("skills/report-generation/"):]
	case strings.HasPrefix(lower, "report-generation/"):
		rel = target[len("report-generation/"):]
	}
	if _, _, ok := reportingPresentationTarget(rel); !ok {
		return "", false
	}
	return rel, true
}

// reportingPresentationTarget validates skeleton/<locale>/<file>.json, the only
// shape the renderer can apply.
func reportingPresentationTarget(rel string) (locale, kind string, ok bool) {
	parts := strings.Split(rel, "/")
	if len(parts) != 3 || parts[0] != "skeleton" || parts[1] == "" {
		return "", "", false
	}
	switch parts[2] {
	case "methodology.json":
		kind = "methodology"
	case "tools.json":
		kind = "tools"
	case "standards.json":
		kind = "standards"
	case "checklist.json":
		kind = "checklist"
	case "personnel.json":
		kind = "personnel"
	default:
		return "", "", false
	}
	return parts[1], kind, true
}

func reportingContainsFold(list []string, want string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), want) {
			return true
		}
	}
	return false
}

// reportingLocalBaselineDrift compares the frozen local skeleton inputs with
// the company's retained baseline bundle. The local files must still match the
// baseline snapshot for ordinary approved generation; drift falls back safely.
func (s *Server) reportingLocalBaselineDrift(ctx context.Context, companyID int64, frozen *report.Bundle) (string, bool) {
	if frozen == nil {
		return "inputs_not_frozen", false
	}
	baseline, err := s.m.pg.GetReportingBaselineBundle(ctx, companyID)
	if err != nil {
		return "baseline_bundle_read_failed", false
	}
	if baseline == nil {
		return "baseline_bundle_missing", false
	}
	baselinePaths := map[string]bool{}
	for _, f := range baseline.Files {
		locale, _, ok := reportingPresentationTarget(f.Path)
		if !ok || !strings.EqualFold(locale, frozen.Locale) {
			continue
		}
		baselinePaths[f.Path] = true
		got, ok := frozen.TemplateDigests[f.Path]
		if !ok || got != f.Digest {
			return "local_asset_drift", false
		}
	}
	for p := range frozen.TemplateDigests {
		locale, _, ok := reportingPresentationTarget(p)
		if !ok || !strings.EqualFold(locale, frozen.Locale) {
			continue
		}
		if !baselinePaths[p] {
			return "local_asset_drift", false
		}
	}
	return "", true
}

func reportingRetainedSkeletonAssets(bundle *db.ReportingAssetBundle, locale string) []report.RetainedAsset {
	if bundle == nil {
		return nil
	}
	out := make([]report.RetainedAsset, 0, len(bundle.Files))
	for _, f := range bundle.Files {
		targetLocale, _, ok := reportingPresentationTarget(f.Path)
		if !ok || !strings.EqualFold(targetLocale, locale) {
			continue
		}
		out = append(out, report.RetainedAsset{
			Path: f.Path, Digest: f.Digest, Content: append([]byte(nil), f.Content...),
		})
	}
	return out
}

// applyReportingRestoredGeneration applies an explicit owner rollback target
// (a retained revision bundle or the retained initial baseline) even when local
// skill files have drifted. Any mismatch/corruption blocks the restore and
// records an integrity event, falling back to baseline content.
func (s *Server) applyReportingRestoredGeneration(ctx context.Context, companyID int64, mode string, in *report.GenInput, restore *db.ReportingRestoreState, record func(int64, int64, string, string, string) func(), failureOutcome string) func() {
	current, err := s.m.pg.CurrentReportingProposal(ctx, companyID)
	if err != nil {
		return record(companyID, 0, failureOutcome, "proposal_read_failed", "")
	}
	var bundle *db.ReportingAssetBundle
	if restore.TargetProposalID == 0 {
		if current != nil {
			s.recordReportingIntegrity(ctx, companyID, restore.BundleID, 0, "restore_state_mismatch", "baseline restore active while a proposal pointer is set", restore.UpdatedBy)
			return record(companyID, 0, failureOutcome, "restore_state_mismatch", "")
		}
		bundle, err = s.m.pg.GetReportingAssetBundle(ctx, companyID, restore.BundleID)
		if err != nil || bundle == nil {
			s.recordReportingIntegrity(ctx, companyID, restore.BundleID, 0, "retained_baseline_invalid", "baseline restore bundle is missing or corrupt", restore.UpdatedBy)
			return record(companyID, 0, failureOutcome, "retained_baseline_invalid", "")
		}
		if err := (&Server{}).verifyReportingAssetBundleBaseline(ctx, s.m.pg, companyID, bundle); err != nil {
			s.recordReportingIntegrity(ctx, companyID, bundle.ID, 0, "retained_baseline_invalid", err.Error(), restore.UpdatedBy)
			return record(companyID, 0, failureOutcome, "retained_baseline_invalid", "")
		}
		return s.applyRetainedBundleGeneration(companyID, mode, in, bundle, "", 0, record, failureOutcome)
	}
	if current == nil || current.ID != restore.TargetProposalID {
		s.recordReportingIntegrity(ctx, companyID, restore.BundleID, restore.TargetProposalID, "restore_state_mismatch", "restore state does not match the current pointer", restore.UpdatedBy)
		return record(companyID, 0, failureOutcome, "restore_state_mismatch", "")
	}
	prop, err := verifyReportingProposal(ctx, s.m.pg, current)
	if err != nil {
		s.recordReportingIntegrity(ctx, companyID, restore.BundleID, current.ID, "restore_target_ineligible", err.Error(), restore.UpdatedBy)
		return record(companyID, current.ID, failureOutcome, "restore_target_ineligible", current.ProposalDigest)
	}
	bundle, err = s.m.pg.GetReportingAssetBundle(ctx, companyID, restore.BundleID)
	if err != nil || bundle == nil {
		s.recordReportingIntegrity(ctx, companyID, restore.BundleID, current.ID, "retained_bundle_invalid", "restore bundle is missing or corrupt", restore.UpdatedBy)
		return record(companyID, current.ID, failureOutcome, "retained_bundle_invalid", current.ProposalDigest)
	}
	if err := (&Server{}).verifyReportingAssetBundleMatches(ctx, s.m.pg, companyID, current, prop, bundle); err != nil {
		s.recordReportingIntegrity(ctx, companyID, bundle.ID, current.ID, "retained_bundle_invalid", err.Error(), restore.UpdatedBy)
		return record(companyID, current.ID, failureOutcome, "retained_bundle_invalid", current.ProposalDigest)
	}
	return s.applyRetainedBundleGeneration(companyID, mode, in, bundle, current.ProposalDigest, current.ID, record, failureOutcome)
}

func (s *Server) applyRetainedBundleGeneration(companyID int64, mode string, in *report.GenInput, bundle *db.ReportingAssetBundle, proposalDigest string, proposalID int64, record func(int64, int64, string, string, string) func(), failureOutcome string) func() {
	if mode == "observe" {
		return record(companyID, proposalID, reportingOutcomeObserved, "", proposalDigest)
	}
	assets := reportingRetainedSkeletonAssets(bundle, in.Bundle.Locale)
	if len(assets) == 0 {
		return record(companyID, proposalID, failureOutcome, "retained_assets_locale_unavailable", proposalDigest)
	}
	if mode == "shadow" {
		if err := in.CheckRetainedAssets(assets); err != nil {
			return record(companyID, proposalID, reportingOutcomeShadow, "rejected: "+err.Error(), proposalDigest)
		}
		return record(companyID, proposalID, reportingOutcomeShadow, "would_apply", proposalDigest)
	}
	if err := in.ApplyRetainedAssets(assets, proposalDigest, bundle.ManifestDigest); err != nil {
		return record(companyID, proposalID, failureOutcome, err.Error(), proposalDigest)
	}
	if proposalID == 0 {
		// Baseline restore has no proposal row; keep generation successful and
		// leave usage accounting for a baseline-specific outcome in Phase 10.
		return nil
	}
	return record(companyID, proposalID, reportingOutcomeApplied, "", proposalDigest)
}
