package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/internal/mihomo"
)

// VpnStatus is the secret-free view of the mihomo kernel for the VPN tab.
type VpnStatus struct {
	Installed bool     `json:"installed"`
	Running   bool     `json:"running"`
	Port      int      `json:"port"`
	PID       int      `json:"pid"`
	Outbound  string   `json:"outbound,omitempty"`
	Mode      string   `json:"mode,omitempty"`
	Nodes     []string `json:"nodes,omitempty"`
	StartedAt string   `json:"started_at,omitempty"`
	Version   string   `json:"version,omitempty"`
	LastError string   `json:"last_error,omitempty"`
}

func toVpnStatus(st mihomo.Status) VpnStatus {
	return VpnStatus{
		Installed: st.Installed, Running: st.Running, Port: st.Port, PID: st.PID,
		Outbound: st.Outbound, Mode: st.Mode, Nodes: st.Nodes,
		StartedAt: st.StartedAt, Version: st.Version, LastError: st.LastError,
	}
}

// mihomoProxyURL is the local mixed-port URL the VPN becomes the global proxy on.
func mihomoProxyURL(port int) string { return fmt.Sprintf("socks5://127.0.0.1:%d", port) }

// shouldClearProxy reports whether Stop may clear global_proxy: only when it is
// exactly the mihomo local port we set, never an operator-set upstream.
func shouldClearProxy(current string, port int) bool {
	return port > 0 && strings.TrimSpace(current) == mihomoProxyURL(port)
}

// GET /api/egress/vpn — kernel installed/running state (no config, no secrets).
func (s *Server) vpnStatus(w http.ResponseWriter, r *http.Request) {
	if s.vpn == nil {
		writeJSON(w, 200, VpnStatus{})
		return
	}
	writeJSON(w, 200, toVpnStatus(s.vpn.Status()))
}

// POST /api/egress/vpn/start {config} — run the Clash/WireGuard config in mihomo,
// then point global_proxy at its local mixed-port so target traffic egresses via
// the VPN. A failed start stops the kernel and clears the proxy (no half-up route).
func (s *Server) vpnStart(w http.ResponseWriter, r *http.Request) {
	if s.vpn == nil {
		writeErr(w, 503, "vpn unavailable")
		return
	}
	var req struct {
		Config string `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	if strings.TrimSpace(req.Config) == "" {
		writeErr(w, 400, "config is required")
		return
	}
	if !s.vpn.Status().Installed {
		writeErr(w, 409, "mihomo kernel is not installed; install it first")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	st, err := s.vpn.Start(ctx, req.Config, "", 0, mihomo.StartOptions{})
	if err != nil {
		_ = s.vpn.Stop()
		_ = s.m.SetGlobalProxy("")
		writeErr(w, 400, "vpn start failed: "+err.Error())
		return
	}
	if err := s.m.SetGlobalProxy(mihomoProxyURL(st.Port)); err != nil {
		_ = s.vpn.Stop()
		writeErr(w, 500, "set global proxy: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "port": st.Port, "status": toVpnStatus(s.vpn.Status())})
}

// POST /api/egress/vpn/stop — stop the kernel and clear global_proxy only if it
// still points at our own local port.
func (s *Server) vpnStop(w http.ResponseWriter, r *http.Request) {
	if s.vpn == nil {
		writeErr(w, 503, "vpn unavailable")
		return
	}
	port := s.vpn.Status().Port
	if err := s.vpn.Stop(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if shouldClearProxy(s.m.GlobalProxy(), port) {
		if err := s.m.SetGlobalProxy(""); err != nil {
			writeErr(w, 500, "clear global proxy: "+err.Error())
			return
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "status": toVpnStatus(s.vpn.Status())})
}
