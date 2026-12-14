package db

// Credential pool: N encrypted API keys per LLM profile (migration 0033). A pool
// profile routes across its enabled keys; each key is its own member in the
// failover chain, so one dead key cools down alone. api_key is sealed at rest by
// db/secrets.go (colLLMProfileKey), the same box that seals llm_profiles.api_key.

import (
	"database/sql"
	"fmt"
	"strings"
)

// ProfileKey is one API key in a profile's pool. The raw key is sealed at rest and
// never serialized (json:"-"); only the masked hint reaches the UI.
type ProfileKey struct {
	ID         int64  `json:"id"`
	ProfileID  int64  `json:"profile_id"`
	Label      string `json:"label"`
	APIKey     string `json:"-"`
	APIKeyHint string `json:"api_key_hint,omitempty"`
	Enabled    bool   `json:"enabled"`
	Weight     int    `json:"weight"`
}

const profileKeyCols = `id, profile_id, label, COALESCE(api_key,''), COALESCE(api_key_hint,''), enabled, weight`

func scanProfileKey(sc interface{ Scan(...any) error }) (ProfileKey, error) {
	var k ProfileKey
	var sealed string
	if err := sc.Scan(&k.ID, &k.ProfileID, &k.Label, &sealed, &k.APIKeyHint, &k.Enabled, &k.Weight); err != nil {
		return ProfileKey{}, err
	}
	plain, err := openSecret(colLLMProfileKey, sealed)
	if err != nil {
		return ProfileKey{}, err
	}
	k.APIKey = plain
	return k, nil
}

// ListProfileKeys returns a profile's pool keys in id order. The raw key is
// unsealed into ProfileKey.APIKey (json:"-"); callers that serialize must drop it.
//
// A profile that predates the pool (or was created before any key row exists)
// falls back to a synthesized "default" entry built from llm_profiles.api_key, so
// a single-key profile behaves exactly as before the migration. The two columns
// are sealed under different AADs, so this is done in Go (unseal under the
// profile's AAD) rather than copied in SQL.
func (d *DB) ListProfileKeys(profileID int64) ([]ProfileKey, error) {
	rows, err := d.Query(`SELECT `+profileKeyCols+` FROM llm_profile_keys WHERE profile_id=$1 ORDER BY id`, profileID)
	if err != nil {
		return nil, err
	}
	var out []ProfileKey
	for rows.Next() {
		k, err := scanProfileKey(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, k)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		// Synthesize the legacy single key as the default pool entry.
		if p, perr := d.ProfileByID(profileID); perr == nil && p != nil && strings.TrimSpace(p.APIKey) != "" {
			out = append(out, ProfileKey{
				ProfileID: profileID, Label: "default", APIKey: p.APIKey,
				APIKeyHint: maskKeyHint(p.APIKey), Enabled: true, Weight: 1,
			})
		}
	}
	return out, nil
}

// EnabledProfileKeys returns only the enabled keys of a profile (what the router
// uses), in id order.
func (d *DB) EnabledProfileKeys(profileID int64) ([]ProfileKey, error) {
	keys, err := d.ListProfileKeys(profileID)
	if err != nil {
		return nil, err
	}
	out := keys[:0]
	for _, k := range keys {
		if k.Enabled && strings.TrimSpace(k.APIKey) != "" {
			out = append(out, k)
		}
	}
	return out, nil
}

// AddProfileKey inserts one key into a profile's pool. apiKey is sealed; hint is
// the masked display form (defaults to a generic mask when empty).
func (d *DB) AddProfileKey(profileID int64, label, apiKey, hint string, enabled bool, weight int) (ProfileKey, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "default"
	}
	if weight < 1 {
		weight = 1
	}
	if strings.TrimSpace(hint) == "" {
		hint = maskKeyHint(apiKey)
	}
	// If the pool is still empty, the profile's legacy single key exists only as a
	// synthesized "default" entry in ListProfileKeys (it was never persisted). Adding
	// the first REAL key would then hide that legacy key from the pool view — so
	// materialize it as a real "default" row first. That keeps the pool complete as
	// keys are added.
	if err := d.materializeLegacyKey(profileID); err != nil {
		return ProfileKey{}, err
	}
	sealed, err := sealSecret(colLLMProfileKey, apiKey)
	if err != nil {
		return ProfileKey{}, err
	}
	var k ProfileKey
	row := d.QueryRow(`INSERT INTO llm_profile_keys(profile_id,label,api_key,api_key_hint,enabled,weight)
		VALUES($1,$2,$3,$4,$5,$6) RETURNING `+profileKeyCols,
		profileID, label, sealed, hint, enabled, weight)
	k, err = scanProfileKey(row)
	return k, err
}

