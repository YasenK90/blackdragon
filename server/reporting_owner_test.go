package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/blackdragon/blackdragon/db"
)

var reportingOwnerServerTestSeq atomic.Int64

func newReportingOwnerTestServer(t *testing.T) (*Server, *db.DB) {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { m.Close() })
	s := &Server{m: m, jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	s.reportingRelease = func(context.Context) (string, string, error) {
		return "test-git-revision", strings.Repeat("a", 64), nil
	}
	return s, m.pg
}

func reportingOwnerServerTestName(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), reportingOwnerServerTestSeq.Add(1))
}

func newReportingOwnerServerCompany(t *testing.T, d *db.DB) int64 {
	t.Helper()
	name := reportingOwnerServerTestName("reporting-owner")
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

func newReportingOwnerServerUser(t *testing.T, d *db.DB) *db.User {
	t.Helper()
	u, err := d.CreateUser(db.NewUser{
		Username:    reportingOwnerServerTestName("owner"),
		DisplayName: "Reporting Owner",
		Source:      db.UserSourceLocal,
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

// setReportingOwnerServerVersion points the server at a unique password-version
// setting so the test does not disturb auth.password_version on a shared DB.
func setReportingOwnerServerVersion(t *testing.T, s *Server, raw string) {
	t.Helper()
	key := reportingOwnerServerTestName("test.reporting_owner.version")
	s.authVersionKey = key
	t.Cleanup(func() {
		if _, err := s.m.pg.Exec(`DELETE FROM settings WHERE key=$1`, key); err != nil {
			t.Errorf("cleanup setting %s: %v", key, err)
		}
	})
	if raw != "" {
		if err := s.m.pg.SetSetting(s.authVersionKey, raw); err != nil {
			t.Fatalf("set password version: %v", err)
		}
	}
}

type reportingOwnerTestClaims struct {
	jwt.RegisteredClaims
	UID string `json:"uid,omitempty"`
	Pwd *int64 `json:"pwd,omitempty"`
}

func reportingOwnerTestPwd(v int64) *int64 { return &v }

func reportingOwnerTestClaimsFor(uid string, pwd *int64) reportingOwnerTestClaims {
	return reportingOwnerTestClaims{
		UID: uid,
		Pwd: pwd,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{jwtAudience},
			Subject:   "BlackDragon",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
}

func signReportingOwnerTestToken(t *testing.T, method jwt.SigningMethod, key any, c reportingOwnerTestClaims) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(method, c).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return tok
}

func reportingOwnerTestRequest(token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/reporting/owner", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestAuthorizeReportingOwnerAcceptsOnlyExplicitCompanyOwner(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	otherCompany := newReportingOwnerServerCompany(t, d)
	user := newReportingOwnerServerUser(t, d)
	if err := d.AddReportingOwner(context.Background(), company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	token := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3)))

	owner, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(token), company)
	if err != nil {
		t.Fatalf("authorize owner: %v", err)
	}
	if owner.UserID != user.ID || owner.Username != user.Username || owner.CompanyID != company {
		t.Fatalf("authorized owner = %+v, want company %d user %d (%s)", owner, company, user.ID, user.Username)
	}

	// Company scope is the pair: the same valid session is not an owner of
	// another company.
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(token), otherCompany); !errors.Is(err, db.ErrReportingOwnerNotMember) {
		t.Fatalf("cross-company authorize = %v, want ErrReportingOwnerNotMember", err)
	}

	// The transaction-level recheck accepts the same explicit grant.
	tx, err := d.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if _, err := RecheckReportingOwnerTx(context.Background(), tx, company, user.ID); err != nil {
		t.Fatalf("transaction recheck: %v", err)
	}
	// The recheck holds FOR SHARE on the membership row until this transaction
	// ends; revoking without ending it first would block as designed.
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback recheck tx: %v", err)
	}

	// Revoking the membership takes effect on the next request: a role,
	// permission or earlier authorization is not retained.
	if removed, err := d.RemoveReportingOwner(context.Background(), company, user.ID); err != nil || !removed {
		t.Fatalf("remove owner = %v/%v", removed, err)
	}
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(token), company); !errors.Is(err, db.ErrReportingOwnerNotMember) {
		t.Fatalf("authorize after revocation = %v, want ErrReportingOwnerNotMember", err)
	}
}

