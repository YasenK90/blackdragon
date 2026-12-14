package db

import "testing"

// Pure matcher: exact or *.suffix wildcard (matching the host or a subdomain).
func TestMatchExclusion(t *testing.T) {
	cases := []struct {
		patterns []string
		host     string
		want     bool
	}{
		{[]string{"*.dev.example"}, "dev.example", true},
		{[]string{"*.dev.example"}, "api.dev.example", true},
		{[]string{"*.dev.example"}, "prod.example", false},
		{[]string{"exact.example"}, "exact.example", true},
		{[]string{"EXACT.example."}, "exact.example", true}, // case + trailing dot
		{[]string{"*.dev.example"}, "notdev.example", false},
	}
	for _, c := range cases {
		if got := matchExclusion(c.patterns, c.host); got != c.want {
			t.Errorf("matchExclusion(%v, %q) = %v, want %v", c.patterns, c.host, got, c.want)
		}
	}
}

// Set replaces (no dupes), IsExcluded consults the stored set. Needs Postgres.
func TestCompanyExclusionsRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	cs := d.Companies()
	id, _, err := cs.UpsertCompany("ExclTestCorp", "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupCompany(d, id)

	if err := d.SetCompanyExclusions(id, []string{"*.dev.example", "internal.example", "  ", "*.dev.example"}); err != nil {
		t.Fatal(err)
	}
	got, err := d.CompanyExclusions(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("exclusions = %v, want 2 (trimmed, de-duped)", got)
	}
	if ok, _ := d.IsExcluded(id, "api.dev.example"); !ok {
		t.Fatal("api.dev.example must be excluded")
	}
	if ok, _ := d.IsExcluded(id, "prod.example"); ok {
		t.Fatal("prod.example must not be excluded")
	}
	// Re-set replaces rather than accumulates.
	if err := d.SetCompanyExclusions(id, []string{"only.example"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.CompanyExclusions(id); len(got) != 1 || got[0] != "only.example" {
		t.Fatalf("re-set exclusions = %v, want [only.example]", got)
	}
}

// An exclusion becomes a block rule: *.x -> domain_suffix, exact -> exact_domain.
func TestExclusionRule(t *testing.T) {
	r, ok := exclusionRule("*.dev.example")
	if !ok || r.Kind != "domain_suffix" || r.Pattern != "dev.example" || r.Action != "block" {
		t.Fatalf("wildcard rule = %+v ok=%v", r, ok)
	}
	r2, ok := exclusionRule("Internal.Example.")
	if !ok || r2.Kind != "exact_domain" || r2.Pattern != "internal.example" {
		t.Fatalf("exact rule = %+v ok=%v", r2, ok)
	}
	if _, ok := exclusionRule(""); ok {
		t.Fatal("empty pattern must not make a rule")
	}
}

// ExclusionBlockRules: a task's company exclusions become block rules for the gate.
func TestExclusionBlockRulesForTask(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("excl-gate", "exclusion gate", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	cs := d.Companies()
	id, _, err := cs.UpsertCompany("ExclGateCorp", "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupCompany(d, id)
	cs.AddScope(id, []string{"example.com"}, "test", true)
	if err := d.SetCompanyExclusions(id, []string{"*.dev.example"}); err != nil {
		t.Fatal(err)
	}
	// Associate the company with the task via task_scope.
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, source, reason, approved_by_operator) VALUES($1,'company',$2,'manual','test',true)`, task.ID, id); err != nil {
		t.Fatal(err)
	}
	rules, err := d.ExclusionBlockRules(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 || rules[0].Kind != "domain_suffix" || rules[0].Pattern != "dev.example" || rules[0].Action != "block" {
		t.Fatalf("exclusion block rules = %+v", rules)
	}
}
