package db

// Program metadata on a company: a bug-bounty program is a company with scope, plus
// its handle/platform/payout/rules. Stored on `companies` so no second store.

import "strings"

// ProgramMeta is a company's program view for the operator dashboard.
type ProgramMeta struct {
	CompanyID int64   `json:"company_id"`
	Name      string  `json:"name"`
	Handle    string  `json:"handle"`
	Platform  string  `json:"platform"`
	RewardMin float64 `json:"reward_min"`
	RewardMax float64 `json:"reward_max"`
	Rules     string  `json:"rules"`
}

// SetCompanyProgramMeta writes a company's program handle/platform/payout/rules.
func (d *DB) SetCompanyProgramMeta(companyID int64, m ProgramMeta) error {
	_, err := d.Exec(`UPDATE companies SET program_handle=$1, program_platform=$2, reward_min=$3, reward_max=$4, rules=$5 WHERE id=$6`,
		strings.TrimSpace(m.Handle), strings.TrimSpace(m.Platform), m.RewardMin, m.RewardMax, m.Rules, companyID)
	return err
}

// ListPrograms returns companies that are imported programs (non-empty handle).
func (d *DB) ListPrograms() ([]ProgramMeta, error) {
	rows, err := d.Query(`SELECT id, name, COALESCE(program_handle,''), COALESCE(program_platform,''),
		COALESCE(reward_min,0)::float8, COALESCE(reward_max,0)::float8, COALESCE(rules,'')
		FROM companies WHERE COALESCE(program_handle,'') <> '' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProgramMeta
	for rows.Next() {
		var m ProgramMeta
		if err := rows.Scan(&m.CompanyID, &m.Name, &m.Handle, &m.Platform, &m.RewardMin, &m.RewardMax, &m.Rules); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
