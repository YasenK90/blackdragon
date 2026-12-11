package llmpool

import "github.com/Autumn-27/norma/llm"

// KeySpec is one credential-pool key of a profile, as the chain builder sees it.
type KeySpec struct {
	KeyID  int64
	Weight int
	// Prov is the provider built with this key's credential. nil means "use the
	// profile's shared provider" (the single-key/legacy case).
	Prov llm.Provider
}

// ProfileSpec is one LLM profile reduced to what key expansion needs.
type ProfileSpec struct {
	ProfileID    int64
	Name         string
	Model        string
	Format       string
	Priority     int
	Active       bool
	Rank         int
	WindowTokens int
	Strategy     Strategy
	PricePerMIn  float64
	PricePerMOut float64
	Keys         []KeySpec // at least one
}

// Expand turns profile specs into a flat member list: one Member per key. Each
// member keeps its profile's Rank (so a profile's keys stay adjacent and rotate
// as a group) and carries its own KeyID so a per-key breaker is possible. Pure:
// no I/O, no provider construction.
func Expand(specs []ProfileSpec) []*Member {
	out := make([]*Member, 0)
	for _, s := range specs {
		for _, k := range s.Keys {
			w := k.Weight
			if w < 1 {
				w = 1
			}
			out = append(out, &Member{
				ID: s.ProfileID, Name: s.Name, Model: s.Model, Format: s.Format,
				Priority: s.Priority, Active: s.Active, Rank: s.Rank,
				WindowTokens: s.WindowTokens, KeyID: k.KeyID,
				Strategy: s.Strategy, Weight: w,
				PricePerMIn: s.PricePerMIn, PricePerMOut: s.PricePerMOut,
				Prov: k.Prov,
			})
		}
	}
	return out
}

// Stats converts members to the MemberStat slice Choose consumes. Keyed by KeyID
// (the per-key identity); a legacy single-key member has KeyID 0.
func Stats(members []*Member, inFlight map[int64]int64) []MemberStat {
	out := make([]MemberStat, len(members))
	for i, m := range members {
		out[i] = MemberStat{
			ID: m.KeyID, Weight: m.Weight,
			InFlight:    inFlight[m.KeyID],
			PricePerMIn: m.PricePerMIn, PricePerMOut: m.PricePerMOut,
			WindowTokens: m.WindowTokens,
		}
	}
	return out
}
