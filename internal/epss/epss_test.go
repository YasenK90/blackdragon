package epss

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
	"time"
)

// Parse reads the FIRST EPSS CSV (optional gzip, # comments with score_date,
// CVE- rows, NaN/Inf skipped). Table indexes by CVE for prioritisation.

const sampleCSV = `#model_version:v2024.01.01,score_date:2024-06-01T00:00:00+0000
cve,epss,percentile
CVE-2021-44228,0.97000,0.99900
CVE-2022-0001,0.5,0.9
not-a-cve,0.1,0.2
CVE-2023-0002,NaN,0.3
`

func TestParsePlain(t *testing.T) {
	scores, err := Parse(strings.NewReader(sampleCSV))
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 2 {
		t.Fatalf("scores = %d, want 2 (CVE rows only, NaN skipped)", len(scores))
	}
	// First CVE row.
	if scores[0].CVE != "CVE-2021-44228" || scores[0].Score != 0.97 {
		t.Fatalf("row0 = %+v", scores[0])
	}
	want := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	if !scores[0].Date.Equal(want) {
		t.Fatalf("date = %v, want %v (from # score_date)", scores[0].Date, want)
	}
}

func TestParseGzip(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte(sampleCSV))
	_ = gz.Close()
	scores, err := Parse(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 2 {
		t.Fatalf("gzip scores = %d, want 2", len(scores))
	}
}

func TestParseSkipsNanInf(t *testing.T) {
	csv := "cve,epss,percentile\nCVE-2020-0001,NaN,0.1\nCVE-2020-0002,0.2,0.3\n"
	scores, err := Parse(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 1 || scores[0].CVE != "CVE-2020-0002" {
		t.Fatalf("NaN row must be skipped, got %+v", scores)
	}
}

func TestTableLookup(t *testing.T) {
	tbl := NewTable([]Score{{CVE: "CVE-2021-44228", Score: 0.97, Percentile: 0.999}})
	s, ok := tbl.Lookup("cve-2021-44228") // case-insensitive
	if !ok || s.Score != 0.97 {
		t.Fatalf("lookup = %+v,%v", s, ok)
	}
	if _, ok := tbl.Lookup("CVE-9999-9999"); ok {
		t.Fatal("unknown CVE must not be found")
	}
}

func TestNilTableLookup(t *testing.T) {
	var tbl *Table
	if _, ok := tbl.Lookup("CVE-2021-44228"); ok {
		t.Fatal("nil table must not find anything")
	}
}
