package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/blackdragon/blackdragon/internal/mihomo"
)

// With no mihomo binary in the data dir, the VPN status endpoint reports the honest
// not-installed / not-running state (200, never an error).
func TestVpnStatusReportsNotInstalled(t *testing.T) {
	dir := t.TempDir()
	s := &Server{vpn: mihomo.New(dir)}
	rec := httptest.NewRecorder()
	s.vpnStatus(rec, httptest.NewRequest(http.MethodGet, "/api/egress/vpn", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got VpnStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Installed {
		t.Fatal("installed = true with no binary")
	}
	if got.Running {
		t.Fatal("running = true with no kernel")
	}
}
