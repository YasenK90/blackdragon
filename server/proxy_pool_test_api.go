package server

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/internal/proxyprobe"
)

// proxyPoolTest probes one pool entry through its proxy, records the result, and
// returns it. A dead proxy is an HTTP 200 with ok=false: the check ran, the proxy is
// just down — that is data, not an error.
func (s *Server) proxyPoolTest(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad proxy pool entry id")
		return
	}
	e, err := pg.GetProxyPoolEntry(id)
	if err != nil {
		proxyPoolStoreErr(w, err)
		return
	}
	egressIP, probeErr := probeProxyEgress(e.Address, 8*time.Second)
	okProbe := probeErr == nil && egressIP != ""
	if err := pg.SetProxyHealth(id, okProbe, egressIP); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	msg := ""
	if probeErr != nil {
		msg = probeErr.Error()
	}
	writeJSON(w, 200, map[string]any{"ok": okProbe, "egress_ip": egressIP, "error": msg})
}

// probeProxyEgress fetches the proxy's observable egress IP through it.
func probeProxyEgress(proxyAddr string, timeout time.Duration) (string, error) {
	client, err := proxyprobe.ClientFor(proxyAddr, timeout)
	if err != nil {
		return "", err
	}
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}
