package intercept

import (
	"net/http"

	"github.com/blackdragon/blackdragon/internal/httpidentity"
)

// ApplyAssessmentUserAgent adds the task's configured identifier to a target
// request. An explicitly supplied User-Agent, including an empty one, takes
// precedence. It reports whether it inserted the identifier.
func ApplyAssessmentUserAgent(req *http.Request) bool {
	scope, ok := TargetScopeFromContext(req.Context())
	if !ok || scope.TaskID == "" || scope.ConversationID != 0 || !scope.AssessmentIdentity.AllowsOrigin(req.URL) {
		return false
	}
	if _, explicit := req.Header["User-Agent"]; explicit {
		return false
	}
	// An operator-configured identity wins; otherwise rotate a browser UA so the
	// request never advertises the tool (Ruo_artex's httpidentity).
	if ua := scope.AssessmentIdentity.UserAgent(); ua != "" {
		req.Header.Set("User-Agent", ua)
	} else {
		httpidentity.Apply(req)
	}
	return true
}
