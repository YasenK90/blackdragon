// Package skillrouter names the ONE best skill for a task from free text, the way
// redcat's route.py picks a technique — but small and Go-native.
//
// It scores each skill's Name, Description and WhenToUse against the hint with a
// BM25-lite model (term saturation + length normalisation + field weights), and it
// FALLS BACK honestly: when nothing clears the floor it returns ok=false rather
// than force-fitting an unrelated skill (redcat's exit-2 discipline). It is
// deterministic and makes no model call.
package skillrouter

import (
	"math"
	"sort"
	"strings"
)

// Doc is one routable skill.
type Doc struct {
	ID          string
	Name        string
	Description string
	WhenToUse   string
}

// Match is one scored skill.
type Match struct {
	ID    string
	Score float64
}

// Tunables (redcat ranker v2 lineage).
const (
	k1    = 1.2  // BM25 term saturation: keyword-stuffed text does not win by repetition
	b     = 0.75 // BM25 length normalisation vs average field length
	floor = 1.0  // minimum score for a match; below this, no match (fallback)
	wName = 3.0  // name is the strongest intent signal
	wDesc = 1.5
	wWhen = 1.0
)

// stopwords are common words carrying no routing signal.
var stopwords = map[string]bool{
	"the": true, "a": true, "an": true, "of": true, "to": true, "in": true,
	"on": true, "for": true, "and": true, "or": true, "is": true, "are": true,
	"with": true, "this": true, "that": true, "it": true, "be": true, "at": true,
	"by": true, "as": true, "we": true, "i": true, "test": true,
}

func tokenize(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		t := strings.ToLower(cur.String())
		cur.Reset()
		if stopwords[t] || len(t) < 2 {
			return
		}
		out = append(out, t)
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

type field struct {
	tokens []string
	weight float64
}

func fieldsOf(d Doc) []field {
	return []field{
		{tokenize(d.Name), wName},
		{tokenize(d.Description), wDesc},
		{tokenize(d.WhenToUse), wWhen},
	}
}

// Route scores every doc against the hint and returns up to top matches, sorted by
// score desc (stable tie-break by ID).
func Route(hint string, docs []Doc, top int) []Match {
	q := tokenize(hint)
	if len(q) == 0 {
		return nil
	}
	qset := map[string]bool{}
	for _, t := range q {
		qset[t] = true
	}

	// Corpus average field length for length normalisation.
	var totalLen, nFields int
	docFields := make([][]field, len(docs))
	for i, d := range docs {
		docFields[i] = fieldsOf(d)
		for _, f := range docFields[i] {
			totalLen += len(f.tokens)
			nFields++
		}
	}
	avgLen := 1.0
	if nFields > 0 {
		avgLen = float64(totalLen) / float64(nFields)
	}

	type scored struct {
		id    string
		score float64
	}
	var out []scored
	for i, d := range docs {
		var score float64
		for _, f := range docFields[i] {
			tf := map[string]int{}
			for _, t := range f.tokens {
				tf[t]++
			}
			flen := float64(len(f.tokens))
			for _, term := range q {
				if c := tf[term]; c > 0 {
					// BM25-lite term score, weight per field.
					denom := float64(c) + k1*(1-b+b*flen/avgLen)
					score += f.weight * (float64(c) * (k1 + 1)) / denom
				}
			}
		}
		if score >= floor {
			out = append(out, scored{d.ID, score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].id < out[j].id
	})
	if top > 0 && len(out) > top {
		out = out[:top]
	}
	matches := make([]Match, len(out))
	for i, s := range out {
		matches[i] = Match{ID: s.id, Score: math.Round(s.score*1000) / 1000}
	}
	return matches
}

// Best returns the single best match, or ok=false when nothing clears the floor.
func Best(hint string, docs []Doc) (Match, bool) {
	m := Route(hint, docs, 1)
	if len(m) == 0 {
		return Match{}, false
	}
	return m[0], true
}

// RequireFields reports a skill that is routable-but-undescribed: a skill with an
// empty Description cannot be safely routed (redstrike's per-skill review contract).
func RequireFields(d Doc) error {
	if strings.TrimSpace(d.Description) == "" {
		return errUndescribed{d.ID}
	}
	return nil
}

type errUndescribed struct{ id string }

func (e errUndescribed) Error() string {
	return "skill " + e.id + " has no Description; it is not safely routable and needs a reviewable description"
}
