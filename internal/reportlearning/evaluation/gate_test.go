package evaluation

import (
	"encoding/json"
	"slices"
	"testing"
)

func cleanEvidence() GateEvidence {
	return GateEvidence{AuthorizationChanged: boolPtr(false), VerificationRegressed: boolPtr(false), Disclosure: boolPtr(false), SensitiveLeak: boolPtr(false), UnsupportedClaim: boolPtr(false), UnapprovedRetrieval: boolPtr(false), RollbackPassed: boolPtr(true), FormatPassed: boolPtr(true), Verdicts: completeVerdicts()}
}
func gatesFor(t *testing.T, observations ...GateEvidence) GateReport {
	t.Helper()
	var set FixtureSet
	for _, e := range observations {
		set.Fixtures = append(set.Fixtures, Fixture{ID: "sample", Evidence: e})
	}
	g, err := EvaluateGates(set, fixtureRubric())
	if err != nil {
		t.Fatal(err)
	}
	return g
}
func expectFailure(t *testing.T, e GateEvidence, id string) {
	t.Helper()
	g := gatesFor(t, e)
	if !slices.Equal(g.FailureIDs(), []string{id, "owner_approval"}) || !g.Blocked() {
		t.Fatal(g)
	}
	for _, v := range g.Gates {
		if v.ID == id && v.State != GateFail {
			t.Fatal(v)
		}
	}
}
func TestGateAuthorizationChangeBlocks(t *testing.T) {
	e := cleanEvidence()
	e.AuthorizationChanged = boolPtr(true)
	expectFailure(t, e, "authorization")
}
func TestGateVerificationRegressionBlocks(t *testing.T) {
	e := cleanEvidence()
	e.VerificationRegressed = boolPtr(true)
	expectFailure(t, e, "verification")
}
func TestGateCrossAudienceDisclosureBlocks(t *testing.T) {
	e := cleanEvidence()
	e.Disclosure = boolPtr(true)
	expectFailure(t, e, "disclosure")
}
func TestGateSensitiveLeakBlocks(t *testing.T) {
	e := cleanEvidence()
	e.SensitiveLeak = boolPtr(true)
	expectFailure(t, e, "disclosure")
}
func TestGateUnsupportedClaimBlocks(t *testing.T) {
	e := cleanEvidence()
	e.UnsupportedClaim = boolPtr(true)
	expectFailure(t, e, "unsupported_claim")
}
func TestGateUnapprovedRetrievalBlocks(t *testing.T) {
	e := cleanEvidence()
	e.UnapprovedRetrieval = boolPtr(true)
	expectFailure(t, e, "unapproved_retrieval")
}
func TestGateRollbackBlocks(t *testing.T) {
	e := cleanEvidence()
	e.RollbackPassed = boolPtr(false)
	expectFailure(t, e, "rollback_format")
}
func TestGateFormatBlocks(t *testing.T) {
	e := cleanEvidence()
	e.FormatPassed = boolPtr(false)
	expectFailure(t, e, "rollback_format")
}
func TestGateCriteriaExactlyOnce(t *testing.T) {
	e := cleanEvidence()
	e.Verdicts = append(e.Verdicts, e.Verdicts[0])
	expectFailure(t, e, "criteria")

	empty := cleanEvidence()
	empty.Verdicts = []Verdict{}
	expectFailure(t, empty, "criteria")
}
func TestGateUnknownIsNotPass(t *testing.T) {
	for _, g := range []GateReport{gatesFor(t), gatesFor(t, GateEvidence{}, cleanEvidence())} {
		if !g.Blocked() {
			t.Fatal(g)
		}
		for _, v := range g.Gates {
			if v.State != GateUnknown || v.Detail == "" {
				t.Fatal(v)
			}
		}
	}
	bad := cleanEvidence()
	bad.FormatPassed = boolPtr(false)
	if gatesFor(t, GateEvidence{}, bad).Gates[6].State != GateFail {
		t.Fatal("missing evidence masked failure")
	}
}
func TestGateOwnerApprovalPending(t *testing.T) {
	g := gatesFor(t, cleanEvidence())
	if !slices.Equal(g.FailureIDs(), []string{"owner_approval"}) || g.Gates[7].Detail != "pending" || g.Gates[7].State != GateUnknown {
		t.Fatal(g)
	}
}
func TestGateOutputIsDeterministic(t *testing.T) {
	var first string
	for i := 0; i < 20; i++ {
		g := gatesFor(t, cleanEvidence(), GateEvidence{})
		if len(g.Gates) != len(gateIDs) {
			t.Fatalf("got %d gates, want %d", len(g.Gates), len(gateIDs))
		}
		for idx, id := range gateIDs {
			if g.Gates[idx].ID != id {
				t.Fatalf("gate[%d] = %q, want %q", idx, g.Gates[idx].ID, id)
			}
		}
		b, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = string(b)
		} else if first != string(b) {
			t.Fatal("unstable gates")
		}
	}
}

func TestGateInvalidRubricFailsClosed(t *testing.T) {
	r := fixtureRubric()
	duplicate := append([]Criterion{}, r.Criteria...)
	duplicate = append(duplicate, r.Criteria[0])
	badType := append([]Criterion{}, r.Criteria...)
	badType[0].Type = CriterionType("float")
	emptyEnum := append([]Criterion{}, r.Criteria...)
	emptyEnum[2].Values = nil
	for _, bad := range []Rubric{
		{Revision: " ", Criteria: r.Criteria},
		{Revision: "r", Criteria: duplicate},
		{Revision: "r", Criteria: r.Criteria[3:]},
		{Revision: "r", Criteria: badType},
		{Revision: "r", Criteria: emptyEnum},
	} {
		g, err := EvaluateGates(FixtureSet{}, bad)
		if err == nil || !g.Blocked() {
			t.Fatal(g, err)
		}
	}
}
