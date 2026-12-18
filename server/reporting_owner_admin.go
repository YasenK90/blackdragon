package server

// Audited company-ownership administration (Phase 8A).
//
// Only an administrator may grant, list or revoke reporting_owners rows:
//   - a valid legacy shared-admin session, or
//   - a named account whose RBAC roles include the system administrator role.
// The legacy shared login itself is still refused by the owner decision routes;
// this endpoint is only how an administrator provisions a named human owner.
//
// A grant may target an existing account by user_id/username, or create a new
// local named account (username + password) in the same request, so a fresh
// deployment can provision its first owner without manual SQL. Passwords are
// bcrypt-hashed, never returned or audited. A named administrator cannot grant
// ownership to their own account.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/server/perm"
)

const (
	maxReportingOwnerBody = 64 << 10
	maxOwnerUsernameRunes = 128
)

var (
	errReportingAdminSession     = errors.New("reporting admin: a verified session is required")
	errReportingAdminRequired    = errors.New("reporting admin: administrator role required")
	errReportingAdminUnavailable = errors.New("reporting admin: state unavailable")
)

func (s *Server) registerReportingOwnerRoutes(mux *apiMux) {
	s.handle(mux, "GET /api/reporting/owners", perm.Authenticated, s.reportingOwnerList)
	s.handle(mux, "POST /api/reporting/owners", perm.Authenticated, s.reportingOwnerGrant)
	s.handle(mux, "DELETE /api/reporting/owners/{user_id}", perm.Authenticated, s.reportingOwnerRevoke)
}

// AuthorizeReportingAdmin returns the acting administrator. A legacy shared-login
// token has no uid (userID 0) and is accepted as the built-in admin; a named
// token must have an active user_sessions row and the administrator RBAC role.
func (s *Server) AuthorizeReportingAdmin(r *http.Request) (actor string, userID int64, err error) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return "", 0, errReportingAdminUnavailable
	}
	if r == nil {
		return "", 0, errReportingAdminSession
	}
	tok := extractToken(r)
	if tok == "" || !s.sessionOK(tok) {
		return "", 0, errReportingAdminSession
	}
	claims, ok := parseSessionJWT(tok, s.jwtKey)
	if !ok {
		return "", 0, errReportingAdminSession
	}
	if claims.UID == "" {
		return "BlackDragon", 0, nil
	}
	uid, ok := reportingOwnerUID(claims.UID)
	if !ok {
		return "", 0, errReportingAdminSession
	}
	acc, err := s.m.pg.ResolveRBACAccess(uid)
	if err != nil {
		return "", 0, errReportingAdminUnavailable
	}
	if acc == nil || !acc.User.Enabled {
		return "", 0, errReportingAdminSession
	}
	if !hasRole(acc, db.RBACRoleAdmin) {
		return acc.User.Username, uid, errReportingAdminRequired
	}
	return acc.User.Username, uid, nil
}

func (s *Server) requireReportingAdmin(w http.ResponseWriter, r *http.Request) (actor string, userID int64, ok bool) {
	actor, userID, err := s.AuthorizeReportingAdmin(r)
	switch {
	case err == nil:
		return actor, userID, true
	case errors.Is(err, errReportingAdminUnavailable):
		s.auditReportingDenial(r, "admin_state_unavailable")
		writeErr(w, 503, "administrator state is unavailable")
	case errors.Is(err, errReportingAdminSession):
		s.auditReportingDenial(r, "admin_session_required")
		writeErr(w, 401, "a verified session is required")
	case errors.Is(err, errReportingAdminRequired):
		s.auditReportingDenial(r, "admin_role_required")
		writeErr(w, 403, "administrator role required")
	default:
		s.auditReportingDenial(r, "admin_check_failed")
		writeErr(w, 500, "cannot verify administrator")
	}
	return "", 0, false
}

func (s *Server) reportingOwnerList(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	actor, _, ok := s.requireReportingAdmin(w, r)
	if !ok {
		return
	}
	owners, err := s.m.pg.ListReportingOwners(r.Context(), companyID)
	if err != nil {
		s.auditReportingDenial(r, "owner_list_failed")
		writeErr(w, 500, "cannot list reporting owners")
		return
	}
	s.sAudit(r, actor, "reporting", "list_reporting_owners", "success", "listed reporting owners",
		map[string]any{"company_id": companyID, "count": len(owners)})
	writeJSON(w, 200, map[string]any{"company_id": companyID, "owners": owners})
}