func TestAuthorizeReportingOwnerRejectsLegacyAgentAndInvalidSessions(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	user := newReportingOwnerServerUser(t, d)
	if err := d.AddReportingOwner(context.Background(), company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	legacy, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign legacy token: %v", err)
	}
	expired := reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3))
	expired.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	wrongIssuer := reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3))
	wrongIssuer.Issuer = "someone-else"
	wrongAudience := reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3))
	wrongAudience.Audience = jwt.ClaimStrings{"other-api"}
	noExpiry := reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3))
	noExpiry.ExpiresAt = nil
	noVersion := reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), nil)
	noVersion.ExpiresAt = jwt.NewNumericDate(time.Now().Add(time.Hour))

	for _, tc := range []struct {
		name string
		tok  string
		want error
	}{
		{"no token", "", ErrReportingOwnerSession},
		{"legacy shared login", legacy, ErrReportingOwnerSession},
		{"agent identity", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
			reportingOwnerTestClaimsFor("agent:planner", reportingOwnerTestPwd(3))), ErrReportingOwnerSession},
		{"empty uid", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
			reportingOwnerTestClaimsFor("", reportingOwnerTestPwd(3))), ErrReportingOwnerSession},
		{"zero uid", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
			reportingOwnerTestClaimsFor("0", reportingOwnerTestPwd(3))), ErrReportingOwnerSession},
		{"non-canonical uid", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
			reportingOwnerTestClaimsFor("12e3", reportingOwnerTestPwd(3))), ErrReportingOwnerSession},
		{"expired", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey, expired), ErrReportingOwnerSession},
		{"no expiry", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey, noExpiry), ErrReportingOwnerSession},
		{"wrong issuer", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey, wrongIssuer), ErrReportingOwnerSession},
		{"wrong audience", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey, wrongAudience), ErrReportingOwnerSession},
		{"wrong key", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, []byte("another-key-another-key-another-k"),
			reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3))), ErrReportingOwnerSession},
		{"HS512", signReportingOwnerTestToken(t, jwt.SigningMethodHS512, s.jwtKey,
			reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3))), ErrReportingOwnerSession},
		{"no password version", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey, noVersion), ErrReportingOwnerPasswordVersion},
		{"unknown account without membership", signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
			reportingOwnerTestClaimsFor(fmt.Sprint(user.ID+1<<40), reportingOwnerTestPwd(3))), db.ErrReportingOwnerNotMember},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(tc.tok), company); !errors.Is(err, tc.want) {
				t.Fatalf("authorize = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestAuthorizeReportingOwnerUsesLivePasswordVersion(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "4")
	company := newReportingOwnerServerCompany(t, d)
	user := newReportingOwnerServerUser(t, d)
	if err := d.AddReportingOwner(context.Background(), company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	uid := fmt.Sprint(user.ID)

	current := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(uid, reportingOwnerTestPwd(4)))
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(current), company); err != nil {
		t.Fatalf("authorize current version: %v", err)
	}
	stale := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(uid, reportingOwnerTestPwd(3)))
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(stale), company); !errors.Is(err, ErrReportingOwnerPasswordVersion) {
		t.Fatalf("authorize stale version = %v, want ErrReportingOwnerPasswordVersion", err)
	}

	// The process-wide cached version is deliberately stale here: the owner
	// check must read the committed setting, not s.pwdVersion.
	s.pwdVersion.Store(4)
	if err := d.SetSetting(s.authVersionKey, "5"); err != nil {
		t.Fatalf("advance password version: %v", err)
	}
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(current), company); !errors.Is(err, ErrReportingOwnerPasswordVersion) {
		t.Fatalf("authorize after committed change = %v, want ErrReportingOwnerPasswordVersion", err)
	}
	next := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(uid, reportingOwnerTestPwd(5)))
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(next), company); err != nil {
		t.Fatalf("authorize new version: %v", err)
	}

	// A database with no version setting is version 0; a token issued at 0 is
	// accepted, and a token that omits the claim is still refused.
	setReportingOwnerServerVersion(t, s, "")
	zero := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(uid, reportingOwnerTestPwd(0)))
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(zero), company); err != nil {
		t.Fatalf("authorize version 0: %v", err)
	}
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(
		signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
			reportingOwnerTestClaimsFor(uid, nil))), company); !errors.Is(err, ErrReportingOwnerPasswordVersion) {
		t.Fatalf("authorize missing claim = %v, want ErrReportingOwnerPasswordVersion", err)
	}
}

