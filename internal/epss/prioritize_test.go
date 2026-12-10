package epss

import "testing"

// EPSS prioritisation: given items whose text may mention a CVE, order them by EPSS
// percentile (highest first) so the most-likely-exploited item leads. Items with no
// CVE score, or an unknown CVE, keep a stable relative order at the end.

func TestCVEOf(t *testing.T) {
	cases := map[string]string{
		"critical: CVE-2021-44228 log4shell": "CVE-2021-44228",
		"see cve-2022-0001 for details":       "CVE-2022-0001",
		"no cve here":                         "",
	}
	for in, want := range cases {
		if got := CVEOf(in); got != want {
			t.Errorf("CVEOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrioritize(t *testing.T) {
	tbl := NewTable([]Score{
		{CVE: "CVE-2021-44228", Percentile: 0.999},
		{CVE: "CVE-2022-0001", Percentile: 0.5},
	})
	items := []Item{
		{ID: 1, Text: "no cve"},
		{ID: 2, Text: "CVE-2022-0001"},
		{ID: 3, Text: "CVE-2021-44228 log4shell"},
	}
	out := Prioritize(items, tbl)
	// Highest percentile first: 3 (0.999), then 2 (0.5), then 1 (no cve).
	want := []int64{3, 2, 1}
	for i, w := range want {
		if out[i].ID != w {
			t.Fatalf("order = %v, want %v", idOrder(out), want)
		}
	}
}

func TestPrioritizeNilTableKeepsOrder(t *testing.T) {
	items := []Item{{ID: 1, Text: "CVE-2021-44228"}, {ID: 2, Text: "x"}}
	out := Prioritize(items, nil)
	if out[0].ID != 1 || out[1].ID != 2 {
		t.Fatalf("nil table must keep input order, got %v", idOrder(out))
	}
}

func idOrder(items []Item) []int64 {
	out := make([]int64, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}
