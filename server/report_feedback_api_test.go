package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/server/perm"
)

// feedbackTestServer builds a Server with a real DB and a JWT key, and mints
// tokens for attribution tests. The task/snapshot fixtures are created by the
// test that needs them.
func feedbackTestServer(t *testing.T) (*Server, []byte) {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { m.Close() })
	key := []byte("0123456789abcdef0123456789abcdef")
	s := &Server{m: m, jwtKey: key}
	s.pwdState.Store(pwdReady)
	return s, key
}

// No session is refused, and a valid session cannot attribute feedback to
// another reviewer by putting a name in the body.
func TestReportFeedbackEndpointsRequireSession(t *testing.T) {
	s, key := feedbackTestServer(t)
	taskID, snapID := feedbackFixture(t, s)

	// No Authorization header at all.
	req := feedbackHTTP(t, "POST", "/api/tasks/"+taskID+"/report/feedback", taskID, `{"snapshot_id":1,"category":"accuracy","verdict":"correct"}`)
	w := httptest.NewRecorder()
	s.reportFeedbackPost(w, req)
	if w.Code != 401 {
		t.Fatalf("anonymous POST status = %d, want 401", w.Code)
	}

	// A valid session whose subject the server derives itself.
	tok, err := signJWT(key)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"snapshot_id":%d,"category":"accuracy","verdict":"correct","reviewer":"someone-else"}`, snapID)
	req = feedbackHTTP(t, "POST", "/api/tasks/"+taskID+"/report/feedback", taskID, body)
	req.Header.Set("Authorization", "Bearer "+tok)
	w = httptest.NewRecorder()
	s.reportFeedbackPost(w, req)
	if w.Code != 201 {
		t.Fatalf("authenticated POST status = %d body=%s", w.Code, w.Body.String())
	}
	got, err := s.m.pg.ListReportFeedback(snapID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("stored %d rows", len(got))
	}
	if got[0].Reviewer == "someone-else" || got[0].Reviewer == "" {
		t.Fatalf("reviewer = %q; identity must come from the session, not the body", got[0].Reviewer)
	}
}

// A snapshot that belongs to another task is refused: a reviewer cannot attach
// feedback to a report they are not reviewing.
func TestReportFeedbackRejectsForeignSnapshot(t *testing.T) {
	s, key := feedbackTestServer(t)
	taskID, _ := feedbackFixture(t, s)
	_, otherSnap := feedbackFixtureWithTask(t, s, "feedback-other-task")

	tok, err := signJWT(key)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"snapshot_id":%d,"category":"accuracy","verdict":"correct"}`, otherSnap)
	req := feedbackHTTP(t, "POST", "/api/tasks/"+taskID+"/report/feedback", taskID, body)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.reportFeedbackPost(w, req)
	if w.Code != 404 {
		t.Fatalf("foreign snapshot status = %d, want 404", w.Code)
	}
}

// Validation failures are 400 with no row; the list endpoint returns only the
// requested task's feedback.
func TestReportFeedbackValidationAndListing(t *testing.T) {
	s, key := feedbackTestServer(t)
	taskID, snapID := feedbackFixture(t, s)
	tok, err := signJWT(key)
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string) int {
		req := feedbackHTTP(t, "POST", "/api/tasks/"+taskID+"/report/feedback", taskID, body)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		s.reportFeedbackPost(w, req)
		return w.Code
	}
	if code := post(`{"snapshot_id":` + fmt.Sprint(snapID) + `,"category":"vibes","verdict":"correct"}`); code != 400 {
		t.Fatalf("unknown category status = %d, want 400", code)
	}
	if code := post(`{"snapshot_id":` + fmt.Sprint(snapID) + `,"category":"accuracy","verdict":"incorrect"}`); code != 400 {
		t.Fatalf("problem verdict without reason status = %d, want 400", code)
	}
	if code := post(`{"snapshot_id":` + fmt.Sprint(snapID) + `,"category":"clarity","verdict":"2","reason":"ok"}`); code != 201 {
		t.Fatalf("valid feedback status = %d", code)
	}

	req := feedbackHTTP(t, "GET", "/api/tasks/"+taskID+"/report/feedback?snapshot_id="+fmt.Sprint(snapID), taskID, "")
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.reportFeedbackList(w, req)
	if w.Code != 200 {
		t.Fatalf("list status = %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Feedback []db.ReportFeedback `json:"feedback"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Feedback) != 1 || out.Feedback[0].Verdict != "2" {
		t.Fatalf("listed feedback = %+v", out.Feedback)
	}

	// The GET is authenticated too.
	req = feedbackHTTP(t, "GET", "/api/tasks/"+taskID+"/report/feedback", taskID, "")
	w = httptest.NewRecorder()
	s.reportFeedbackList(w, req)
	if w.Code != 401 {
		t.Fatalf("anonymous GET status = %d, want 401", w.Code)
	}
}

// feedbackFixture creates one real task (so the endpoint's task lookup
// succeeds) plus a snapshot to attach feedback to, both cleaned up with the
// test.
func feedbackFixture(t *testing.T, s *Server) (taskID string, snapshotID int64) {
	t.Helper()
	return feedbackFixtureWithTask(t, s, "")
}

// feedbackFixtureWithTask creates a task for the given description (a fresh one
// when desc is empty) and a snapshot for it. A distinct desc yields a distinct
// task, which the foreign-snapshot test relies on.
func feedbackFixtureWithTask(t *testing.T, s *Server, desc string) (string, int64) {
	t.Helper()
	if desc == "" {
		desc = "feedback fixture " + time.Now().Format("150405.000000")
	}
	task, err := s.m.CreateTask(desc, "feedback test goal", nil, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM report_feedback WHERE task_id=$1`, task.ID)
		_, _ = s.m.pg.Exec(`DELETE FROM report_snapshots WHERE task_id=$1`, task.ID)
		_, _ = s.m.pg.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	})
	snap, err := s.m.pg.SaveReportSnapshot(db.ReportSnapshot{TaskID: task.ID, BundleDigest: "sha-fixture", Bundle: []byte(`{}`), Locale: "en-US"})
	if err != nil {
		t.Fatal(err)
	}
	return task.ID, snap
}

// feedbackHTTP builds a request whose {id} path value is populated the way
// the router would populate it. httptest.NewRequest leaves path values empty,
// which would make the handler resolve the active task instead of this one.
func feedbackHTTP(t *testing.T, method, target, taskID, body string) *http.Request {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	r.SetPathValue("id", taskID)
	return r
}

// The routes are registered with an explicit permission: a route missing from
// the permission map is denied, so this pins the two feedback routes.
func TestReportFeedbackRoutesAreRegistered(t *testing.T) {
	s := &Server{}
	mux := newAPIMux()
	s.registerRedDragonRoutes(mux)
	if got := mux.perms["POST /api/tasks/{id}/report/feedback"]; got != perm.Authenticated {
		t.Fatalf("POST route perm = %v", got)
	}
	if got := mux.perms["GET /api/tasks/{id}/report/feedback"]; got != perm.Authenticated {
		t.Fatalf("GET route perm = %v", got)
	}
}
