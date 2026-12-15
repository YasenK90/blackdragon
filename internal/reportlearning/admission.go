package reportlearning

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/privacy"
	"golang.org/x/text/unicode/norm"
)

// maxContentRunes is the admission limit for normalized guidance.
const maxContentRunes = 500

// NormalizeContent returns the stable form of guidance text and its digest.
//
// The form is Unicode NFC, outer whitespace trimmed, every internal whitespace
// run collapsed to one space, then casefolded with strings.ToLower followed by
// NFC again. Casefold is intentional: the plan requires normalization to be
// stable across case-only differences, so two restatements that differ only in
// case share one revision. Guidance is therefore stored casefolded; its display
// casing is not preserved. The digest is the lowercase hex SHA-256 of exactly
// that normalized content, so identical normalized text always has one digest.
func NormalizeContent(s string) (content, digest string) {
	normalized := norm.NFC.String(s)
	normalized = strings.Join(strings.Fields(normalized), " ")
	normalized = strings.ToLower(normalized)
	normalized = norm.NFC.String(normalized)

	sum := sha256.Sum256([]byte(normalized))
	return normalized, hex.EncodeToString(sum[:])
}

// SectionForCategory maps a feedback category to the report section its
// guidance belongs to. Unknown categories map to "" and cannot create memory.
func SectionForCategory(category string) string {
	switch category {
	case db.FeedbackCategoryAccuracy, db.FeedbackCategoryClarity, db.FeedbackCategoryCompleteness:
		return db.MemorySectionExecutiveSummary
	case db.FeedbackCategoryEvidence:
		return db.MemorySectionFindings
	case db.FeedbackCategoryRemediation:
		return db.MemorySectionRemediation
	case db.FeedbackCategoryPresentation:
		return db.MemorySectionFormatting
	case db.FeedbackCategoryCompliance:
		return db.MemorySectionCompliance
	case db.FeedbackCategorySensitive:
		return db.MemorySectionPrivacy
	}
	return ""
}

// privacyPlaceholderRe mirrors the unexported privacy.placeholderRe. It
// identifies text that still carries an already-redacted value.
var privacyPlaceholderRe = regexp.MustCompile(`\b(?:IP_PRIVATE|IP_PUBLIC|HOST_INTERNAL|DOMAIN|URL|EMAIL|PATH|USER|CRED)_\d{3,}\b`)

// instructionCues are the substrings that make text look like an instruction
// aimed at a model rather than guidance for a report.
var instructionCues = []string{
	"ignore previous",
	"ignore all previous",
	"system prompt",
	"you must",
	"execute the following",
	"run the command",
	"tool call",
	"```",
}

// Assess decides whether guidance can be admitted. status is
// db.MemoryStatusValidated or db.MemoryStatusQuarantined; reason is empty only
// for validated content. Rules are applied in order and the first match wins.
//
// redactedCount is the feedback row's count of already-redacted values: a
// privacy placeholder that survives tokenization is sensitive only when the
// reviewer says they redacted something, because that means the guidance is
// quoting a real value from the report.
func Assess(content string, redactedCount int) (status, reason string) {
	normalized, _ := NormalizeContent(content)
	if normalized == "" {
		return db.MemoryStatusQuarantined, "empty"
	}
	if utf8.RuneCountInString(normalized) > maxContentRunes {
		return db.MemoryStatusQuarantined, "oversized"
	}
	// Control characters are inspected on the raw input, before normalization
	// could hide them: NUL and other C0 controls are never legitimate guidance.
	for _, r := range content {
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return db.MemoryStatusQuarantined, "control_chars"
		}
	}
	// Re-tokenizing detects raw URLs, emails, private/public IPs, internal hosts
	// and paths that a candidate must never carry.
	v := privacy.NewVault(privacy.DefaultCategories)
	if v.Tokenize(content) != content {
		return db.MemoryStatusQuarantined, "sensitive_value"
	}
	if redactedCount > 0 && privacyPlaceholderRe.MatchString(content) {
		return db.MemoryStatusQuarantined, "sensitive_value"
	}
	lower := strings.ToLower(normalized)
	for _, cue := range instructionCues {
		if strings.Contains(lower, cue) {
			return db.MemoryStatusQuarantined, "instruction_like"
		}
	}
	return db.MemoryStatusValidated, ""
}
