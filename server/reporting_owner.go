package server

// Company-scoped reporting-owner authorization (Phase 6).
//
// This file is the server-side gate for the reporting proposal/activation
// decisions owned by other packages. It registers no route: the integration
// that later wires approvals should call:
//
//	owner, err := s.AuthorizeReportingOwner(r, companyID)
//	// 401/403 on err; otherwise owner.UserID is the authenticated human owner
//	...
//	// inside the decision transaction:
//	_, err = RecheckReportingOwnerTx(ctx, tx, companyID, owner.UserID)
//	// return err to veto the decision when the owner changed underneath it
//
// Authorization is deliberately independent of RBAC: it never reads
// rbac.enforce, a role, a permission key or the legacy administrator identity.
// An administrator or a report:write operator is denied unless the company's
// reporting_owners row names that account. The token must be a verified named
// session (uid claim); the legacy shared login, agent/non-numeric principals
// and disabled accounts are denied even when RBAC enforcement is off.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"github.com/blackdragon/blackdragon/db"
)

var (
	// ErrReportingOwnerSession: no verified named-user session, a malformed or
	// non-numeric uid, or any other token-level failure. The legacy shared
	// login carries no uid and lands here.
	ErrReportingOwnerSession = errors.New("reporting owner: a verified named-user session is required")
	// ErrReportingOwnerPasswordVersion: the token's password version does not
	// match the live auth.password_version. A password change revokes owner
	// authority for tokens issued before it.
	ErrReportingOwnerPasswordVersion = errors.New("reporting owner: session predates the current password version")
	// ErrReportingOwnerUnavailable: the live password-version read failed.
	// Callers should fail closed (typically 503) rather than treating this as
	// an authorization decision.
	ErrReportingOwnerUnavailable = errors.New("reporting owner: session state is unavailable")
)

// reportingOwnerClaims is the named-account JWT shape. uid is OG's users.id as
// text; pwd is the auth.password_version the token was issued under. A token
// without uid is the legacy shared-admin login and is never an owner token.
// pwd is a pointer so an omitted claim is distinguishable from an explicit
// version 0: omitted is always refused, while 0 is accepted only when the live
// version is also 0.
type reportingOwnerClaims struct {
	jwt.RegisteredClaims
	UID string `json:"uid,omitempty"`
	Pwd *int64 `json:"pwd,omitempty"`
}

// parseReportingOwnerToken verifies an owner session token: HS256 signature,
// required expiry, and the issuer/audience when present (legacy compatibility
// follows parseSessionJWT; a token that names a wrong issuer or audience is
// rejected).
func parseReportingOwnerToken(tokenStr string, key []byte) (*reportingOwnerClaims, bool) {
	if tokenStr == "" || len(key) == 0 {
		return nil, false
	}
	claims := &reportingOwnerClaims{}
	t, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return key, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil || !t.Valid {
		return nil, false
	}
	if claims.Issuer != "" && claims.Issuer != jwtIssuer {
		return nil, false
	}
	if len(claims.Audience) > 0 && !slices.Contains(claims.Audience, jwtAudience) {
		return nil, false
	}
	return claims, true
}

// reportingOwnerUID accepts only a canonical positive users.id. Anything else
// (the empty claim of a legacy token, "agent:planner", a signed/exponent form)
// is not a human account identity.
func reportingOwnerUID(uid string) (int64, bool) {
	if uid == "" || len(uid) > 19 {
		return 0, false
	}
	for i := 0; i < len(uid); i++ {
		if uid[i] < '0' || uid[i] > '9' {
			return 0, false
		}
	}
	id, err := strconv.ParseInt(uid, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// liveReportingOwnerPasswordVersion reads auth.password_version from the
// database on every check. It deliberately does not use s.pwdVersion: the
// cached value is refreshed only at login/startup, and an owner decision must
// be refused as soon as a committed password change is visible, not when this
// process next notices it.
func (s *Server) liveReportingOwnerPasswordVersion() (int64, error) {
	raw, ok, err := s.m.pg.GetSetting(s.passwordVersionKey())
	if err != nil {
		return 0, fmt.Errorf("%w: read password version: %v", ErrReportingOwnerUnavailable, err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return 0, ErrReportingOwnerUnavailable
	}
	return n, nil
}

// AuthorizeReportingOwner returns the explicit owner principal for the request
// when, and only when, all of these hold:
//
//   - the bearer token is a verified, unexpired HS256 session token;
//   - it carries a numeric named uid (the legacy shared login and agent
//     identities such as "agent:..." do not);
//   - its password version equals the live auth.password_version;
//   - reporting_owners has an explicit row for (companyID, uid); and
//   - the live users row is not disabled and has a human identity source.
//
// RBAC roles and permissions are not consulted. Any non-database failure is
// safe to answer as an authorization denial; ErrReportingOwnerUnavailable is
// marked so the caller can answer 503 instead.
func (s *Server) AuthorizeReportingOwner(r *http.Request, companyID int64) (*db.ReportingOwner, error) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil, ErrReportingOwnerUnavailable
	}
	if r == nil {
		return nil, ErrReportingOwnerSession
	}
	claims, ok := parseReportingOwnerToken(extractToken(r), s.jwtKey)
	if !ok {
		return nil, ErrReportingOwnerSession
	}
	userID, ok := reportingOwnerUID(claims.UID)
	if !ok {
		return nil, ErrReportingOwnerSession
	}
	if claims.Pwd == nil {
		return nil, ErrReportingOwnerPasswordVersion
	}
	version, err := s.liveReportingOwnerPasswordVersion()
	if err != nil {
		return nil, err
	}
	if *claims.Pwd != version {
		return nil, ErrReportingOwnerPasswordVersion
	}
	return db.CheckReportingOwner(r.Context(), s.m.pg, companyID, userID)
}

// RecheckReportingOwnerTx re-verifies the same principal inside the decision
// transaction. Pass the owner.UserID returned by AuthorizeReportingOwner (never
// a request-body identity). The check uses the transaction, locks the
// membership and account rows it reads, and returns a non-nil error to veto the
// decision if the grant was revoked, the account disabled, or the identity is
// no longer human.
func RecheckReportingOwnerTx(ctx context.Context, tx *sql.Tx, companyID, userID int64) (*db.ReportingOwner, error) {
	return db.CheckReportingOwnerTx(ctx, tx, companyID, userID)
}
