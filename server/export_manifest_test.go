package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
)

// The export ZIP carries a top-level MANIFEST.json so a client hand-off is
// auditable: what is included, whether it is complete or partial, and the
// redaction state. "Partial" is honest — a confirmed finding with no reproduction
// makes the export partial, never silently complete.

func readZipManifest(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name == "MANIFEST.json" {
			rc, _ := f.Open()
			defer rc.Close()
			var m map[string]any
			if err := json.NewDecoder(rc).Decode(&m); err != nil {
				t.Fatalf("MANIFEST.json is not valid JSON: %v", err)
			}
			return m
		}
	}
	t.Fatal("MANIFEST.json missing from export ZIP")
	return nil
}

func buildExportZip(t *testing.T, findings []*db.DBFinding) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeFindingsEvidenceZip(&buf, findings, t.TempDir(), time.Now()); err != nil {
		t.Fatalf("writeFindingsEvidenceZip: %v", err)
	}
	return buf.Bytes()
}

func TestExportManifestComplete(t *testing.T) {
	f := &db.DBFinding{ID: 1, Status: "confirmed", Severity: "high", Summary: "x"}
	f.Reproduction = []byte(`{"steps":[{"request":"r"}]}`)
	m := readZipManifest(t, buildExportZip(t, []*db.DBFinding{f}))
	if m["complete"] != true {
		t.Fatalf("complete export should read complete=true, got %v", m["complete"])
	}
	if n, _ := m["finding_count"].(float64); n != 1 {
		t.Fatalf("finding_count = %v, want 1", m["finding_count"])
	}
}

func TestExportManifestPartialWhenUnproven(t *testing.T) {
	f := &db.DBFinding{ID: 2, Status: "confirmed", Severity: "critical", Summary: "no repro"}
	// no reproduction
	m := readZipManifest(t, buildExportZip(t, []*db.DBFinding{f}))
	if m["complete"] != false {
		t.Fatalf("a confirmed finding without reproduction must make the export partial, got complete=%v", m["complete"])
	}
}

var _ = io.Discard
