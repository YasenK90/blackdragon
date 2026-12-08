package review

import (
	"context"
	"testing"
)

// A reviewer is optional at first: the skeleton must refuse a nil reviewer and
// must never let an unimplemented reviewer imply acceptance. These tests pin the
// contract the Phase-1 gate chain (verify.Chain) depends on.

func TestNilReviewerIsRejected(t *testing.T) {
	var r Reviewer
	_, _, err := Review(context.Background(), r, ReviewInput{FindingID: 1})
	if err == nil {
		t.Fatal("a nil reviewer must return an error, not a verdict")
	}
}

func TestNoOpReviewerNeverAccepts(t *testing.T) {
	r := NoOp{}
	v, reason, err := Review(context.Background(), r, ReviewInput{FindingID: 1, Severity: "critical"})
	if err != nil {
		t.Fatalf("no-op reviewer: %v", err)
	}
	if v == Accept {
		t.Fatalf("no-op reviewer returned Accept; it must not imply acceptance (got %v)", v)
	}
	if reason == "" {
		t.Fatal("no-op reviewer returned an empty reason")
	}
}
