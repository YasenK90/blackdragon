package report

// Phase 7 integration tests: an owner-approved presentation-only change is
// applied to a private copy of the frozen reporting content, and every failure
// leaves the baseline deliverable intact.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testProposalDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func presentationGenInput(dir string) *GenInput {
	return &GenInput{
		CompanyName: "Acme Security",
		ClientName:  "Client",
		ProjectName: "Project",
		Locale:      "en-US",
		SkillDir:    dir,
		Findings: []FindingInput{
			{FindingID: 1, VulnClass: "xss", Severity: "high", Summary: "reflected xss", PoC: "GET /?q=<script>"},
		},
	}
}

// frozenFile returns the exact bytes the loader read for a skill-relative path.
func frozenFile(t *testing.T, dir, rel string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, reportSkillName, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(body)
}

func mustResolve(t *testing.T, dir string) *GenInput {
	t.Helper()
	in := presentationGenInput(dir)
	ResolveGenInput(in)
	if in.Bundle == nil {
		t.Fatal("ResolveGenInput did not attach a bundle")
	}
	return in
}

// An approved change renders from the private copy and the frozen manifest
// names the applied proposal and the exact file it rewrote.
func TestApplyPresentationChangesRenderingAndRecordsManifest(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	in := mustResolve(t, dir)
	baseDigest := in.Bundle.Digest()
	baseIntro := BuildDoc(context.Background(), nil, in).MethodologyIntro

	after := `{"intro":"APPROVED-INTRO","phases":[{"name":"Phase X","desc":"custom"}]}`
	err := in.ApplyPresentation([]PresentationChange{{
		Target: "skeleton/en-US/methodology.json",
		Before: frozenFile(t, dir, "skeleton/en-US/methodology.json"),
		After:  after,
	}}, testProposalDigest)
	if err != nil {
		t.Fatalf("ApplyPresentation: %v", err)
	}

	if got := BuildDoc(context.Background(), nil, in).MethodologyIntro; got != "APPROVED-INTRO" {
		t.Fatalf("rendered intro = %q, want the approved replacement", got)
	}
	if baseIntro == "APPROVED-INTRO" {
		t.Fatal("seed content already matched the replacement; the test proves nothing")
	}
	if in.Bundle.AppliedProposalDigest != testProposalDigest {
		t.Fatalf("applied digest = %q", in.Bundle.AppliedProposalDigest)
	}
	if got, want := in.Bundle.AppliedPresentationTargets, []string{"skeleton/en-US/methodology.json"}; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("applied targets = %v, want %v", got, want)
	}
	if in.Bundle.Digest() == baseDigest {
		t.Fatal("the frozen manifest digest ignores the applied proposal")
	}
	raw, err := in.Bundle.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	if !strings.Contains(string(raw), `"applied_proposal_digest":"`+testProposalDigest+`"`) {
		t.Fatalf("canonical manifest does not record the applied digest: %s", raw)
	}

	// One generation applies at most one approved revision.
	if err := in.ApplyPresentation([]PresentationChange{{
		Target: "skeleton/en-US/tools.json",
		Before: frozenFile(t, dir, "skeleton/en-US/tools.json"),
		After:  `[{"name":"x","desc":"y"}]`,
	}}, testProposalDigest); err == nil {
		t.Fatal("a second application was accepted")
	}
}

