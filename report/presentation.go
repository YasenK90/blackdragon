package report

// Approved presentation-only integration (Phase 7 of
// docs/hermes-inspired-self-improvement-plan.md § 9).
//
// The server verifies an owner-approved proposal and hands this package a
// resolved list of allowed presentation changes. This file applies them to a
// PRIVATE COPY of the content ResolveGenInput already froze: nothing here reads
// proposals, approvals or the database, and a rejected change leaves the
// generation on its baseline content. It cannot touch findings, verification
// gates or agent/operational prompts — only the reporting skeleton files the
// loader already reads.
//
// A change is accepted only when all of the following hold:
//   - the target is one of the skeleton presentation files for this locale;
//   - the file was actually resolved from an editable file (a built-in fallback
//     has no frozen digest to verify against);
//   - the frozen Bundle.TemplateDigests digest still matches the bytes the
//     loader read (integrity at generation time);
//   - Before is the exact text those bytes contained;
//   - After parses under the same acceptance rules as the original file.
//
// Any failure rejects the whole set: a generation never renders a partial
// application of one proposal.

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// PresentationChange is one presentation-only change the server resolved from
// an owner-approved reporting proposal. Target is the report-generation
// relative file the change rewrites (for example
// "skeleton/en-US/methodology.json"); Before and After are the exact file texts.
type RetainedAsset struct {
	Path    string
	Digest  string
	Content []byte
}

type PresentationChange struct {
	Target  string
	Section string
	Locale  string
	Before  string
	After   string
}

// presentationTargetKind maps a supported skeleton target to the parser the
// loader uses. Prompt templates and declarative-guidance buckets are
// deliberately absent: this phase never alters prompts, and a guidance slot has
// no rendering consumer yet, so both fail closed to baseline.
func presentationTargetKind(target string) (locale, kind string, ok bool) {
	parts := strings.Split(target, "/")
	if len(parts) != 3 || parts[0] != "skeleton" || parts[1] == "" {
		return "", "", false
	}
	switch parts[2] {
	case "methodology.json":
		kind = "methodology"
	case "tools.json":
		kind = "list"
	case "standards.json":
		kind = "strings"
	case "checklist.json":
		kind = "checklist"
	case "personnel.json":
		kind = "personnel"
	default:
		return "", "", false
	}
	return parts[1], kind, true
}

// validPresentationDigest reports whether s is a lowercase hex SHA-256, the
// only digest shape a proposal binding uses.
func validPresentationDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// CheckPresentation verifies changes against the frozen inputs without altering
// what the renderer will consume. It is the shadow-mode entry point: a proposal
// is evaluated exactly as it would be applied, and the deliverable is unchanged.
func (in *GenInput) CheckPresentation(changes []PresentationChange) error {
	_, _, err := in.stagePresentation(changes)
	return err
}

// ApplyPresentation verifies changes and, only if every one is supported and
// intact, renders this generation from the modified copy. The frozen bundle
// records the applied proposal digest and the targets, so the manifest names
// exactly which approved revision shaped the report. A rejected set leaves the
// frozen baseline content untouched.
func (in *GenInput) ApplyPresentation(changes []PresentationChange, proposalDigest string) error {
	if !validPresentationDigest(proposalDigest) {
		return errors.New("report presentation: applied proposal digest is not a SHA-256 hex digest")
	}
	if in != nil && in.Bundle != nil && (in.Bundle.AppliedProposalDigest != "" || in.Bundle.AppliedAssetBundleDigest != "") {
		return errors.New("report presentation: the frozen inputs already carry an applied proposal")
	}
	staged, targets, err := in.stagePresentation(changes)
	if err != nil {
		return err
	}
	in.resolved = staged
	in.Bundle.AppliedProposalDigest = proposalDigest
	in.Bundle.AppliedPresentationTargets = targets
	return nil
}

