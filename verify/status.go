package verify

import "strings"

// Status is the deliverable-facing qualification of a finding (Dark-Moon):
// EXPLOITED / CONFIRMED / UNCONFIRMED. A lead is never shown at high severity.
type Status int

const (
	// Unconfirmed: a real lead, observed but impact not yet demonstrated.
	Unconfirmed Status = iota
	// Confirmed: impact demonstrated — exact request/payload + response + data.
	Confirmed
	// Exploited: impact executed end-to-end (data extracted / action done / access gained).
	Exploited
)

func (s Status) String() string {
	switch s {
	case Exploited:
		return "EXPLOITED"
	case Confirmed:
		return "CONFIRMED"
	default:
		return "UNCONFIRMED"
	}
}

// Qualify computes the status of a finding from its evidence, and — when the
// result is Unconfirmed — caps its Severity at "low". It mutates f.Severity in
// that case so the capped value is what the deliverable shows.
//
// Decision rules:
//   - Exploited: demonstrated impact (impact artifact) AND in-band readback.
//   - Confirmed: demonstrated effect (readback present) but not full impact.
//   - Unconfirmed: anything less; and a capability goal proven below high is a
//     lead regardless of its evidence, so it is capped too.
func Qualify(f *Finding) Status {
	sev := strings.ToLower(strings.TrimSpace(f.Severity))

	// A capability goal can only be Confirmed/Exploited at high/critical severity;
	// below that it is necessarily a lead.
	capabilityAtLow := f.Evidence.CapabilityGoal && sev != "high" && sev != "critical"

	var status Status
	switch {
	case capabilityAtLow:
		status = Unconfirmed
	case f.Evidence.ImpactArtifact && f.Evidence.Readback:
		status = Exploited
	case f.Evidence.Readback:
		status = Confirmed
	default:
		status = Unconfirmed
	}

	if status == Unconfirmed && sev != "low" {
		f.Severity = "low"
	}
	return status
}
