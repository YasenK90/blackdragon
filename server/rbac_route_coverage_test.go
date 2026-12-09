package server

// Route-permission mapping coverage (RedDragon Phase 2G follow-up).
//
// permissionForRequest maps an authenticated API route to an RBAC
// module:action. An unmapped route passes by design (the fail-open valve that
// keeps an operator from being locked out). That valve is safe only while the
// unmapped set is small and deliberate — otherwise a route silently carries no
// authorization. This test pins the set: every authenticated route either maps
// to a permission or is named in documentedFailOpen with a reason. A new route
// added without mapping fails here until its author decides which it is.

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/blackdragon/blackdragon/server/perm"
)

// documentedFailOpen lists authenticated route patterns that deliberately carry
// no RBAC permission. Grouped by family; each entry says why fail-open is safe
// (no cross-user data beyond what a mapped module already gates, or a global
// read that every signed-in operator may see).
var documentedFailOpen = []string{
	// POST /api/active and POST /api/conversations are UI wake-and-start handlers:
	// they key off the caller's own session and return nothing another operator
	// could read from them; every record they touch is gated by task:read/write.
	"POST /api/active",
	"POST /api/conversations",
	// SSE/event streams: live UI telemetry, session-scoped, never a record store.
	"GET /api/events",
}

// documentedFailOpenPrefixes are families whose individual routes are all
// fail-open for the same reason; a route under one of these prefixes is covered.
var documentedFailOpenPrefixes = []string{}

func failOpenDocumented(pattern string) bool {
	for _, p := range documentedFailOpen {
		if pattern == p {
			return true
		}
	}
	_, path, _ := strings.Cut(pattern, " ")
	for _, pre := range documentedFailOpenPrefixes {
		if strings.HasPrefix(path, pre) {
			return true
		}
	}
	return false
}

func TestEveryAuthenticatedRouteIsMappedOrDocumented(t *testing.T) {
	s := &Server{}
	wildcard := regexp.MustCompile(`\{[^}]*\}`)
	for pattern, p := range s.apiRoutes().perms {
		if p != perm.Authenticated {
			continue
		}
		method, rawPath, _ := strings.Cut(pattern, " ")
		// permissionForRequest works on a concrete path; substitute placeholder
		// segments so the prefix matchers see the family, not the template.
		path := wildcard.ReplaceAllString(rawPath, "x")
		if permissionForRequest(method, path) == "" && !failOpenDocumented(pattern) {
			t.Errorf("%s carries no RBAC permission and is not in documentedFailOpen; "+
				"map it in permissionForRequest or document why fail-open is safe", pattern)
		}
	}
}

var _ = http.MethodGet // keep the import stable if entries above change
