package db

// ReportableFindings returns the state the deliverable exit gate needs for one
// task's findings: whether each is confirmed, has reproduction evidence, and is
// still provisional. It reads the standalone findings rows (reproduction lives on
// the finding, triage lives in status) so report generation can refuse to emit a
// deliverable while any confirmed finding is unproven.
//
// "HasReproduce" = the finding carries a non-empty reproduction JSON record OR is
// marked verified; "Provisional" = verification_status is not a final verdict.
func (d *DB) ReportableFindings(taskID int64) ([]Reportable, error) {
	rows, err := d.Query(`
SELECT f.id, COALESCE(f.severity,''), COALESCE(f.status,''),
       COALESCE(f.verification_status,'unverified'),
       (f.reproduction IS NOT NULL AND f.reproduction::text NOT IN ('', 'null', '{}'))
FROM findings f
WHERE f.task_id = $1 AND COALESCE(f.status,'') NOT IN ('deleted')`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reportable
	for rows.Next() {
		var r Reportable
		var hasRepro bool
		if err := rows.Scan(&r.ID, &r.Severity, &r.Status, &r.VerificationStatus, &hasRepro); err != nil {
			return nil, err
		}
		r.HasReproduce = hasRepro || r.VerificationStatus == "verified"
		// "Provisional" means a finding claims to be confirmed but its verdict is
		// still being decided. The default verification_status ('unverified') on a
		// pending/in_progress finding is NOT provisional — those are simply not
		// confirmed yet, and isConfirmed already excludes them. Only a status that
		// reads confirmed while verification is explicitly deferred blocks here.
		r.Provisional = r.Status == "confirmed" && r.VerificationStatus == "not_assessed"
		out = append(out, r)
	}
	return out, rows.Err()
}

// Reportable is the per-finding exit-gate state (mirrors verify.ReportableFinding
// without importing verify from db).
type Reportable struct {
	ID                 int64
	Severity           string
	Status             string
	VerificationStatus string
	HasReproduce       bool
	Provisional        bool
}
