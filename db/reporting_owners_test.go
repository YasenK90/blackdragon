package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const reportingOwnersMigration0045 = "0045_reporting_owners.sql"

func openReportingOwnerDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

var reportingOwnerTestSeq atomic.Int64

func reportingOwnerTestName(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), reportingOwnerTestSeq.Add(1))
}

func newReportingOwnerTestCompany(t *testing.T, d *DB) int64 {
	t.Helper()
	name := reportingOwnerTestName("reporting-owner")
	var id int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
		name, strings.ToLower(name)).Scan(&id); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM companies WHERE id=$1`, id); err != nil {
			t.Errorf("cleanup company %d: %v", id, err)
		}
	})
	return id
}

func newReportingOwnerTestUser(t *testing.T, d *DB) *User {
	t.Helper()
	u, err := d.CreateUser(NewUser{
		Username:    reportingOwnerTestName("owner"),
		DisplayName: "Reporting Owner",
		Source:      UserSourceLocal,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM users WHERE id=$1`, u.ID); err != nil {
			t.Errorf("cleanup user %d: %v", u.ID, err)
		}
	})
	return u
}

// TestReportingOwnerMigrationUpAndDown proves 0045 is additive, starts empty,
// reverses cleanly and is re-applied by the migration runner.
func TestReportingOwnerMigrationUpAndDown(t *testing.T) {
	dsn := scratchDSN(t, "reporting_owners_0045")
	d, err := openWithMigrations(dsn, reportingMigrationsThrough(t, reportingOwnersMigration0045))
	if err != nil {
		SkipPGUnavailable(t, err)
	}

	tableExists := func() bool {
		t.Helper()
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass('public.reporting_owners') IS NOT NULL`).Scan(&exists); err != nil {
			t.Fatalf("look up reporting_owners: %v", err)
		}
		return exists
	}
	if !tableExists() {
		t.Fatal("reporting_owners was not created by 0045")
	}
	var rows int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_owners`).Scan(&rows); err != nil {
		t.Fatalf("count owners: %v", err)
	}
	if rows != 0 {
		t.Fatalf("fresh reporting_owners has %d rows, want 0 (no auto-assignment)", rows)
	}

	content, err := fs.ReadFile(migrationsFS(), reportingOwnersMigration0045)
	if err != nil {
		t.Fatalf("read %s: %v", reportingOwnersMigration0045, err)
	}
	sum := sha256.Sum256(content)
	var gotName, gotChecksum string
	if err := d.QueryRow(`SELECT name, checksum FROM schema_migrations WHERE version=45`).
		Scan(&gotName, &gotChecksum); err != nil {
		t.Fatalf("schema_migrations row 45: %v", err)
	}
	if gotName != reportingOwnersMigration0045 || gotChecksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("schema_migrations row 45 = %q/%q, want %q/%q",
			gotName, gotChecksum, reportingOwnersMigration0045, hex.EncodeToString(sum[:]))
	}

	const down = `DROP TABLE IF EXISTS reporting_owners;`
	if _, err := d.Exec(down); err != nil {
		t.Fatalf("down %q: %v", down, err)
	}
	if tableExists() {
		t.Fatal("reporting_owners still exists after its Down statement")
	}

	// The Up section is idempotent, so it restores the schema after a down.
	if _, err := d.Exec(string(content)); err != nil {
		t.Fatalf("re-apply %s: %v", reportingOwnersMigration0045, err)
	}
	if !tableExists() {
		t.Fatal("reporting_owners missing after re-applying 0045")
	}

	// Drop the applied row and reopen: the migration runner must apply 0045
	// again from scratch.
	if _, err := d.Exec(`DELETE FROM schema_migrations WHERE version=45`); err != nil {
		t.Fatalf("delete schema_migrations row 45: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close scratch db: %v", err)
	}
	d, err = openWithMigrations(dsn, reportingMigrationsThrough(t, reportingOwnersMigration0045))
	if err != nil {
		t.Fatalf("reopen scratch db: %v", err)
	}
	defer d.Close()
	if !tableExists() {
		t.Fatal("reporting_owners missing after reopen")
	}
	var applied int
	if err := d.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=45 AND name=$1`,
		reportingOwnersMigration0045).Scan(&applied); err != nil {
		t.Fatalf("schema_migrations after reopen: %v", err)
	}
	if applied != 1 {
		t.Fatalf("schema_migrations row 45 = %d, want 1", applied)
	}
}

func TestReportingOwnerMembershipIsExplicitAndCompanyScoped(t *testing.T) {
	d := openReportingOwnerDB(t)
	ctx := context.Background()
	company := newReportingOwnerTestCompany(t, d)
	otherCompany := newReportingOwnerTestCompany(t, d)
	user := newReportingOwnerTestUser(t, d)

	// Empty by default: creating the company, the account and its role grants
	// never makes anyone an owner.
	owners, err := d.ListReportingOwners(ctx, company)
	if err != nil {
		t.Fatalf("list owners: %v", err)
	}
	if len(owners) != 0 {
		t.Fatalf("new company has %d owners, want 0", len(owners))
	}
	if _, err := CheckReportingOwner(ctx, d, company, user.ID); !errors.Is(err, ErrReportingOwnerNotMember) {
		t.Fatalf("check without membership = %v, want ErrReportingOwnerNotMember", err)
	}

	if err := d.AddReportingOwner(ctx, company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	// Granting twice is idempotent and never duplicates the row.
	if err := d.AddReportingOwner(ctx, company, user.ID); err != nil {
		t.Fatalf("add owner again: %v", err)
	}
	owners, err = d.ListReportingOwners(ctx, company)
	if err != nil || len(owners) != 1 {
		t.Fatalf("owners after grant = %v/%d, want one row (err %v)", owners, len(owners), err)
	}
	if owners[0].UserID != user.ID || owners[0].Username != user.Username || owners[0].CompanyID != company {
		t.Fatalf("owner row = %+v, want company %d user %d (%s)", owners[0], company, user.ID, user.Username)
	}

	owner, err := CheckReportingOwner(ctx, d, company, user.ID)
	if err != nil {
		t.Fatalf("check owner: %v", err)
	}
	if owner.UserID != user.ID || owner.Username != user.Username || owner.DisplayName != user.DisplayName {
		t.Fatalf("checked owner = %+v, want the live account %+v", owner, user)
	}

	// The same account owns nothing in another company.
	if _, err := CheckReportingOwner(ctx, d, otherCompany, user.ID); !errors.Is(err, ErrReportingOwnerNotMember) {
		t.Fatalf("cross-company check = %v, want ErrReportingOwnerNotMember", err)
	}

	removed, err := d.RemoveReportingOwner(ctx, company, user.ID)
	if err != nil || !removed {
		t.Fatalf("remove owner = %v/%v, want true", removed, err)
	}
	if removed, err = d.RemoveReportingOwner(ctx, company, user.ID); err != nil || removed {
		t.Fatalf("remove missing owner = %v/%v, want false", removed, err)
	}
	if _, err := CheckReportingOwner(ctx, d, company, user.ID); !errors.Is(err, ErrReportingOwnerNotMember) {
		t.Fatalf("check after removal = %v, want ErrReportingOwnerNotMember", err)
	}
}

func TestReportingOwnerRequiresActiveHumanUser(t *testing.T) {
	d := openReportingOwnerDB(t)
	ctx := context.Background()
	company := newReportingOwnerTestCompany(t, d)
	user := newReportingOwnerTestUser(t, d)

	if err := d.AddReportingOwner(ctx, 0, user.ID); !errors.Is(err, ErrReportingOwnerInvalid) {
		t.Fatalf("zero company = %v, want ErrReportingOwnerInvalid", err)
	}
	if err := d.AddReportingOwner(ctx, company, 0); !errors.Is(err, ErrReportingOwnerInvalid) {
		t.Fatalf("zero user = %v, want ErrReportingOwnerInvalid", err)
	}
	if err := d.AddReportingOwner(ctx, company, 1<<62); !errors.Is(err, ErrReportingOwnerIneligible) {
		t.Fatalf("missing user = %v, want ErrReportingOwnerIneligible", err)
	}
	if _, err := CheckReportingOwner(ctx, d, 0, user.ID); !errors.Is(err, ErrReportingOwnerInvalid) {
		t.Fatalf("check invalid company = %v, want ErrReportingOwnerInvalid", err)
	}

	// A grant on an active account is refused on the next live check once the
	// account is disabled. The row is not silently deleted.
	if err := d.AddReportingOwner(ctx, company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if _, err := d.Exec(`UPDATE users SET disabled_at=now() WHERE id=$1`, user.ID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if _, err := CheckReportingOwner(ctx, d, company, user.ID); !errors.Is(err, ErrReportingOwnerIneligible) {
		t.Fatalf("check disabled owner = %v, want ErrReportingOwnerIneligible", err)
	}
	var stillListed int
	if err := d.QueryRow(`SELECT count(*) FROM reporting_owners WHERE company_id=$1 AND user_id=$2`,
		company, user.ID).Scan(&stillListed); err != nil {
		t.Fatalf("count disabled membership: %v", err)
	}
	if stillListed != 1 {
		t.Fatalf("disabled owner membership rows = %d, want 1 (grant is kept, authority is not)", stillListed)
	}
	if err := d.AddReportingOwner(ctx, company, user.ID); !errors.Is(err, ErrReportingOwnerIneligible) {
		t.Fatalf("grant disabled account = %v, want ErrReportingOwnerIneligible", err)
	}

	// A different account that has never been granted is not inferred from
	// the disabled owner's row or from any role.
	other := newReportingOwnerTestUser(t, d)
	if _, err := CheckReportingOwner(ctx, d, company, other.ID); !errors.Is(err, ErrReportingOwnerNotMember) {
		t.Fatalf("check unrelated account = %v, want ErrReportingOwnerNotMember", err)
	}
}

func TestReportingOwnerHumanSourceFailsClosed(t *testing.T) {
	for _, source := range []string{UserSourceLocal, UserSourceOIDC, UserSourceSAML, UserSourceLDAP, UserSourceSCIM} {
		if !reportingOwnerHumanSource(source) {
			t.Errorf("source %q refused, want a human source", source)
		}
	}
	for _, source := range []string{"", "agent", "service", "AGENT", "system"} {
		if reportingOwnerHumanSource(source) {
			t.Errorf("source %q accepted, want refusal", source)
		}
	}
}

// TestCheckReportingOwnerTxUsesTheTransactionState proves the decision-time
// recheck reads the same transaction that will write the decision: a
// membership removed inside that transaction is seen, and rolling back restores
// the stored grant.
func TestCheckReportingOwnerTxUsesTheTransactionState(t *testing.T) {
	d := openReportingOwnerDB(t)
	ctx := context.Background()
	company := newReportingOwnerTestCompany(t, d)
	user := newReportingOwnerTestUser(t, d)
	if err := d.AddReportingOwner(ctx, company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	if _, err := CheckReportingOwnerTx(ctx, nil, company, user.ID); !errors.Is(err, ErrReportingOwnerInvalid) {
		t.Fatalf("nil tx = %v, want ErrReportingOwnerInvalid", err)
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback() //nolint:errcheck // committed state is not used after the assertion

	if _, err := CheckReportingOwnerTx(ctx, tx, company, user.ID); err != nil {
		t.Fatalf("owner recheck inside tx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reporting_owners WHERE company_id=$1 AND user_id=$2`,
		company, user.ID); err != nil {
		t.Fatalf("delete membership in tx: %v", err)
	}
	if _, err := CheckReportingOwnerTx(ctx, tx, company, user.ID); !errors.Is(err, ErrReportingOwnerNotMember) {
		t.Fatalf("recheck after in-tx removal = %v, want ErrReportingOwnerNotMember", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	// The rolled-back delete never happened: the grant is still stored and the
	// request-time check still accepts it.
	if _, err := CheckReportingOwner(ctx, d, company, user.ID); err != nil {
		t.Fatalf("check after rollback: %v", err)
	}
}
