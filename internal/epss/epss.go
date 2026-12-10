// Package epss parses FIRST's EPSS (Exploit Prediction Scoring System) feed — the
// standard "how likely is this CVE exploited in the next 30 days" signal — and
// indexes it for finding prioritisation. Pure and offline: no DB, no network.
//
// Ported from Pojun vulnintel/epss.go (ParseEPSS), translated. The NVD/GHSA/KEV
// stores that surround it in Pojun import Pojun's db and have no consumer here, so
// they are not ported.
package epss

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Score is one CVE's EPSS row.
type Score struct {
	CVE        string
	Score      float64 // 0-1 probability of exploitation in 30 days
	Percentile float64 // 0-1 percentile among all CVEs
	Date       time.Time
}

// Parse reads an EPSS CSV. It auto-decompresses gzip input (by magic bytes),
// parses a `# ... score_date:...` comment into Date, keeps only CVE- rows, and
// skips NaN/Inf values (a single bad row must not poison the feed).
func Parse(r io.Reader) ([]Score, error) {
	r = maybeGunzip(r)
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	var out []Score
	var scoreDate time.Time
	headerSeen := false
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse EPSS CSV: %w", err)
		}
		if len(rec) == 0 {
			continue
		}
		first := strings.TrimSpace(rec[0])
		if strings.HasPrefix(first, "#") {
			if d := dateFromComment(strings.Join(rec, ",")); !d.IsZero() {
				scoreDate = d
			}
			continue
		}
		if !headerSeen {
			if strings.EqualFold(first, "cve") {
				headerSeen = true
				continue
			}
		}
		if len(rec) < 3 {
			continue
		}
		cve := strings.ToUpper(strings.TrimSpace(rec[0]))
		if !strings.HasPrefix(cve, "CVE-") {
			continue
		}
		score, e1 := strconv.ParseFloat(strings.TrimSpace(rec[1]), 64)
		pct, e2 := strconv.ParseFloat(strings.TrimSpace(rec[2]), 64)
		if e1 != nil || e2 != nil {
			continue
		}
		if math.IsNaN(score) || math.IsInf(score, 0) || math.IsNaN(pct) || math.IsInf(pct, 0) {
			continue
		}
		out = append(out, Score{CVE: cve, Score: score, Percentile: pct, Date: scoreDate})
	}
	return out, nil
}

func maybeGunzip(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	magic, err := br.Peek(2)
	if err != nil || len(magic) < 2 {
		return br
	}
	if magic[0] == 0x1f && magic[1] == 0x8b {
		if gz, gerr := gzip.NewReader(br); gerr == nil {
			return gz
		}
	}
	return br
}

func dateFromComment(s string) time.Time {
	for _, part := range strings.Split(strings.TrimPrefix(s, "#"), ",") {
		kv := strings.SplitN(part, ":", 2)
		if len(kv) != 2 || strings.TrimSpace(kv[0]) != "score_date" {
			continue
		}
		raw := strings.TrimSpace(kv[1])
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02"} {
			if d, err := time.Parse(layout, raw); err == nil {
				return d
			}
		}
	}
	return time.Time{}
}

// Table indexes scores by CVE for lookup.
type Table struct{ byCVE map[string]Score }

// NewTable builds a lookup table (last row for a duplicate CVE wins).
func NewTable(scores []Score) *Table {
	t := &Table{byCVE: make(map[string]Score, len(scores))}
	for _, s := range scores {
		t.byCVE[strings.ToUpper(s.CVE)] = s
	}
	return t
}

// Lookup returns the score for a CVE (case-insensitive). A nil table finds nothing.
func (t *Table) Lookup(cve string) (Score, bool) {
	if t == nil {
		return Score{}, false
	}
	s, ok := t.byCVE[strings.ToUpper(strings.TrimSpace(cve))]
	return s, ok
}

// Item is one prioritizable finding-like object: its text may mention a CVE.
type Item struct {
	ID   int64
	Text string
}

var cveRe = regexp.MustCompile(`(?i)\bCVE-\d{4}-\d{4,7}\b`)

// CVEOf returns the first CVE id in text (upper-cased), or "" if none.
func CVEOf(text string) string {
	m := cveRe.FindString(text)
	if m == "" {
		return ""
	}
	return strings.ToUpper(m)
}

// Prioritize orders items by EPSS percentile descending (highest exploitation
// likelihood first). Items with no CVE or an unknown CVE rank after those with a
// score, preserving their input order (stable). A nil table keeps input order.
func Prioritize(items []Item, tbl *Table) []Item {
	if tbl == nil {
		return items
	}
	type scored struct {
		it  Item
		pct float64
		has bool
		idx int
	}
	sc := make([]scored, len(items))
	for i, it := range items {
		s, ok := tbl.Lookup(CVEOf(it.Text))
		sc[i] = scored{it: it, pct: s.Percentile, has: ok, idx: i}
	}
	sort.SliceStable(sc, func(i, j int) bool {
		// Items with a score rank ahead of items without.
		if sc[i].has != sc[j].has {
			return sc[i].has
		}
		if sc[i].has && sc[i].pct != sc[j].pct {
			return sc[i].pct > sc[j].pct
		}
		return sc[i].idx < sc[j].idx
	})
	out := make([]Item, len(items))
	for i, s := range sc {
		out[i] = s.it
	}
	return out
}