type reportingOwnerGrantRequest struct {
	UserID      int64  `json:"user_id"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

func decodeReportingOwnerGrant(w http.ResponseWriter, r *http.Request) (reportingOwnerGrantRequest, error) {
	var req reportingOwnerGrantRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportingOwnerBody))
	if err != nil {
		return req, errors.New("invalid owner grant body")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, errors.New("invalid owner grant body")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return req, errors.New("trailing data after owner grant document")
	}
	req.Username = strings.TrimSpace(req.Username)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	req.Email = strings.TrimSpace(req.Email)
	if req.UserID < 0 {
		return req, errors.New("user_id must not be negative")
	}
	if (req.UserID > 0) == (req.Username != "") {
		return req, errors.New("provide exactly one of user_id or username")
	}
	if len([]rune(req.Username)) > maxOwnerUsernameRunes {
		return req, errors.New("username is too long")
	}
	return req, nil
}

func (s *Server) reportingOwnerGrant(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	actor, adminUserID, ok := s.requireReportingAdmin(w, r)
	if !ok {
		return
	}
	req, err := decodeReportingOwnerGrant(w, r)
	if err != nil {
		s.auditReportingDenial(r, "invalid_owner_grant")
		writeErr(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	var user *db.User
	created := false
	if req.UserID > 0 {
		u, err := s.m.pg.GetUserByID(req.UserID)
		if err != nil {
			writeErr(w, 500, "cannot load user")
			return
		}
		if u == nil {
			s.auditReportingDenial(r, "owner_user_not_found")
			writeErr(w, 404, "no such user")
			return
		}
		user = u
	} else {
		u, err := s.m.pg.GetUserByUsername(req.Username)
		if err != nil {
			writeErr(w, 500, "cannot load user")
			return
		}
		if u == nil {
			if req.Password == "" {
				s.auditReportingDenial(r, "new_owner_password_required")
				writeErr(w, 422, "a password is required to create a new named account")
				return
			}
			if msg := validatePassword(req.Password); msg != "" {
				s.auditReportingDenial(r, "weak_owner_password")
				writeErr(w, 400, msg)
				return
			}
			hash, herr := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
			if herr != nil {
				writeErr(w, 500, "password encryption failed")
				return
			}
			display := req.DisplayName
			if display == "" {
				display = req.Username
			}
			var email *string
			if req.Email != "" {
				e := req.Email
				email = &e
			}
			u, herr = s.m.pg.CreateUser(db.NewUser{
				Username:     req.Username,
				DisplayName:  display,
				Email:        email,
				PasswordHash: string(hash),
				Source:       db.UserSourceLocal,
			})
			if herr != nil {
				if errors.Is(herr, db.ErrUsernameTaken) {
					s.auditReportingDenial(r, "owner_username_taken")
					writeErr(w, 409, "username is already taken")
					return
				}
				if errors.Is(herr, db.ErrUserInvalid) {
					s.auditReportingDenial(r, "invalid_owner_username")
					writeErr(w, 400, herr.Error())
					return
				}
				writeErr(w, 500, "cannot create named account")
				return
			}
			created = true
		} else if req.Password != "" {
			s.auditReportingDenial(r, "owner_password_not_allowed")
			writeErr(w, 400, "password may only be supplied when creating a new account")
			return
		}
		user = u
	}
	if user.DisabledAt != nil || user.Source != db.UserSourceLocal && !reportingOwnerSourceAllowed(user.Source) {
		s.auditReportingDenial(r, "owner_user_ineligible")
		writeErr(w, 422, "account is not eligible as a reporting owner")
		return
	}
	if adminUserID > 0 && adminUserID == user.ID {
		if created {
			_, _ = s.m.pg.Exec(`DELETE FROM users WHERE id=$1`, user.ID)
		}
		s.auditReportingDenial(r, "self_grant_forbidden")
		writeErr(w, 403, "an administrator cannot grant ownership to their own account")
		return
	}
	if err := s.m.pg.AddReportingOwner(ctx, companyID, user.ID); err != nil {
		if created {
			_, _ = s.m.pg.Exec(`DELETE FROM users WHERE id=$1`, user.ID)
		}
		switch {
		case errors.Is(err, db.ErrReportingOwnerIneligible):
			s.auditReportingDenial(r, "owner_user_ineligible")
			writeErr(w, 422, "account is not eligible as a reporting owner")
		case errors.Is(err, db.ErrReportingOwnerInvalid):
			s.auditReportingDenial(r, "invalid_owner_grant")
			writeErr(w, 400, err.Error())
		default:
			writeErr(w, 500, "cannot grant reporting ownership")
		}
		return
	}
	s.sAudit(r, actor, "reporting", "grant_reporting_owner", "success", "granted reporting ownership",
		map[string]any{"company_id": companyID, "target_user_id": user.ID, "username": user.Username})
	writeJSON(w, 200, map[string]any{
		"company_id":      companyID,
		"user_id":         user.ID,
		"username":        user.Username,
		"display_name":    user.DisplayName,
		"account_created": created,
		"granted":         true,
	})
}

// reportingOwnerSourceAllowed mirrors db reportingOwnerHumanSource's closed set
// for the pre-check so a disabled/non-human account is refused with 422 before
// the storage call. The storage layer still enforces the live check.
func reportingOwnerSourceAllowed(source string) bool {
	switch source {
	case db.UserSourceLocal, db.UserSourceOIDC, db.UserSourceSAML, db.UserSourceLDAP, db.UserSourceSCIM:
		return true
	default:
		return false
	}
}

func (s *Server) reportingOwnerRevoke(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	actor, _, ok := s.requireReportingAdmin(w, r)
	if !ok {
		return
	}
	targetID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("user_id")), 10, 64)
	if err != nil || targetID <= 0 {
		s.auditReportingDenial(r, "invalid_owner_revoke")
		writeErr(w, 400, "user_id must be a positive integer")
		return
	}
	removed, err := s.m.pg.RemoveReportingOwner(r.Context(), companyID, targetID)
	if err != nil {
		writeErr(w, 500, "cannot revoke reporting ownership")
		return
	}
	s.sAudit(r, actor, "reporting", "revoke_reporting_owner", "success", "revoked reporting ownership",
		map[string]any{"company_id": companyID, "target_user_id": targetID, "removed": removed})
	writeJSON(w, 200, map[string]any{"company_id": companyID, "user_id": targetID, "removed": removed})
}
