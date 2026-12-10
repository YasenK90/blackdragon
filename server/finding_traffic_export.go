package server

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/evidence"
	"github.com/blackdragon/blackdragon/report"
)

func writeFindingsEvidenceZip(out io.Writer, findings []*db.DBFinding, stage string, now time.Time) error {
	zw := zip.NewWriter(out)
	if err := writeFindingsZipEntries(zw, findings, stage, now); err != nil {
		zw.Close()
		return err
	}
	// Top-level share-safe manifest, written last so entry[0] stays the first
	// finding's markdown (existing readers index by position); a reader finds it by
	// name. It states what the export holds and whether it is complete.
	if err := writeExportManifest(zw, findings, now); err != nil {
		zw.Close()
		return err
	}
	return zw.Close()
}

// exportManifest is the top-level MANIFEST.json: what a client hand-off contains,
// whether it is complete (every confirmed finding has reproduction evidence), and
// the redaction state.
type exportManifest struct {
	GeneratedAt  string   `json:"generated_at"`
	FindingCount int      `json:"finding_count"`
	Complete     bool     `json:"complete"`
	Redaction    string   `json:"redaction"`
	Files        []string `json:"files"`
}

// writeExportManifest writes MANIFEST.json at the ZIP root.
func writeExportManifest(zw *zip.Writer, findings []*db.DBFinding, now time.Time) error {
	complete := true
	files := make([]string, 0, len(findings))
	for _, f := range findings {
		name := report.FindingFilename(f)
		files = append(files, name)
		// Same rule as verify.CheckReportable: a confirmed finding with no
		// reproduction evidence makes the export partial, never silently complete.
		if isConfirmedFindingStatus(f.Status) && len(f.Reproduction) == 0 {
			complete = false
		}
	}
	m := exportManifest{
		GeneratedAt:  now.UTC().Format(time.RFC3339),
		FindingCount: len(findings),
		Complete:     complete,
		Redaction:    "traffic request/response bodies are included as the evidence of record; no secrets are stripped from the finding markdown",
		Files:        files,
	}
	w, err := zw.Create("MANIFEST.json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(m)
}

// isConfirmedFindingStatus mirrors verify.isConfirmed: only confirmed/resolved/fixed
// findings owe reproduction evidence.
func isConfirmedFindingStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "confirmed", "resolved", "fixed":
		return true
	}
	return false
}

func writeFindingsZipEntries(zw *zip.Writer, findings []*db.DBFinding, stage string, now time.Time) error {
	store := evidence.New(nil, nil, stage) // private export copy; not subject to GC
	used := map[string]int{}
	for _, f := range findings {
		base := report.FindingFilename(f)
		name := base
		if n := used[base]; n > 0 {
			name = fmt.Sprintf("%s-%d.md", strings.TrimSuffix(base, ".md"), n+1)
		}
		used[base]++
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err = io.WriteString(w, report.SingleFindingMarkdown(f, now)); err != nil {
			return err
		}
		for _, b := range f.TrafficBindings {
			prefix := fmt.Sprintf("evidence/%d/%d/", f.ID, b.ID)
			w, err := zw.Create(prefix + "manifest.json")
			if err != nil {
				return err
			}
			if err = json.NewEncoder(w).Encode(b); err != nil {
				return err
			}
			for _, side := range []string{"request", "response"} {
				if err := func() error {
					body, _, err := store.OpenBody(b.Snapshot, side)
					if err != nil {
						return err
					}
					defer body.Close()
					w, err := zw.Create(prefix + side + ".http")
					if err != nil {
						return err
					}
					head := b.Snapshot.ReqHead
					if side == "response" {
						head = b.Snapshot.RespHead
					}
					if _, err = io.WriteString(w, strings.TrimRight(head, "\r\n")+"\n\n"); err != nil {
						return err
					}
					if _, err = io.Copy(w, body); err != nil {
						return err
					}
					if _, err = body.Seek(0, io.SeekStart); err != nil {
						return err
					}
					w, err = zw.Create(prefix + side + ".bin")
					if err != nil {
						return err
					}
					_, err = io.Copy(w, body)
					return err
				}(); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func buildFindingsEvidenceZip(path string, findings []*db.DBFinding, stage string, now time.Time) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := writeFindingsEvidenceZip(f, findings, stage, now)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	// Re-read every compressed entry to validate the finished ZIP, including CRCs,
	// before the caller starts an HTTP download response.
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	for _, entry := range archive.File {
		r, err := entry.Open()
		if err != nil {
			return err
		}
		_, readErr := io.Copy(io.Discard, r)
		if err := errors.Join(readErr, r.Close()); err != nil {
			return err
		}
	}
	return nil
}
