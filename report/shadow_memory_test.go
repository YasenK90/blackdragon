package report

// Shadow-mode memory selection: the bundle records which revisions the selector
// chose, and nothing else changes. These tests pin the Phase 4 exit gate — a
// generation with a selection renders byte-identically to one without — and keep
// the Phase 3 default (no recorded ids) intact.

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// shadowGenInput is the fixture TestBundleDoesNotChangeRenderedDoc uses, so both
// tests describe the same generation.
func shadowGenInput(dir string) *GenInput {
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

func marshalDoc(t *testing.T, in *GenInput) []byte {
	t.Helper()
	raw, err := json.MarshalIndent(BuildDoc(context.Background(), nil, in), "", "  ")
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	return raw
}

// Recording a selection must not change what the renderer produces: the bundle
// is a record of the inputs, and the renderer reads no memory. The two bundles
// describe different input sets, so their digests differ even though the
// documents are identical.
func TestShadowSelectionDoesNotChangeRenderedDoc(t *testing.T) {
	dir := t.TempDir()
	if err := SeedSkillFiles(dir); err != nil {
		t.Fatalf("seed: %v", err)
	}

	baseline := shadowGenInput(dir)
	ResolveGenInput(baseline)

	shadow := shadowGenInput(dir)
	shadow.SetBundleMemoryIDs([]int64{7, 3, 5})
	ResolveGenInput(shadow)

	baseDoc := marshalDoc(t, baseline)
	shadowDoc := marshalDoc(t, shadow)
	if !bytes.Equal(baseDoc, shadowDoc) {
		t.Fatalf("recording a selection changed the rendered document:\n--- baseline ---\n%s\n--- shadow ---\n%s",
			baseDoc, shadowDoc)
	}

	if len(baseline.Bundle.MemoryRevisionIDs) != 0 {
		t.Fatalf("baseline bundle recorded ids %v, want none", baseline.Bundle.MemoryRevisionIDs)
	}
	// The bundle records exactly the selected ids. The field keeps the order the
	// selector produced; CanonicalJSON sorts them, and that sorted form is what
	// the digest covers.
	if want := []int64{7, 3, 5}; !reflect.DeepEqual(shadow.Bundle.MemoryRevisionIDs, want) {
		t.Fatalf("recorded ids = %v, want %v", shadow.Bundle.MemoryRevisionIDs, want)
	}
	raw, err := shadow.Bundle.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	if !bytes.Contains(raw, []byte(`"memory_revision_ids":[3,5,7]`)) {
		t.Fatalf("canonical bundle does not record the sorted ids: %s", raw)
	}

	if baseline.Bundle.Digest() == shadow.Bundle.Digest() {
		t.Fatal("bundle digest ignores the recorded selection")
	}
}

// Without a recorded selection the bundle stays empty — Phase 3 behavior, and
// the state every generation still runs in until shadow wiring lands.
func TestBundleMemoryIDsDefaultEmpty(t *testing.T) {
	in := shadowGenInput("")
	ResolveGenInput(in)
	if len(in.Bundle.MemoryRevisionIDs) != 0 {
		t.Fatalf("default bundle recorded ids %v, want none", in.Bundle.MemoryRevisionIDs)
	}
	raw, err := in.Bundle.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	if bytes.Contains(raw, []byte("memory_revision_ids")) {
		t.Fatalf("default canonical bundle mentions memory ids: %s", raw)
	}
}