func TestAuthorizeReportingOwnerRejectsDisabledOwner(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	user := newReportingOwnerServerUser(t, d)
	if err := d.AddReportingOwner(context.Background(), company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	token := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3)))

	if _, err := d.Exec(`UPDATE users SET disabled_at=now() WHERE id=$1`, user.ID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(token), company); !errors.Is(err, db.ErrReportingOwnerIneligible) {
		t.Fatalf("authorize disabled owner = %v, want ErrReportingOwnerIneligible", err)
	}
}

// TestAuthorizeReportingOwnerIgnoresRBACRoles proves an ordinary reporting
// writer is not an owner, even with RBAC enforcement explicitly turned off.
func TestAuthorizeReportingOwnerIgnoresRBACRoles(t *testing.T) {
	s, d := newReportingOwnerTestServer(t)
	setReportingOwnerServerVersion(t, s, "3")
	company := newReportingOwnerServerCompany(t, d)
	user := newReportingOwnerServerUser(t, d)

	roleID := reportingOwnerServerTestName("owner-test-writer")
	if _, err := d.Exec(`INSERT INTO rbac_roles(id,name,description,scope,is_system)
		VALUES ($1,$2,'','all',false)`, roleID, roleID); err != nil {
		t.Fatalf("insert writer role: %v", err)
	}
	t.Cleanup(func() {
		if _, err := d.Exec(`DELETE FROM rbac_roles WHERE id=$1`, roleID); err != nil {
			t.Errorf("cleanup role %s: %v", roleID, err)
		}
	})
	if _, err := d.Exec(`INSERT INTO rbac_role_permissions(role_id,permission_key)
		VALUES ($1,'report:write')`, roleID); err != nil {
		t.Fatalf("grant report:write: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO rbac_user_roles(user_id,role_id) VALUES ($1,$2)`, user.ID, roleID); err != nil {
		t.Fatalf("assign writer role: %v", err)
	}
	access, err := d.ResolveRBACAccess(user.ID)
	if err != nil {
		t.Fatalf("resolve access: %v", err)
	}
	if !access.Permissions["report:write"] {
		t.Fatalf("test account lacks report:write: %+v", access.Permissions)
	}

	// Turn enforcement off for the duration; the owner check must not consult
	// it either way.
	previous, hadPrevious, err := d.GetSetting(settingRBACEnforce)
	if err != nil {
		t.Fatalf("read rbac setting: %v", err)
	}
	t.Cleanup(func() {
		if hadPrevious {
			_ = d.SetSetting(settingRBACEnforce, previous)
			return
		}
		if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, settingRBACEnforce); err != nil {
			t.Errorf("cleanup rbac setting: %v", err)
		}
	})
	if err := d.SetBool(settingRBACEnforce, false); err != nil {
		t.Fatalf("disable rbac enforcement: %v", err)
	}

	token := signReportingOwnerTestToken(t, jwt.SigningMethodHS256, s.jwtKey,
		reportingOwnerTestClaimsFor(fmt.Sprint(user.ID), reportingOwnerTestPwd(3)))
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(token), company); !errors.Is(err, db.ErrReportingOwnerNotMember) {
		t.Fatalf("authorize ordinary writer with RBAC off = %v, want ErrReportingOwnerNotMember", err)
	}

	// The explicit grant is what confers authority, still with RBAC off.
	if err := d.AddReportingOwner(context.Background(), company, user.ID); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if _, err := s.AuthorizeReportingOwner(reportingOwnerTestRequest(token), company); err != nil {
		t.Fatalf("authorize explicit owner with RBAC off: %v", err)
	}
}
