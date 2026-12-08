package db

import (
	"testing"
)

// ReportableFindings must mark a finding with reproduction as reproduce-able and a
// bare finding as not, and treat unverified as provisional. Needs Postgres.

func TestReportableFindings(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("reportable", "exit gate input", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })

	// one confirmed finding with reproduction, one confirmed without.
	withRepro, err := d.AddFinding(task.ID, 0, "sqli", "A", "high", "s", "e", "w", nil)
	if err != nil {
		t.Fatal(err)
	}
	bare, err := d.AddFinding(task.ID, 0, "xss", "B", "low", "s", "e", "w", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET reproduction='{"steps":[{"request":"x"}]}', status='confirmed', verification_status='verified' WHERE id=$1`, withRepro); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET status='confirmed', verification_status='not_assessed' WHERE id=$1`, bare); err != nil {
		t.Fatal(err)
	}

	rows, err := d.ReportableFindings(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]Reportable{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if r := byID[withRepro]; !r.HasReproduce || r.Provisional {
		t.Errorf("withRepro: %+v, want reproduce and not provisional", r)
	}
	// confirmed + verification deferred (not_assessed) => provisional, no repro.
	if r := byID[bare]; r.HasReproduce || !r.Provisional {
		t.Errorf("bare: %+v, want no reproduce and provisional", r)
	}
}
