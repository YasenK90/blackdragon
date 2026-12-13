package server

import (
	"context"
	"net/http"
	"time"

	"github.com/blackdragon/blackdragon/internal/proxyprobe"
)

// proxyPoolTest probes one pool entry through its proxy, records the result, and
// returns it. A dead proxy is an HTTP 200 with ok=false: the check ran, the proxy is
// just down — that is data, not an error. The "is it up" criteria live in
// proxyprobe.Probe (status + optional exit IP), not here.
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
		proxyPoolStoreErr(w, err) // maps sql.ErrNoRows -> 404, no store detail leaks
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res := proxyprobe.Probe(ctx, e.Address, "", "https://api.ipify.org")
	if err := pg.SetProxyHealth(id, res.OK, res.ExitIP); err != nil {
		proxyPoolStoreErr(w, err) // concurrent delete -> 404, not a leaked 500
		return
	}
	writeJSON(w, 200, map[string]any{"ok": res.OK, "egress_ip": res.ExitIP, "error": res.Error})
}
