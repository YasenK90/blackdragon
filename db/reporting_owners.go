package db

// Explicit company-scoped reporting owners (migration 0045).
//
// Only the rows in reporting_owners carry reporting-owner authority. An account
// that is an administrator, an operator with report:write, a task creator or a
// member of any RBAC role is not an owner until this store is told so
// explicitly: there is no bootstrap, auto-assignment or role-derived fallback
// in this file, and an empty company has no owners.
//
// Authorization is checked at decision time, not when the row is written:
// CheckReportingOwner re-reads the account from users and refuses a disabled or
// non-human identity even when the membership row still exists. A membership
// row is therefore a grant that a live account can exercise, never a cached
// permission that survives the account being disabled.
//
// CheckReportingOwnerTx is the decision-time recheck. It is a separate,
// locking read so a caller that already authorized a request can re-verify the
// same owner inside the transaction that writes the decision, closing the gap
// between the request check and the write.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrReportingOwnerInvalid: a company or user id was not a positive id.
	ErrReportingOwnerInvalid = errors.New("reporting owner: company and user ids must be positive")
	// ErrReportingOwnerNotMember: the account has no explicit membership row
	// for that company. It is not a statement about the account's other roles.
	ErrReportingOwnerNotMember = errors.New("reporting owner: account is not an owner of this company")
	// ErrReportingOwnerIneligible: the membership exists but the live account
	// is missing, disabled or is not a human identity source. The grant stays
	// stored so it takes effect again if the account is re-enabled; it never
	// makes a non-human identity an owner.
	ErrReportingOwnerIneligible = errors.New("reporting owner: account is not an active named human user")
)

// ReportingOwner is one explicit membership row joined with the live account.
// It is the value an owner decision may record as its actor.
type ReportingOwner struct {
	CompanyID   int64     `json:"company_id"`
	UserID      int64     `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

// ReportingOwnerQuery is the query surface shared by *DB (request-time checks)
// and *sql.Tx (decision-time rechecks in the proposal/activation transaction).
type ReportingOwnerQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var (
	_ ReportingOwnerQuery = (*DB)(nil)
	_ ReportingOwnerQuery = (*sql.Tx)(nil)
)

// reportingOwnerHumanSource fails closed. The users.source CHECK currently
// admits only identity-provider sources, all human; naming them explicitly
// means a later 'agent'/'service' source is refused here without an edit, and
// an empty/unknown value is never treated as human.
func reportingOwnerHumanSource(source string) bool {
	switch source {
	case UserSourceLocal, UserSourceOIDC, UserSourceSAML, UserSourceLDAP, UserSourceSCIM:
		return true
	default:
		return false
	}
}

func reportingOwnerEligible(u *User) error {
	if u == nil || u.DisabledAt != nil || !reportingOwnerHumanSource(u.Source) {
		return ErrReportingOwnerIneligible
	}
	return nil
}

// reportingOwnerUser loads the account being granted or checked. A missing row
// is ineligible; the caller never infers an identity from a name.
func reportingOwnerUser(ctx context.Context, q ReportingOwnerQuery, userID int64) (*User, error) {
	u, err := scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=$1`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReportingOwnerIneligible
	}
	if err != nil {
		return nil, fmt.Errorf("reporting owner: load user %d: %w", userID, err)
	}
	return u, nil
}

// AddReportingOwner grants one explicit membership. The account is checked
// live first: a disabled or non-human account is refused, while a grant that
// already exists is left in place. Nothing is assigned automatically.
func (d *DB) AddReportingOwner(ctx context.Context, companyID, userID int64) error {
	if companyID <= 0 || userID <= 0 {
		return ErrReportingOwnerInvalid
	}
	u, err := reportingOwnerUser(ctx, d, userID)
	if err != nil {
		return err
	}
	if err := reportingOwnerEligible(u); err != nil {
		return err
	}
	if _, err := d.ExecContext(ctx,
		`INSERT INTO reporting_owners (company_id, user_id) VALUES ($1, $2)
		 ON CONFLICT (company_id, user_id) DO NOTHING`, companyID, userID); err != nil {
		return fmt.Errorf("reporting owner: add company %d user %d: %w", companyID, userID, err)
	}
	return nil
}

