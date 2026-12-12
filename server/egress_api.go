package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// settingEgressMode names the egress mode setting (direct | proxy | vpn).
const settingEgressMode = "egress_mode"

// egressStatus answers GET /api/egress: the current egress mode plus the active
// proxy (masked) so the UI can show what target traffic leaves through.
func (s *Server) egressStatus(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	mode, ok, err := pg.GetSetting(settingEgressMode)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !ok || mode == "" {
		mode = db.EgressDirect
	}
	writeJSON(w, 200, map[string]any{
		"egress_mode":  mode,
		"global_proxy": maskedSecret(s.m.GlobalProxy()),
		"proxy_set":    s.m.GlobalProxy() != "",
	})
}

// putEgress sets the egress mode (validated) — direct | proxy | vpn.
func (s *Server) putEgress(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		EgressMode string `json:"egress_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.EgressMode))
	if err := db.ValidateEgressMode(mode); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := pg.SetSetting(settingEgressMode, mode); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"egress_mode": mode})
}
