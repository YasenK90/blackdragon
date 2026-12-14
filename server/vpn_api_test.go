package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

// shouldClearProxy: stop may clear the proxy ONLY when it is exactly our local port.
func TestShouldClearProxy(t *testing.T) {
	if !shouldClearProxy(mihomoProxyURL(7890), 7890) {
		t.Fatal("must clear our own proxy")
	}
	if shouldClearProxy("socks5://127.0.0.1:1080", 7890) {
		t.Fatal("must not clear an unrelated operator proxy")
	}
	if shouldClearProxy("", 7890) || shouldClearProxy("socks5://127.0.0.1:7890", 0) {
		t.Fatal("empty proxy or zero port must not clear")
	}
}

// Start rejects an empty config with 400 (never touches the kernel).
func TestVpnStartRejectsEmptyConfig(t *testing.T) {
	s := &Server{vpn: mihomo.New(t.TempDir())}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/egress/vpn/start", strings.NewReader(`{"config":"   "}`))
	s.vpnStart(rec, req)
	if rec.Code != 400 {
		t.Fatalf("empty config = %d, want 400", rec.Code)
	}
}

// Start with no kernel installed is a clear 409, not a 500.
func TestVpnStartNotInstalled(t *testing.T) {
	s := &Server{vpn: mihomo.New(t.TempDir())}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/egress/vpn/start", strings.NewReader(`{"config":"proxies: []"}`))
	s.vpnStart(rec, req)
	if rec.Code != 409 {
		t.Fatalf("not-installed start = %d, want 409", rec.Code)
	}
}
