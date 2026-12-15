package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeContentDigest is the digest of a file the test wrote by hand.
func sha256Hex(t *testing.T, b []byte) string {
	t.Helper()
	return contentDigest(b)
}

// The bundle digest must be stable across calls and independent of the order
// the maps were populated in — a digest that changes between two identical
// resolutions cannot identify which inputs produced a report.
func TestBundleDigestStableAndOrderIndependent(t *testing.T) {
	a := &Bundle{
		Revision:      "rev-1",
		Locale:        "en-US",
		SchemaVersion: 1,
		TemplateDigests: map[string]string{
			"skeleton/en-US/tools.json":     "aaa",
			"skeleton/en-US/standards.json": "bbb",
		},
	}
	b := &Bundle{
		Revision:      "rev-1",
		Locale:        "en-US",
		SchemaVersion: 1,
		TemplateDigests: map[string]string{
			"skeleton/en-US/standards.json": "bbb",
			"skeleton/en-US/tools.json":     "aaa",
		},
	}
	if a.Digest() != b.Digest() {
		t.Fatalf("digest depends on map insertion order: %s vs %s", a.Digest(), b.Digest())
	}
	if a.Digest() != a.Digest() {
		t.Fatalf("digest is not stable across calls")
	}
	// A one-byte change to any recorded input changes the digest.
	b.TemplateDigests["skeleton/en-US/tools.json"] = "aab"
	if a.Digest() == b.Digest() {
		t.Fatalf("digest ignores a changed template")
	}
}

// Resolving a bundle reads the skill files once. Editing a file afterwards must
// not change the already-resolved bundle (or the content it resolved), and a
// second resolution must see the edit and produce a different digest.
func TestResolveBundleSnapshotsContent(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	first, sc := ResolveBundle(dir, "en-US", nil)
	if first == nil || sc == nil {
		t.Fatal("ResolveBundle returned nil")
	}
	firstDigest := first.Digest()
	firstIntro := sc.MethodologyIntro

	// Edit a file that the first resolution already read.
	edited := `{"intro":"AFTER-RESOLVE","phases":[{"name":"Phase X","desc":"custom"}]}`
	p := filepath.Join(dir, reportSkillName, "skeleton", "en-US", "methodology.json")
	if err := os.WriteFile(p, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if sc.MethodologyIntro != firstIntro {
		t.Fatalf("resolved content changed after a file edit: %q", sc.MethodologyIntro)
	}
	if first.Digest() != firstDigest {
		t.Fatalf("resolved bundle digest changed after a file edit")
	}

	second, sc2 := ResolveBundle(dir, "en-US", nil)
	if second.Digest() == firstDigest {
		t.Fatalf("second resolution ignored the edit — digest still %s", firstDigest)
	}
	if sc2.MethodologyIntro != "AFTER-RESOLVE" {
		t.Fatalf("second resolution did not read the edit: %q", sc2.MethodologyIntro)
	}
}

// Every skeleton and prompt file the loader consumes records whether the
// editable file or the built-in default was used, so a report can say which
// content it was actually built from.
func TestResolveBundleRecordsFallbackDecisions(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	wantFiles := []string{
		"prompts/report-level.tmpl",
		"prompts/vuln-narrative.tmpl",
		"skeleton/en-US/methodology.json",
		"skeleton/en-US/tools.json",
		"skeleton/en-US/standards.json",
		"skeleton/en-US/checklist.json",
		"skeleton/en-US/personnel.json",
	}
	b, _ := ResolveBundle(dir, "en-US", nil)
	byFile := map[string]FallbackDecision{}
	for _, d := range b.FallbackDecisions {
		byFile[d.File] = d
	}
	for _, f := range wantFiles {
		d, ok := byFile[f]
		if !ok {
			t.Fatalf("no fallback decision recorded for %s (have %v)", f, keysOfDecisions(b.FallbackDecisions))
		}
		if d.Source != "file" {
			t.Errorf("%s: source = %q, want file", f, d.Source)
		}
		if d.Digest == "" {
			t.Errorf("%s: recorded no digest", f)
		}
	}

	// A missing file falls back to builtin and says why.
	if err := os.Remove(filepath.Join(dir, reportSkillName, "skeleton", "en-US", "tools.json")); err != nil {
		t.Fatal(err)
	}
	b, _ = ResolveBundle(dir, "en-US", nil)
	found := false
	for _, d := range b.FallbackDecisions {
		if strings.HasSuffix(d.File, "skeleton/en-US/tools.json") {
			found = true
			if d.Source != "builtin" || d.Reason != "missing" {
				t.Fatalf("missing file decision = %+v, want builtin/missing", d)
			}
		}
	}
	if !found {
		t.Fatal("missing file produced no decision")
	}

	// A corrupt file falls back to builtin and says why.
	corrupt := filepath.Join(dir, reportSkillName, "skeleton", "en-US", "methodology.json")
	if err := os.WriteFile(corrupt, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ = ResolveBundle(dir, "en-US", nil)
	for _, d := range b.FallbackDecisions {
		if strings.HasSuffix(d.File, "skeleton/en-US/methodology.json") {
			if d.Source != "builtin" || d.Reason != "unparseable" {
				t.Fatalf("corrupt file decision = %+v, want builtin/unparseable", d)
			}
			return
		}
	}
	t.Fatal("corrupt file produced no decision")
}

// With no editable skill directory at all, every file is the built-in default.
func TestResolveBundleBuiltinOnly(t *testing.T) {
	b, sc := ResolveBundle("", "zh-CN", nil)
	if sc == nil || b == nil {
		t.Fatal("ResolveBundle(\"\") returned nil")
	}
	if len(b.FallbackDecisions) == 0 {
		t.Fatal("builtin-only bundle recorded no decisions")
	}
	for _, d := range b.FallbackDecisions {
		if d.Source != "builtin" {
			t.Fatalf("%s: source = %q with no skill dir, want builtin", d.File, d.Source)
		}
	}
	if len(b.TemplateDigests) != 0 {
		t.Fatalf("builtin-only bundle recorded template digests: %v", b.TemplateDigests)
	}
}

func keysOfDecisions(ds []FallbackDecision) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.File)
	}
	return out
}

