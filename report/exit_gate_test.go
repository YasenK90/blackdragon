package report

import (
	"context"
	"errors"
	"testing"
)

// A pre-flight gate that returns an error must block generation before any file
// is written — the deliverable exit gate (Redcat). Both generators honour it.

func TestGenerateDocxHonoursGate(t *testing.T) {
	blocked := errors.New("report blocked: unproven finding")
	_, err := GenerateDocx(context.Background(), nil, &GenInput{}, t.TempDir(), "gated",
		func() error { return blocked })
	if !errors.Is(err, blocked) {
		t.Fatalf("GenerateDocx must return the gate error, got %v", err)
	}
}

func TestGenerateMarkdownFileHonoursGate(t *testing.T) {
	blocked := errors.New("report blocked: provisional verdict")
	_, err := GenerateMarkdownFile(context.Background(), nil, &GenInput{}, t.TempDir(), "gated",
		func() error { return blocked })
	if !errors.Is(err, blocked) {
		t.Fatalf("GenerateMarkdownFile must return the gate error, got %v", err)
	}
}
