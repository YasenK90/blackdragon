package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// profileKeyDTO is the wire shape of a pool key: never the raw key, only the hint.
type profileKeyDTO struct {
	ID         int64  `json:"id"`
	ProfileID  int64  `json:"profile_id"`
	Label      string `json:"label"`
	APIKeyHint string `json:"api_key_hint"`
	Enabled    bool   `json:"enabled"`
	Weight     int    `json:"weight"`
}

func toProfileKeyDTO(k db.ProfileKey) profileKeyDTO {
	return profileKeyDTO{ID: k.ID, ProfileID: k.ProfileID, Label: k.Label, APIKeyHint: k.APIKeyHint, Enabled: k.Enabled, Weight: k.Weight}
}

// GET /api/llm/profiles/{id}/keys — the credential pool of a profile (hints only).
func (s *Server) llmProfileKeysList(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad profile id")
		return
	}
	keys, err := pg.ListProfileKeys(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]profileKeyDTO, 0, len(keys))
	for _, k := range keys {
		out = append(out, toProfileKeyDTO(k))
	}
	writeJSON(w, 200, map[string]any{"keys": out})
}

// POST /api/llm/profiles/{id}/keys — add a key to the pool.
func (s *Server) llmProfileKeyAdd(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad profile id")
		return
	}
	var req struct {
		Label   string `json:"label"`
		APIKey  string `json:"api_key"`
		Enabled *bool  `json:"enabled"`
		Weight  int    `json:"weight"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.APIKey) == "" {
		writeErr(w, 400, "api_key is required")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	k, err := pg.AddProfileKey(id, req.Label, req.APIKey, "", enabled, req.Weight)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"key": toProfileKeyDTO(k)})
}

// DELETE /api/llm/profiles/{id}/keys/{kid} — remove a key from the pool.
func (s *Server) llmProfileKeyDelete(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	kid, ok := pathInt(r, "kid")
	if !ok {
		writeErr(w, 400, "bad key id")
		return
	}
	if err := pg.DeleteProfileKey(kid); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": true})
}

// POST /api/llm/profiles/{id}/strategy — set the profile's routing strategy.
func (s *Server) llmProfileStrategy(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad profile id")
		return
	}
	var req struct {
		Strategy string `json:"strategy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	if err := pg.SetProfileStrategy(id, strings.TrimSpace(req.Strategy)); err != nil {
		writeErr(w, 400, err.Error()) // invalid strategy -> 400
		return
	}
	writeJSON(w, 200, map[string]any{"strategy": req.Strategy})
}
