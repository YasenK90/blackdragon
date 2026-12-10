package server

import (
	"net/http"
	"strings"

	"github.com/blackdragon/blackdragon/internal/remediation"
)

// Pusher transports a drafted remediation to a VCS (clone → branch → commit →
// push → create PR). The default is a no-op that just returns the draft, so the
// engine produces the PR plan today and a real backend slots in later without
// changing the handler. A nil Pusher means "draft only".
type Pusher interface {
	Push(draft remediation.Draft) (url string, err error)
}

// remediationDraftHandler: POST /api/exploration/findings/{id}/remediation
// Loads the finding, refuses unless it is a proven confirmed vulnerability, and
// returns the drafted PR (branch/title/body) or a named refusal. It never pushes
// by default — the Pusher is nil unless a backend is configured.
func (s *Server) remediationDraftHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil || f == nil {
		writeErr(w, 404, "finding not found")
		return
	}
	rf := remediation.Finding{
		ID:        f.ID,
		VulnClass: f.VulnClass,
		Name:      f.Name,
		Summary:   f.Summary,
		Severity:  f.Severity,
		Status:    f.Status,
	}
	// Evidence = the finding's reproduction/PoC markdown (always populated by
	// GetFinding; TrafficBindings are export-only). A confirmed finding with an
	// empty PoC is refused by Remediable.
	if ev := strings.TrimSpace(f.Evidence); ev != "" {
		rf.Evidence = []string{ev}
	}
	if err := remediation.Remediable(rf); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	draft, err := remediation.Plan(rf)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// No live push in this increment: return the draft. A configured Pusher (a
	// later increment) would push here and return the PR URL.
	writeJSON(w, 200, map[string]any{
		"branch":         draft.Branch,
		"commit_message": draft.CommitMessage,
		"title":          draft.Title,
		"body":           draft.Body,
		"pushed":         false,
	})
}
