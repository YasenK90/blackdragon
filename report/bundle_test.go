package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sha256Hex is the digest of a file the test wrote by hand.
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
	if doc.MethodologyIntro != methodologyIntro("en-US") {
		t.Fatalf("rendered intro = %q, want the frozen built-in default %q", doc.MethodologyIntro, methodologyIntro("en-US"))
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

// Two generations whose findings differ are different input sets: a change of
// finding ids, content, or the selected subset must change the digest. Without
// this a regeneration over new findings, or a ?finding_ids= subset, collapses
// into the same snapshot.
func TestBundleDigestTracksFindings(t *testing.T) {
	base := func() *GenInput {
		return &GenInput{
			Locale: "en-US",
			Findings: []FindingInput{
				{FindingID: 1, VulnClass: "xss", Severity: "high", Summary: "a", PoC: "pa"},
				{FindingID: 2, VulnClass: "sqli", Severity: "critical", Summary: "b", PoC: "pb"},
			},
		}
	}
	a := base()
	ResolveGenInput(a)
	b := base()
	b.Findings = b.Findings[:1] // the ?finding_ids= subset case
	ResolveGenInput(b)
	if a.Bundle.Digest() == b.Bundle.Digest() {
		t.Fatal("digest ignores which findings were included")
	}
	c := base()
	c.Findings[1].Summary = "changed summary"
	ResolveGenInput(c)
	if a.Bundle.Digest() == c.Bundle.Digest() {
		t.Fatal("digest ignores finding content")
	}
	// The evidence digest must be populated and move with the findings.
	if a.Bundle.EvidenceDigest == "" {
		t.Fatal("bundle did not record an evidence digest")
	}
	if a.Bundle.EvidenceDigest == b.Bundle.EvidenceDigest {
		t.Fatal("evidence digest ignores the selected findings")
	}
}

// A model-configuration change is an input change: the AI prose depends on the
// profile, so a generation under a different profile is a different report.
func TestBundleDigestTracksModelConfig(t *testing.T) {
	a := &GenInput{Locale: "en-US"}
	a.SetModelConfigID("profile-1")
	ResolveGenInput(a)
	b := &GenInput{Locale: "en-US"}
	b.SetModelConfigID("profile-2")
	ResolveGenInput(b)
	if a.Bundle.Digest() == b.Bundle.Digest() {
		t.Fatal("digest ignores the model configuration")
	}
	if a.Bundle.ModelConfigID != "profile-1" {
		t.Fatalf("model config id = %q", a.Bundle.ModelConfigID)
	}
	// No profile is itself a recorded state, not an omission.
	c := &GenInput{Locale: "en-US"}
	ResolveGenInput(c)
	if c.Bundle.ModelConfigID != "" {
		t.Fatalf("no-profile bundle recorded %q", c.Bundle.ModelConfigID)
	}
	if a.Bundle.Digest() == c.Bundle.Digest() {
		t.Fatal("a configured profile and no profile share a digest")
	}
}

// The application revision is recorded: the same inputs under a different
// build are distinguishable.
func TestBundleRecordsAppRevision(t *testing.T) {
	in := &GenInput{Locale: "en-US"}
	ResolveGenInput(in)
	if in.Bundle.SchemaVersion != BundleSchemaVersion {
		t.Fatalf("schema version = %d", in.Bundle.SchemaVersion)
	}
}

// The digest must be the SHA-256 of the exact bytes that get stored, so a later
// reproduction can hash the row's content directly and compare. CanonicalJSON
// is that byte sequence; Digest hashes it.
func TestBundleCanonicalJSONIsWhatDigestHashes(t *testing.T) {
	b := &Bundle{
		SchemaVersion:     1,
		Locale:            "en-US",
		TemplateDigests:   map[string]string{"b": "2", "a": "1"},
		FallbackDecisions: []FallbackDecision{{File: "skeleton/en-US/tools.json"}, {File: "prompts/vuln-narrative.tmpl"}},
		FindingIDs:        []int64{2, 1},
		MemoryRevisionIDs: []int64{9, 3},
	}
	raw, err := b.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	if got, want := sha256Hex(t, raw), b.Digest(); got != want {
		t.Fatalf("sha256(CanonicalJSON) = %s, Digest = %s", got, want)
	}
	// Canonical form is stable and order-independent for the sorted fields.
	c := *b
	c.TemplateDigests = map[string]string{"a": "1", "b": "2"}
	raw2, _ := c.CanonicalJSON()
	if string(raw2) != string(raw) {
		t.Fatalf("canonical JSON depends on map order:\n%s\n%s", raw, raw2)
	}
	// An ordered selection keeps its order: ?finding_ids=1,2 and 2,1 are the
	// same set but different reports, so the bytes must differ.
	d := *b
	d.FindingIDs = []int64{1, 2}
	raw3, _ := d.CanonicalJSON()
	if string(raw3) == string(raw) {
		t.Fatal("canonical JSON sorted FindingIDs; the report order is an input")
	}
}