// Every rejection path leaves the baseline content and the unmodified bundle in
// place.
func TestApplyPresentationFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	baseIn := mustResolve(t, dir)
	baseDigest := baseIn.Bundle.Digest()
	baseIntro := BuildDoc(context.Background(), nil, baseIn).MethodologyIntro
	methodology := frozenFile(t, dir, "skeleton/en-US/methodology.json")
	validAfter := `{"intro":"CHANGED","phases":[{"name":"P","desc":"d"}]}`

	cases := []struct {
		name    string
		in      *GenInput
		changes []PresentationChange
		digest  string
	}{
		{
			name: "before text mismatch",
			changes: []PresentationChange{{
				Target: "skeleton/en-US/methodology.json",
				Before: methodology + " ",
				After:  validAfter,
			}},
		},
		{
			name: "unsupported prompt target",
			changes: []PresentationChange{{
				Target: "prompts/report-level.tmpl",
				Before: frozenFile(t, dir, "prompts/report-level.tmpl"),
				After:  "system ===USER=== user",
			}},
		},
		{
			name: "unsupported guidance target",
			changes: []PresentationChange{{
				Target: "guidance/executive_summary",
				Before: "old",
				After:  "new",
			}},
		},
		{
			name: "unparseable replacement",
			changes: []PresentationChange{{
				Target: "skeleton/en-US/methodology.json",
				Before: methodology,
				After:  "{not json",
			}},
		},
		{
			name: "replacement parses but violates the file contract",
			changes: []PresentationChange{{
				Target: "skeleton/en-US/methodology.json",
				Before: methodology,
				After:  `{"intro":"","phases":[]}`,
			}},
		},
		{
			name: "locale belongs to another generation",
			changes: []PresentationChange{{
				Target: "skeleton/zh-CN/tools.json",
				Before: "",
				After:  `[{"name":"x","desc":"y"}]`,
			}},
		},
		{
			name: "duplicate target",
			changes: []PresentationChange{
				{Target: "skeleton/en-US/methodology.json", Before: methodology, After: validAfter},
				{Target: "skeleton/en-US/methodology.json", Before: methodology, After: validAfter},
			},
		},
		{
			name:    "no changes",
			changes: nil,
		},
		{
			name: "invalid proposal digest",
			changes: []PresentationChange{{
				Target: "skeleton/en-US/methodology.json",
				Before: methodology,
				After:  validAfter,
			}},
			digest: "not-a-digest",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := mustResolve(t, dir)
			digest := tc.digest
			if digest == "" && tc.name != "invalid proposal digest" {
				digest = testProposalDigest
			}
			if err := in.ApplyPresentation(tc.changes, digest); err == nil {
				t.Fatal("ApplyPresentation accepted an invalid change set")
			}
			if got := BuildDoc(context.Background(), nil, in).MethodologyIntro; got != baseIntro {
				t.Fatalf("rendered content changed after a rejected application: %q", got)
			}
			if in.Bundle.AppliedProposalDigest != "" || len(in.Bundle.AppliedPresentationTargets) != 0 {
				t.Fatalf("rejected application recorded %q / %v", in.Bundle.AppliedProposalDigest, in.Bundle.AppliedPresentationTargets)
			}
			if in.Bundle.Digest() == "" {
				t.Fatal("bundle lost its digest")
			}
		})
	}

	// The unchanged baseline resolves to the same digest as a fresh freeze.
	fresh := mustResolve(t, dir)
	if fresh.Bundle.Digest() != baseDigest {
		t.Fatal("a rejected application changed the frozen manifest")
	}
}

// Built-in fallback content has no frozen digest to bind a review to, so a
// change naming it cannot be applied.
func TestApplyPresentationRejectsBuiltinFallback(t *testing.T) {
	in := presentationGenInput("")
	ResolveGenInput(in)
	if len(in.Bundle.TemplateDigests) != 0 {
		t.Fatalf("builtin-only bundle recorded digests: %v", in.Bundle.TemplateDigests)
	}
	err := in.ApplyPresentation([]PresentationChange{{
		Target: "skeleton/en-US/tools.json",
		Before: "[]",
		After:  `[{"name":"x","desc":"y"}]`,
	}}, testProposalDigest)
	if err == nil {
		t.Fatal("a change against built-in defaults was accepted")
	}
}

// Unfrozen inputs cannot be changed: without a bundle there is nothing that
// identifies what was reviewed.
func TestApplyPresentationRequiresFrozenInputs(t *testing.T) {
	in := presentationGenInput("")
	err := in.ApplyPresentation([]PresentationChange{{
		Target: "skeleton/en-US/tools.json",
		Before: "[]",
		After:  `[{"name":"x","desc":"y"}]`,
	}}, testProposalDigest)
	if err == nil {
		t.Fatal("an unfrozen generation accepted a presentation change")
	}
}