// Attaching a bundle must not change what the renderer produces: the bundle is
// a record of the inputs, never an input itself. Two builds of the same input
// — one with a bundle attached, one without — must serialize identically.
func TestBundleDoesNotChangeRenderedDoc(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	in := func() *GenInput {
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
	plain, err := json.MarshalIndent(BuildDoc(context.Background(), nil, in()), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	withBundle := in()
	b, _ := ResolveBundle(dir, "en-US", nil)
	withBundle.Bundle = b
	bundled, err := json.MarshalIndent(BuildDoc(context.Background(), nil, withBundle), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != string(bundled) {
		t.Fatalf("bundle changed the rendered document")
	}
}

// A generation must render from the content its bundle recorded, not from
// whatever is on disk when rendering starts. Freezing the inputs means an edit
// that lands between resolution and assembly cannot change this report — the
// correction applies to the next job only.
func TestResolvedInputsAreUsedForRendering(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}
	in := &GenInput{
		CompanyName: "Acme Security",
		ClientName:  "Client",
		ProjectName: "Project",
		Locale:      "en-US",
		SkillDir:    dir,
		Findings: []FindingInput{
			{FindingID: 1, VulnClass: "xss", Severity: "high", Summary: "x", PoC: "p"},
		},
	}
	// Freeze the inputs, then edit the skeleton before assembly runs.
	ResolveGenInput(in)
	if in.Bundle == nil {
		t.Fatal("ResolveGenInput did not attach a bundle")
	}
	edited := `{"intro":"EDITED-AFTER-RESOLVE","phases":[{"name":"Phase X","desc":"custom"}]}`
	p := filepath.Join(dir, reportSkillName, "skeleton", "en-US", "methodology.json")
	if err := os.WriteFile(p, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	doc := BuildDoc(context.Background(), nil, in)
	if doc.MethodologyIntro == "EDITED-AFTER-RESOLVE" {
		t.Fatal("render read the post-resolution edit; the frozen inputs were not used")
	}
	if doc.MethodologyIntro != methodologyIntro("en-US") && doc.MethodologyIntro == "" {
		t.Fatalf("methodology intro = %q", doc.MethodologyIntro)
	}
}

// The fallback decision list is per-locale: resolving zh-CN must describe the
// zh-CN files, not another locale's. A bundle that named the wrong files would
// claim to record inputs the generation never read.
func TestResolveBundleDecisionsFollowLocale(t *testing.T) {
	b, _ := ResolveBundle("", "zh-TW", nil)
	if b.Locale != "zh-TW" {
		t.Fatalf("bundle locale = %q", b.Locale)
	}
	for _, d := range b.FallbackDecisions {
		if strings.Contains(d.File, "skeleton/zh-CN/") || strings.Contains(d.File, "skeleton/en-US/") {
			t.Fatalf("zh-TW bundle recorded another locale's file: %s", d.File)
		}
	}
	found := false
	for _, d := range b.FallbackDecisions {
		if strings.Contains(d.File, "skeleton/zh-TW/tools.json") {
			found = true
		}
	}
	if !found {
		t.Fatalf("zh-TW bundle did not record its own tools.json: %v", keysOfDecisions(b.FallbackDecisions))
	}
}
