package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// The key-pool DTO must never carry the raw key; only the masked hint.
func TestProfileKeyDTOMasksKey(t *testing.T) {
	k := db.ProfileKey{ID: 1, ProfileID: 2, Label: "main", APIKey: "sk-live-secret", APIKeyHint: "sk-…ret", Enabled: true, Weight: 1}
	b, _ := json.Marshal(toProfileKeyDTO(k))
	if strings.Contains(string(b), "sk-live-secret") {
		t.Fatalf("raw key leaked: %s", b)
	}
	if !strings.Contains(string(b), "api_key_hint") {
		t.Fatalf("hint missing: %s", b)
	}
}

// setStrategy validates the value: an unknown strategy is a 400, not silently accepted.
func TestSetStrategyRejectsUnknown(t *testing.T) {
	s := &Server{m: &Manager{}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/llm/profiles/1/strategy", strings.NewReader(`{"strategy":"bogus"}`))
	s.llmProfileStrategy(rec, req) // no DB -> pg nil path should not 200 a bogus value
	if rec.Code == 200 {
		t.Fatalf("bogus strategy accepted: %d", rec.Code)
	}
}