// stagePresentation builds the modified copy and returns it with the sorted
// applied targets. The copy shares only the read-only raw map; every parsed
// field it changes is written on the copy.
func (in *GenInput) stagePresentation(changes []PresentationChange) (*skillContent, []string, error) {
	if in == nil || in.Bundle == nil || in.resolved == nil {
		return nil, nil, errors.New("report presentation: reporting inputs are not frozen")
	}
	if len(changes) == 0 {
		return nil, nil, errors.New("report presentation: no changes to apply")
	}
	staged := *in.resolved
	seen := make(map[string]bool, len(changes))
	targets := make([]string, 0, len(changes))
	for _, ch := range changes {
		locale, kind, ok := presentationTargetKind(ch.Target)
		if !ok {
			return nil, nil, fmt.Errorf("report presentation: unsupported target %q", ch.Target)
		}
		if seen[ch.Target] {
			return nil, nil, fmt.Errorf("report presentation: duplicate target %q", ch.Target)
		}
		seen[ch.Target] = true
		if !strings.EqualFold(locale, in.Bundle.Locale) {
			return nil, nil, fmt.Errorf("report presentation: target %q is for locale %q, generation is %q",
				ch.Target, locale, in.Bundle.Locale)
		}
		raw, ok := in.resolved.raw[ch.Target]
		if !ok {
			return nil, nil, fmt.Errorf("report presentation: target %q was not resolved from an editable file", ch.Target)
		}
		frozen := in.Bundle.TemplateDigests[ch.Target]
		if frozen == "" {
			return nil, nil, fmt.Errorf("report presentation: target %q has no frozen template digest", ch.Target)
		}
		if got := contentDigest(raw); got != frozen {
			return nil, nil, fmt.Errorf("report presentation: target %q content no longer matches the frozen digest", ch.Target)
		}
		if ch.Before != string(raw) {
			return nil, nil, fmt.Errorf("report presentation: target %q before text does not match the frozen content", ch.Target)
		}
		if ch.After == "" {
			return nil, nil, fmt.Errorf("report presentation: target %q has an empty replacement", ch.Target)
		}
		if !applyReportingFile(&staged, kind, []byte(ch.After)) {
			return nil, nil, fmt.Errorf("report presentation: target %q replacement is not valid %s content", ch.Target, kind)
		}
		targets = append(targets, ch.Target)
	}
	sort.Strings(targets)
	return &staged, targets, nil
}

// ValidateSkeletonPresentationFile checks that target names a supported
// skeleton presentation file and that body parses under the loader's
// acceptance rules. Approval-time manifest capture uses the same parser as
// generation, so bytes retained for rollback render identically.
func ValidateSkeletonPresentationFile(target string, body []byte) error {
	_, kind, ok := presentationTargetKind(target)
	if !ok {
		return fmt.Errorf("report presentation: unsupported target %q", target)
	}
	sc := &skillContent{}
	if !applyReportingFile(sc, kind, body) {
		return fmt.Errorf("report presentation: target %q is not valid %s content", target, kind)
	}
	return nil
}

// CheckRetainedAssets verifies a frozen retained asset set without altering the
// generation (shadow mode / diagnostics).
func (in *GenInput) CheckRetainedAssets(assets []RetainedAsset) error {
	_, _, err := in.stageRetainedAssets(assets)
	return err
}

