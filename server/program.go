package server

import (
	"encoding/json"
	"net/http"

	"github.com/blackdragon/blackdragon/internal/programimport"
)

// programFetcher returns the configured platform client, or nil when none is wired
// (a real HackerOne/Bugcrowd client is a later increment). Kept as a seam so the
// live client slots in without touching the handlers.
func (s *Server) programFetcher() programimport.Fetcher {
	return nil
}

// GET /api/programs — imported programs (company + scope + payout/rules metadata).
func (s *Server) programList(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	ps, err := pg.ListPrograms()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"programs": ps})
}

// POST /api/programs/import — body {handle, platform}. With no platform client
// wired this is an honest 501, never a fake success.
func (s *Server) programImport(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		Handle   string                `json:"handle"`
		Platform string                `json:"platform"`
		Program  *programimport.Program `json:"program"` // inline payload: no client needed
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	// Inline payload path: import real data without a platform client (testable now).
	if req.Program != nil {
		res, err := programimport.ImportInline(r.Context(), pg, *req.Program)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, res)
		return
	}
	f := s.programFetcher()
	if f == nil {
		writeErr(w, 501, "program import: no platform client configured; POST an inline {\"program\":{...}} to import from provided data")
		return
	}
	if req.Handle == "" {
		writeErr(w, 400, "handle is required (or POST an inline program)")
		return
	}
	res, err := programimport.Import(r.Context(), pg, f, req.Handle, req.Platform)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, res)
}
