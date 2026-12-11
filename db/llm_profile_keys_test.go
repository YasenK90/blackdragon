package db

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The credential pool: one profile may hold N keys; the existing single
// llm_profiles.api_key migrates into one "default" row. The raw key never appears
// in the JSON DTO. Needs Postgres (skips otherwise).

func TestProfileKeyDTOHasNoRawKey(t *testing.T) {
	b, err := json.Marshal(ProfileKey{ID: 1, Label: "x", APIKey: "sk-secret", APIKeyHint: "sk-…"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sk-secret") || strings.Contains(string(b), `"api_key":"`) {
		t.Fatalf("raw api_key leaked into DTO: %s", b)
	}
	if !strings.Contains(string(b), "api_key_hint") {
		t.Fatalf("hint missing from DTO: %s", b)
	}
}

func TestProfileKeyPoolRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	t.Setenv(secretKeyEnv, base64.StdEncoding.EncodeToString(testSecretKey))
	if err := d.InitSecrets(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	pID, err := d.SaveProfile(&LLMProfile{Name: "pool-test-" + strconv.FormatInt(time.Now().UnixNano(), 10), Format: "anthropic", APIKey: "sk-one", Model: "claude-x", Streaming: true})
	if err != nil {
		t.Fatalf("create profile: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, pID) })

	// The existing single key migrated into one enabled "default" row.
	keys, err := d.ListProfileKeys(pID)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || !keys[0].Enabled || keys[0].Label != "default" {
		t.Fatalf("migrated keys = %+v, want one enabled default", keys)
	}
	if strings.TrimSpace(keys[0].APIKeyHint) == "" {
		t.Fatal("hint must be non-empty")
	}
	// The sealed key round-trips.
	if keys[0].APIKey != "sk-one" {
		t.Fatalf("unsealed key = %q, want sk-one", keys[0].APIKey)
	}

	// Add a second key; the pool now has two.
	if _, err := d.AddProfileKey(pID, "backup", "sk-two", "", true, 2); err != nil {
		t.Fatal(err)
	}
	keys, _ = d.ListProfileKeys(pID)
	if len(keys) != 2 {
		t.Fatalf("keys after add = %d, want 2", len(keys))
	}
	en, _ := d.EnabledProfileKeys(pID)
	if len(en) != 2 {
		t.Fatalf("enabled keys = %d, want 2", len(en))
	}
	// Disable the backup; enabled list shrinks.
	off := false
	if err := d.UpdateProfileKey(keys[1].ID, nil, &off, nil); err != nil {
		t.Fatal(err)
	}
	en, _ = d.EnabledProfileKeys(pID)
	if len(en) != 1 {
		t.Fatalf("enabled after disable = %d, want 1", len(en))
	}
}
