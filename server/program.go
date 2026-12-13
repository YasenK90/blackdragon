package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/blackdragon/blackdragon/db"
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
		Handle   string                 `json:"handle"`
		Platform string                 `json:"platform"`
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

// GET /api/programs/{id} — one program with its scope rows and exclusions.
func (s *Server) programDetail(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid id")
		return
	}
	c, err := pg.Companies().GetCompany(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if c == nil {
		writeErr(w, 404, "program not found")
		return
	}
	rows, err := pg.Companies().GetScope(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	scope := make([]map[string]string, 0, len(rows))
	for _, sr := range rows {
		v := sr.Value
		if v == "" {
			v = sr.Domain
		}
		if v == "" {
			v = sr.Net
		}
		scope = append(scope, map[string]string{"kind": sr.Kind, "value": v})
	}
	ex, err := pg.CompanyExclusions(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	// Program metadata straight from the company row.
	var meta db.ProgramMeta
	meta.CompanyID = c.ID
	meta.Name = c.Name
	if err := pg.QueryRow(`SELECT COALESCE(program_handle,''), COALESCE(program_platform,''),
		COALESCE(reward_min,0)::float8, COALESCE(reward_max,0)::float8, COALESCE(rules,'')
		FROM companies WHERE id=$1`, id).
		Scan(&meta.Handle, &meta.Platform, &meta.RewardMin, &meta.RewardMax, &meta.Rules); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "program not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	if meta.Handle == "" {
		writeErr(w, 404, "company is not an imported program")
		return
	}
	if ex == nil {
		ex = []string{}
	}
	writeJSON(w, 200, map[string]any{"program": meta, "scope": scope, "exclusions": ex})
}

// PUT /api/programs/{id}/exclusions — replace the program's exclusion patterns.
// Rejects empty/over-broad patterns (never imports "everything").
func (s *Server) programSetExclusions(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid id")
		return
	}
	var req struct {
		Exclusions *[]string `json:"exclusions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	// A missing key is not "clear all": require an explicit list so a malformed body
	// cannot silently widen the target gate.
	if req.Exclusions == nil {
		writeErr(w, 400, "exclusions field is required (send [] to clear)")
		return
	}
	for _, p := range *req.Exclusions {
		if !programimport.ValidExclusion(p) {
			writeErr(w, 400, "invalid exclusion pattern: "+p+" (empty or over-broad)")
			return
		}
	}
	if err := pg.SetCompanyExclusions(id, *req.Exclusions); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ex, err := pg.CompanyExclusions(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if ex == nil {
		ex = []string{}
	}
	writeJSON(w, 200, map[string]any{"exclusions": ex})
}