// RemoveReportingOwner removes one explicit membership and reports whether a
// row was deleted. Removing a missing membership is not an error.
func (d *DB) RemoveReportingOwner(ctx context.Context, companyID, userID int64) (bool, error) {
	if companyID <= 0 || userID <= 0 {
		return false, ErrReportingOwnerInvalid
	}
	res, err := d.ExecContext(ctx,
		`DELETE FROM reporting_owners WHERE company_id=$1 AND user_id=$2`, companyID, userID)
	if err != nil {
		return false, fmt.Errorf("reporting owner: remove company %d user %d: %w", companyID, userID, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListReportingOwners returns the company's membership rows with the live
// username. A disabled account is still listed (with its membership intact) so
// an operator can see and revoke it; eligibility is a decision-time check.
func (d *DB) ListReportingOwners(ctx context.Context, companyID int64) ([]ReportingOwner, error) {
	if companyID <= 0 {
		return nil, ErrReportingOwnerInvalid
	}
	rows, err := d.QueryContext(ctx,
		`SELECT o.company_id, o.user_id, u.username, u.display_name, o.created_at
		 FROM reporting_owners o JOIN users u ON u.id = o.user_id
		 WHERE o.company_id=$1 ORDER BY u.username, o.user_id`, companyID)
	if err != nil {
		return nil, fmt.Errorf("reporting owner: list company %d: %w", companyID, err)
	}
	defer rows.Close()
	var out []ReportingOwner
	for rows.Next() {
		var o ReportingOwner
		if err := rows.Scan(&o.CompanyID, &o.UserID, &o.Username, &o.DisplayName, &o.CreatedAt); err != nil {
			return nil, fmt.Errorf("reporting owner: scan company %d: %w", companyID, err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// checkReportingOwner is the shared read. forShare makes the decision-time
// recheck lock the membership and users rows it read: a concurrent revocation
// or disable then waits until the decision transaction commits, so the
// decision cannot be written against an owner the database has already
// removed.
func checkReportingOwner(ctx context.Context, q ReportingOwnerQuery, companyID, userID int64, forShare bool) (*ReportingOwner, error) {
	if q == nil || companyID <= 0 || userID <= 0 {
		return nil, ErrReportingOwnerInvalid
	}
	query := `SELECT o.company_id, o.user_id, u.username, u.display_name, o.created_at,
		u.disabled_at, u.source
		FROM reporting_owners o JOIN users u ON u.id = o.user_id
		WHERE o.company_id=$1 AND o.user_id=$2`
	if forShare {
		query += ` FOR SHARE`
	}
	var (
		o        ReportingOwner
		disabled sql.NullTime
		source   string
	)
	err := q.QueryRowContext(ctx, query, companyID, userID).Scan(
		&o.CompanyID, &o.UserID, &o.Username, &o.DisplayName, &o.CreatedAt, &disabled, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReportingOwnerNotMember
	}
	if err != nil {
		return nil, fmt.Errorf("reporting owner: check company %d user %d: %w", companyID, userID, err)
	}
	if disabled.Valid || !reportingOwnerHumanSource(source) {
		return nil, ErrReportingOwnerIneligible
	}
	return &o, nil
}

// CheckReportingOwner is the reusable request-time owner check. It requires an
// explicit membership row and a live, enabled human account. It reads no RBAC
// role, permission or setting: an administrator or a report:write operator is
// denied unless this company lists it, including while RBAC enforcement is off.
func CheckReportingOwner(ctx context.Context, q ReportingOwnerQuery, companyID, userID int64) (*ReportingOwner, error) {
	return checkReportingOwner(ctx, q, companyID, userID, false)
}

// CheckReportingOwnerTx is the decision-time recheck. Call it inside the same
// transaction that writes an owner decision (for example from a proposal
// eligibility callback); it locks the membership and account rows it verifies
// and returns ErrReportingOwnerNotMember/ErrReportingOwnerIneligible to veto
// the write.
func CheckReportingOwnerTx(ctx context.Context, tx *sql.Tx, companyID, userID int64) (*ReportingOwner, error) {
	if tx == nil {
		return nil, ErrReportingOwnerInvalid
	}
	return checkReportingOwner(ctx, tx, companyID, userID, true)
}
