package server

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// After the rebrand the admin username is "BlackDragon", but the legacy "ARTEX"
// must still authenticate the same password so no one is locked out.
func TestLoginAcceptsOldAndNewUsername(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("good-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	getSetting := func(key string) (string, bool, error) {
		if key != authPassKey {
			return "", false, nil
		}
		return string(hash), true, nil
	}
	clk := newFakeClock()
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef"), loginLimit: newLoginLimiter(clk.now), pwdLimit: newLoginLimiter(clk.now)}
	post := func(username, password string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
		r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(body))
		r.RemoteAddr = "10.0.0.9:1234"
		w := httptest.NewRecorder()
		s.login(w, r, getSetting)
		return w
	}
	for _, u := range []string{"BlackDragon", "ARTEX"} {
		if w := post(u, "good-password-123"); w.Code != 200 {
			t.Fatalf("username %q: status=%d want 200; body=%s", u, w.Code, w.Body.String())
		}
	}
	if w := post("someone-else", "good-password-123"); w.Code != 401 {
		t.Fatalf("wrong username must 401, got %d", w.Code)
	}
}
