package llmpool

// Routing strategies decide which healthy member serves a request. They are PURE:
// given the members' stats and the request size, they return an index. No model
// call, no I/O — so every strategy is unit-testable.
//
// The one rule every strategy must honour: never pick a member whose context
// window cannot hold the request. An 8K model fed a 16K request is a hard failure,
// not a silent truncation.

// Strategy selects among healthy members.
type Strategy string

const (
	// Sequential: first eligible (the head of the chain). Today's behavior.
	Sequential Strategy = "sequential"
	// RoundRobin: rotate through eligible members by a shared counter.
	RoundRobin Strategy = "round-robin"
	// Weighted: prefer higher-weight members, proportional to weight.
	Weighted Strategy = "weighted"
	// LeastUsed: the eligible member with the fewest completed calls.
	LeastUsed Strategy = "least-used"
	// CostAware: the cheapest eligible member (sum of per-M input+output price).
	CostAware Strategy = "cost-aware"
)

// MemberStat is what Choose needs about one chain member: its capacity, weight,
// usage counter, and price. It is a plain value so Choose stays pure.
type MemberStat struct {
	ID           int64
	Weight       int     // >=1; used by Weighted
	InFlight     int64   // currently serving (LeastUsed tie-break)
	Completed    int64   // finished calls (LeastUsed)
	PricePerMIn  float64 // USD / 1M input tokens
	PricePerMOut float64 // USD / 1M output tokens
	WindowTokens int     // context window; a member with WindowTokens < reqTokens is skipped
}

// Choose returns the index into members the strategy picks, or ok=false when no
// member can hold reqTokens. reqTokens<=0 disables the window filter.
func Choose(s Strategy, members []MemberStat, reqTokens int, rr uint64) (idx int, ok bool) {
	// Filter to members that can hold the request.
	elig := make([]int, 0, len(members))
	for i, m := range members {
		if reqTokens > 0 && m.WindowTokens > 0 && m.WindowTokens < reqTokens {
			continue
		}
		elig = append(elig, i)
	}
	if len(elig) == 0 {
		return 0, false
	}
	switch s {
	case RoundRobin:
		return elig[int(rr%uint64(len(elig)))], true
	case Weighted:
		return pickWeighted(members, elig, rr), true
	case LeastUsed:
		best := elig[0]
		for _, i := range elig[1:] {
			if lessUsed(members[i], members[best]) {
				best = i
			}
		}
		return best, true
	case CostAware:
		best := elig[0]
		for _, i := range elig[1:] {
			if cost(members[i]) < cost(members[best]) {
				best = i
			}
		}
		return best, true
	default: // Sequential
		return elig[0], true
	}
}

// pickWeighted maps rr into a bucket over the eligible members' weights.
func pickWeighted(members []MemberStat, elig []int, rr uint64) int {
	sum := 0
	for _, i := range elig {
		w := members[i].Weight
		if w < 1 {
			w = 1
		}
		sum += w
	}
	if sum <= 0 {
		return elig[0]
	}
	b := int(rr % uint64(sum))
	for _, i := range elig {
		w := members[i].Weight
		if w < 1 {
			w = 1
		}
		if b < w {
			return i
		}
		b -= w
	}
	return elig[len(elig)-1]
}

// lessUsed: fewer completed wins; tie → fewer in flight; tie → lower id (stable).
func lessUsed(a, b MemberStat) bool {
	if a.Completed != b.Completed {
		return a.Completed < b.Completed
	}
	if a.InFlight != b.InFlight {
		return a.InFlight < b.InFlight
	}
	return a.ID < b.ID
}

func cost(m MemberStat) float64 { return m.PricePerMIn + m.PricePerMOut }