// ApplyRetainedAssets replaces the generation's skeleton content with the
// verified retained bundle bytes, even when local skill files have drifted.
// It is used only for an explicit owner rollback (including restoring the
// retained initial baseline). proposalDigest may be empty for the baseline;
// bundleDigest always binds the retained manifest.
func (in *GenInput) ApplyRetainedAssets(assets []RetainedAsset, proposalDigest, bundleDigest string) error {
	if !validPresentationDigest(bundleDigest) {
		return errors.New("report presentation: retained bundle digest is not a SHA-256 hex digest")
	}
	if proposalDigest != "" && !validPresentationDigest(proposalDigest) {
		return errors.New("report presentation: applied proposal digest is not a SHA-256 hex digest")
	}
	if in == nil || in.Bundle == nil || in.resolved == nil {
		return errors.New("report presentation: reporting inputs are not frozen")
	}
	if in.Bundle.AppliedProposalDigest != "" || in.Bundle.AppliedAssetBundleDigest != "" {
		return errors.New("report presentation: the frozen inputs already carry an applied proposal")
	}
	staged, targets, err := in.stageRetainedAssets(assets)
	if err != nil {
		return err
	}
	in.resolved = staged
	in.Bundle.AppliedProposalDigest = proposalDigest
	in.Bundle.AppliedAssetBundleDigest = bundleDigest
	in.Bundle.AppliedPresentationTargets = targets
	if in.Bundle.TemplateDigests == nil {
		in.Bundle.TemplateDigests = map[string]string{}
	}
	for _, a := range assets {
		in.Bundle.TemplateDigests[a.Path] = a.Digest
	}
	in.Bundle.FallbackDecisions = applyRetainedFallbackDecisions(in.Bundle.FallbackDecisions, assets)
	return nil
}

func applyRetainedFallbackDecisions(decisions []FallbackDecision, assets []RetainedAsset) []FallbackDecision {
	out := append([]FallbackDecision(nil), decisions...)
	byFile := make(map[string]int, len(out))
	for i := range out {
		byFile[out[i].File] = i
	}
	for _, a := range assets {
		if idx, ok := byFile[a.Path]; ok {
			out[idx] = FallbackDecision{File: a.Path, Source: "file", Digest: a.Digest}
		} else {
			out = append(out, FallbackDecision{File: a.Path, Source: "file", Digest: a.Digest})
			byFile[a.Path] = len(out) - 1
		}
	}
	return out
}

func (in *GenInput) stageRetainedAssets(assets []RetainedAsset) (*skillContent, []string, error) {
	if in == nil || in.Bundle == nil || in.resolved == nil {
		return nil, nil, errors.New("report presentation: reporting inputs are not frozen")
	}
	if len(assets) == 0 {
		return nil, nil, errors.New("report presentation: no retained assets to apply")
	}
	staged := *in.resolved
	rawCopy := make(map[string][]byte, len(in.resolved.raw)+len(assets))
	for k, v := range in.resolved.raw {
		rawCopy[k] = v
	}
	staged.raw = rawCopy
	seen := make(map[string]bool, len(assets))
	targets := make([]string, 0, len(assets))
	for _, a := range assets {
		if !validPresentationDigest(a.Digest) {
			return nil, nil, fmt.Errorf("report presentation: retained asset %q digest is not a SHA-256 hex digest", a.Path)
		}
		if got := contentDigest(a.Content); got != a.Digest {
			return nil, nil, fmt.Errorf("report presentation: retained asset %q content no longer matches its digest", a.Path)
		}
		locale, kind, ok := presentationTargetKind(a.Path)
		if !ok {
			return nil, nil, fmt.Errorf("report presentation: unsupported retained target %q", a.Path)
		}
		if seen[a.Path] {
			return nil, nil, fmt.Errorf("report presentation: duplicate retained target %q", a.Path)
		}
		seen[a.Path] = true
		if !strings.EqualFold(locale, in.Bundle.Locale) {
			return nil, nil, fmt.Errorf("report presentation: retained target %q is for locale %q, generation is %q",
				a.Path, locale, in.Bundle.Locale)
		}
		if !applyReportingFile(&staged, kind, a.Content) {
			return nil, nil, fmt.Errorf("report presentation: retained target %q is not valid %s content", a.Path, kind)
		}
		rawCopy[a.Path] = append([]byte(nil), a.Content...)
		targets = append(targets, a.Path)
	}
	sort.Strings(targets)
	return &staged, targets, nil
}