// Changes are all-or-nothing: one invalid entry must not leave the earlier ones
// applied.
func TestPresentationIsAtomicAcrossChanges(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	in := mustResolve(t, dir)
	baseIntro := BuildDoc(context.Background(), nil, in).MethodologyIntro

	changes := []PresentationChange{
		{
			Target: "skeleton/en-US/methodology.json",
			Before: frozenFile(t, dir, "skeleton/en-US/methodology.json"),
			After:  `{"intro":"FIRST","phases":[{"name":"P","desc":"d"}]}`,
		},
		{
			Target: "skeleton/en-US/standards.json",
			Before: "wrong-before",
			After:  `["a"]`,
		},
	}
	if err := in.ApplyPresentation(changes, testProposalDigest); err == nil {
		t.Fatal("a partially valid change set was accepted")
	}
	if got := BuildDoc(context.Background(), nil, in).MethodologyIntro; got != baseIntro {
		t.Fatalf("an earlier change leaked into the baseline: %q", got)
	}
}

// A frozen digest that no longer matches the frozen bytes is an integrity
// failure, not a change to apply.
func TestApplyPresentationRejectsDigestMismatch(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	in := mustResolve(t, dir)
	in.Bundle.TemplateDigests["skeleton/en-US/methodology.json"] = strings.Repeat("0", 64)
	err := in.ApplyPresentation([]PresentationChange{{
		Target: "skeleton/en-US/methodology.json",
		Before: frozenFile(t, dir, "skeleton/en-US/methodology.json"),
		After:  `{"intro":"CHANGED","phases":[{"name":"P","desc":"d"}]}`,
	}}, testProposalDigest)
	if err == nil {
		t.Fatal("a stale frozen digest was accepted")
	}
}

// Shadow mode: the same checks run, and nothing about the deliverable or the
// manifest changes.
func TestCheckPresentationDoesNotChangeRendering(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	in := mustResolve(t, dir)
	baseDoc := marshalDoc(t, in)
	baseDigest := in.Bundle.Digest()

	changes := []PresentationChange{{
		Target: "skeleton/en-US/methodology.json",
		Before: frozenFile(t, dir, "skeleton/en-US/methodology.json"),
		After:  `{"intro":"WOULD-APPLY","phases":[{"name":"P","desc":"d"}]}`,
	}}
	if err := in.CheckPresentation(changes); err != nil {
		t.Fatalf("CheckPresentation: %v", err)
	}
	if got := marshalDoc(t, in); string(got) != string(baseDoc) {
		t.Fatalf("shadow check changed the rendered document:\n%s\n%s", baseDoc, got)
	}
	if in.Bundle.Digest() != baseDigest {
		t.Fatal("shadow check changed the frozen manifest")
	}
	// The same set is actually applicable, so the shadow verdict is meaningful.
	if err := in.ApplyPresentation(changes, testProposalDigest); err != nil {
		t.Fatalf("the shadow-cleared change did not apply: %v", err)
	}
	if got := BuildDoc(context.Background(), nil, in).MethodologyIntro; got != "WOULD-APPLY" {
		t.Fatalf("applied intro = %q", got)
	}
}

// The applied fields are optional: a baseline bundle serializes exactly as it
// did before the field existed, so old snapshots keep their digest.
func TestBaselineBundleOmitsAppliedPresentation(t *testing.T) {
	b := &Bundle{SchemaVersion: BundleSchemaVersion, Locale: "en-US"}
	raw, err := b.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := fields["applied_proposal_digest"]; ok {
		t.Fatalf("baseline bundle serialized an applied digest: %s", raw)
	}
	if _, ok := fields["applied_presentation_targets"]; ok {
		t.Fatalf("baseline bundle serialized applied targets: %s", raw)
	}
}