// materializeLegacyKey writes the profile's legacy single key into the pool as a
// real "default" row when the pool is empty. It does nothing when the pool already
// has rows or the profile has no legacy key. This is what makes the pool view stay
// complete once a second key is added. The legacy and pool columns seal under
// different AADs, so the value is read unsealed and re-sealed here (not copied in SQL).
func (d *DB) materializeLegacyKey(profileID int64) error {
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM llm_profile_keys WHERE profile_id=$1`, profileID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	p, err := d.ProfileByID(profileID)
	if err != nil {
		return err
	}
	if p == nil || strings.TrimSpace(p.APIKey) == "" {
		return nil
	}
	sealed, err := sealSecret(colLLMProfileKey, p.APIKey)
	if err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO llm_profile_keys(profile_id,label,api_key,api_key_hint,enabled,weight)
		VALUES($1,'default',$2,$3,true,1)`, profileID, sealed, maskKeyHint(p.APIKey))
	return err
}

// UpdateProfileKey edits label/enabled/weight; nil leaves the field unchanged. It
// does not rotate the key value (delete + add is a rotation).
func (d *DB) UpdateProfileKey(id int64, label *string, enabled *bool, weight *int) error {
	sets := []string{}
	args := []any{}
	if label != nil {
		args = append(args, strings.TrimSpace(*label))
		sets = append(sets, fmt.Sprintf("label=$%d", len(args)))
	}
	if enabled != nil {
		args = append(args, *enabled)
		sets = append(sets, fmt.Sprintf("enabled=$%d", len(args)))
	}
	if weight != nil {
		w := *weight
		if w < 1 {
			w = 1
		}
		args = append(args, w)
		sets = append(sets, fmt.Sprintf("weight=$%d", len(args)))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	_, err := d.Exec(`UPDATE llm_profile_keys SET `+strings.Join(sets, ", ")+fmt.Sprintf(" WHERE id=$%d", len(args)), args...)
	return err
}

// DeleteProfileKey removes one key from the pool.
func (d *DB) DeleteProfileKey(id int64) error {
	_, err := d.Exec(`DELETE FROM llm_profile_keys WHERE id=$1`, id)
	return err
}

// maskKeyHint builds a display hint for a key: keep a short prefix and a tail, mask
// the middle. Never enough to reconstruct the key.
func maskKeyHint(apiKey string) string {
	k := strings.TrimSpace(apiKey)
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return strings.Repeat("•", len(k))
	}
	return k[:4] + "…" + k[len(k)-4:]
}

var _ = sql.ErrNoRows

// ProfileStrategy returns a profile's routing strategy (default "sequential").
func (d *DB) ProfileStrategy(profileID int64) string {
	var s string
	if err := d.QueryRow(`SELECT COALESCE(strategy,'sequential') FROM llm_profiles WHERE id=$1`, profileID).Scan(&s); err != nil {
		return "sequential"
	}
	if s == "" {
		return "sequential"
	}
	return s
}

// SetProfileStrategy sets a profile's routing strategy, validating the value.
func (d *DB) SetProfileStrategy(profileID int64, strategy string) error {
	switch strategy {
	case "sequential", "round-robin", "weighted", "least-used", "cost-aware":
	default:
		return fmt.Errorf("invalid routing strategy %q", strategy)
	}
	_, err := d.Exec(`UPDATE llm_profiles SET strategy=$1 WHERE id=$2`, strategy, profileID)
	return err
}
