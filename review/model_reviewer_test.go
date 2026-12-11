package review

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// helper: assistant message from text
func assistantText(s string) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockText, Text: s}}}
}

type fakeProv struct {
	reply string
	err   error
}

func (f fakeProv) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}
func (f fakeProv) Complete(_ context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if f.err != nil {
		return llm.Message{}, "", llm.Usage{}, f.err
	}
	return assistantText(f.reply), "", llm.Usage{}, nil
}

// A model reviewer parses the verdict word from the reply, case-insensitively.
func TestModelReviewerParsesVerdict(t *testing.T) {
	for reply, want := range map[string]Verdict{
		"VERDICT: accept — the evidence is solid": Accept,
		"verdict: downgrade":                      Downgrade,
		"VERDICT: reject\nnot proven":             Reject,
	} {
		r := NewModelReviewer(fakeProv{reply: reply})
		v, _, err := r.Review(context.Background(), ReviewInput{FindingID: 1, Claim: "x"})
		if err != nil || v != want {
			t.Errorf("reply %q -> v=%v err=%v, want %v", reply, v, err, want)
		}
	}
}

// No parseable verdict = a contract violation; fail closed (Reject), not Accept.
func TestModelReviewerFailsClosedOnGarbage(t *testing.T) {
	r := NewModelReviewer(fakeProv{reply: "I am not sure, maybe?"})
	v, _, _ := r.Review(context.Background(), ReviewInput{FindingID: 1, Claim: "x"})
	if v != Reject {
		t.Fatalf("unparseable verdict must fail closed (Reject), got %v", v)
	}
}

// A provider error fails closed (Reject), never Accept.
func TestModelReviewerFailsClosedOnError(t *testing.T) {
	r := NewModelReviewer(fakeProv{err: errors.New("boom")})
	v, reason, _ := r.Review(context.Background(), ReviewInput{FindingID: 1})
	if v != Reject || !strings.Contains(strings.ToLower(reason), "fail") {
		t.Fatalf("provider error must fail closed, got v=%v reason=%q", v, reason)
	}
}

// Composition: LLMReviewer(ModelReviewer(prov)) gives floor + rubric + model call.
// A model "accept" of a finder's weak claim that scores below the floor is Rejected.
func TestComposedModelReviewerFloorWins(t *testing.T) {
	inner := NewModelReviewer(fakeProv{reply: "VERDICT: accept\nlooks fine"})
	r := NewLLMReviewer(inner)
	v, _, _ := r.Review(context.Background(), ReviewInput{FindingID: 1, Severity: "critical", Claim: "x", Score: 30})
	if v != Reject {
		t.Fatalf("sub-floor score must Reject regardless of model accept, got %v", v)
	}
}
