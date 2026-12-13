package db

import "testing"

// SetProxyHealth records ok + egress IP and is read back by GetProxyPoolEntry.
func TestSetProxyHealthRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	e, err := d.CreateProxyPoolEntry("health-test", "http://127.0.0.1:1", true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteProxyPoolEntry(e.ID) }()

	if err := d.SetProxyHealth(e.ID, true, "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetProxyPoolEntry(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastCheckOK == nil || !*got.LastCheckOK {
		t.Fatalf("last_check_ok = %v, want true", got.LastCheckOK)
	}
	if got.EgressIP == nil || *got.EgressIP != "203.0.113.7" {
		t.Fatalf("egress_ip = %v", got.EgressIP)
	}
	if got.LastCheckAt == nil {
		t.Fatal("last_check_at not set")
	}

	// A failed check clears the egress IP but still records the attempt.
	if err := d.SetProxyHealth(e.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	got, _ = d.GetProxyPoolEntry(e.ID)
	if got.LastCheckOK == nil || *got.LastCheckOK {
		t.Fatalf("last_check_ok = %v, want false", got.LastCheckOK)
	}
	if got.EgressIP != nil {
		t.Fatalf("egress_ip = %v, want nil after a failed check", got.EgressIP)
	}
}
