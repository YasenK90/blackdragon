package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"testing"
)

type releaseMigrationSpec struct {
	version   int
	name      string
	tables    []string
	columns   [][2]string
	functions []string
	triggers  []string
}

// releaseNewMigrations are the migrations added on top of the committed
// baseline schema (0042). Phase 11 exercises each one's Down statements and
// replay through the real migration runner.
var releaseNewMigrations = []releaseMigrationSpec{
	{
		version: 43, name: "0043_reporting_evaluation_evidence.sql",
		columns:   [][2]string{{"reporting_evaluations", "gate_evidence"}},
		functions: []string{"reporting_evaluations_gate_evidence_immutable()"},
		triggers:  []string{"trg_reporting_evaluations_gate_evidence_immutable"},
	},
	{
		version: 44, name: "0044_reporting_proposals.sql",
		tables: []string{"reporting_proposals", "reporting_proposal_decisions", "reporting_proposal_current"},
		functions: []string{
			"reporting_proposals_reject_content_change()",
			"reporting_proposal_decisions_append_only()",
			"reporting_proposal_current_guard()",
		},
		triggers: []string{
			"trg_reporting_proposals_immutable",
			"trg_reporting_proposal_decisions_append_only",
			"trg_reporting_proposal_current_guard",
		},
	},
	{
		version: 45, name: "0045_reporting_owners.sql",
		tables: []string{"reporting_owners"},
	},
	{
		version: 46, name: "0046_reporting_usage.sql",
		tables:    []string{"reporting_usage"},
		functions: []string{"reporting_usage_append_only()"},
		triggers:  []string{"trg_reporting_usage_append_only"},
	},
	{
		version: 47, name: "0047_reporting_evaluation_runs.sql",
		tables: []string{"reporting_evaluation_runs"},
		columns: [][2]string{
			{"reporting_evaluation_comparisons", "evaluation_input_id"},
			{"reporting_evaluation_comparisons", "baseline_output_digest"},
			{"reporting_evaluation_comparisons", "candidate_output_digest"},
		},
	},
	{
		version: 48, name: "0048_reporting_asset_bundles.sql",
		tables: []string{
			"reporting_asset_bundles", "reporting_asset_files", "reporting_proposal_bundles",
			"reporting_restore_state", "reporting_baseline_restore_decisions", "reporting_integrity_events",
		},
		functions: []string{
			"reporting_asset_bundles_immutable()", "reporting_asset_files_immutable()",
			"reporting_baseline_restore_decisions_append_only()", "reporting_integrity_events_append_only()",
		},
		triggers: []string{
			"trg_reporting_asset_bundles_immutable", "trg_reporting_asset_files_immutable",
			"trg_reporting_baseline_restore_decisions_append_only", "trg_reporting_integrity_events_append_only",
		},
	},
	{
		version: 49, name: "0049_reporting_generation_metrics.sql",
		tables: []string{"reporting_generation_manifests", "reporting_generation_metrics"},
		functions: []string{
			"reporting_generation_manifests_immutable()", "reporting_generation_metrics_append_only()",
		},
		triggers: []string{
			"trg_reporting_generation_manifests_immutable", "trg_reporting_generation_metrics_append_only",
		},
	},
}

func releaseMigrationDownStatements(t *testing.T, name string) []string {
	t.Helper()
	content, err := fs.ReadFile(migrationsFS(), name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var out []string
	inDown := false
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "-- Down" {
			inDown = true
			continue
		}
		if !inDown {
			continue
		}
		if strings.HasPrefix(trimmed, "-- DROP") || strings.HasPrefix(trimmed, "-- ALTER") {
			out = append(out, strings.TrimSpace(strings.TrimPrefix(trimmed, "-- ")))
		}
	}
	if len(out) == 0 {
		t.Fatalf("migration %s has no executable commented Down statements", name)
	}
	return out
}

func assertReleaseMigrationRecorded(t *testing.T, d *DB, spec releaseMigrationSpec, want bool) {
	t.Helper()
	var count int
	if err := d.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=$1 AND name=$2`,
		spec.version, spec.name).Scan(&count); err != nil {
		t.Fatalf("schema_migrations %d: %v", spec.version, err)
	}
	if want {
		if count != 1 {
			t.Fatalf("schema_migrations row %d (%s) = %d, want 1", spec.version, spec.name, count)
		}
		content, err := fs.ReadFile(migrationsFS(), spec.name)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		var checksum string
		if err := d.QueryRow(`SELECT checksum FROM schema_migrations WHERE version=$1`, spec.version).Scan(&checksum); err != nil {
			t.Fatal(err)
		}
		if checksum != hex.EncodeToString(sum[:]) {
			t.Fatalf("migration %d checksum = %q, want %s", spec.version, checksum, hex.EncodeToString(sum[:]))
		}
	} else if count != 0 {
		t.Fatalf("schema_migrations row %d = %d, want absent", spec.version, count)
	}
}

func assertReleaseMigrationObjects(t *testing.T, d *DB, spec releaseMigrationSpec, want bool) {
	t.Helper()
	for _, table := range spec.tables {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			t.Fatalf("look up table %s: %v", table, err)
		}
		if exists != want {
			t.Fatalf("migration %d table %s exists=%v, want %v", spec.version, table, exists, want)
		}
	}
	for _, col := range spec.columns {
		var exists bool
		if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name=$1 AND column_name=$2)`,
			col[0], col[1]).Scan(&exists); err != nil {
			t.Fatalf("look up column %s.%s: %v", col[0], col[1], err)
		}
		if exists != want {
			t.Fatalf("migration %d column %s.%s exists=%v, want %v", spec.version, col[0], col[1], exists, want)
		}
	}
	for _, fn := range spec.functions {
		var exists bool
		if err := d.QueryRow(`SELECT to_regprocedure($1) IS NOT NULL`, fn).Scan(&exists); err != nil {
			t.Fatalf("look up function %s: %v", fn, err)
		}
		if exists != want {
			t.Fatalf("migration %d function %s exists=%v, want %v", spec.version, fn, exists, want)
		}
	}
	for _, trigger := range spec.triggers {
		var exists bool
		if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname=$1 AND NOT tgisinternal)`, trigger).Scan(&exists); err != nil {
			t.Fatalf("look up trigger %s: %v", trigger, err)
		}
		if exists != want {
			t.Fatalf("migration %d trigger %s exists=%v, want %v", spec.version, trigger, exists, want)
		}
	}
}

func allReleaseMigrationObjects(t *testing.T, d *DB, want bool) {
	t.Helper()
	for _, spec := range releaseNewMigrations {
		assertReleaseMigrationObjects(t, d, spec, want)
	}
}

// TestReportingReleaseFreshAndUpgradeMigrations proves a fresh installation for
// the full embedded chain plus the upgrade path from the committed schema
// (0042) through every new migration, preserving pre-existing rows.
func TestReportingReleaseFreshAndUpgradeMigrations(t *testing.T) {
	freshDSN := scratchDSN(t, "reporting_release_fresh")
	fresh, err := Open(freshDSN)
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	allReleaseMigrationObjects(t, fresh, true)
	for _, spec := range releaseNewMigrations {
		assertReleaseMigrationRecorded(t, fresh, spec, true)
	}
	if err := fresh.Close(); err != nil {
		t.Fatalf("close fresh db: %v", err)
	}

	upgradeDSN := scratchDSN(t, "reporting_release_upgrade")
	before, err := openWithMigrations(upgradeDSN, reportingMigrationsThrough(t, "0042_reporting_evaluations.sql"))
	if err != nil {
		t.Fatalf("open schema 0042: %v", err)
	}
	allReleaseMigrationObjects(t, before, false)
	for _, spec := range releaseNewMigrations {
		assertReleaseMigrationRecorded(t, before, spec, false)
	}
	var companyID int64
	if err := before.QueryRow(`INSERT INTO companies(name, nkey)
		VALUES ('release-upgrade-company', 'release-upgrade-company') RETURNING id`).Scan(&companyID); err != nil {
		t.Fatalf("seed schema-0042 company: %v", err)
	}
	evalID, err := before.SaveEvaluation(context.Background(), EvaluationRecord{
		CompanyID:        companyID,
		ContentDigest:    evaluationTestDigest("release-upgrade-content"),
		RubricRevision:   "rubric@sha256:" + evaluationTestDigest("release-upgrade-rubric"),
		SubjectIdentity:  "author:upgrade",
		ReviewerIdentity: "reviewer:upgrade",
		Calibration:      EvaluationCalibrationPassed,
		Status:           EvaluationStatusScored,
	})
	if err != nil {
		t.Fatalf("seed schema-0042 evaluation: %v", err)
	}
	if err := before.Close(); err != nil {
		t.Fatalf("close schema 0042 db: %v", err)
	}

	upgraded, err := Open(upgradeDSN)
	if err != nil {
		t.Fatalf("upgrade to latest schema: %v", err)
	}
	defer upgraded.Close()
	allReleaseMigrationObjects(t, upgraded, true)
	for _, spec := range releaseNewMigrations {
		assertReleaseMigrationRecorded(t, upgraded, spec, true)
	}
	var companies, evaluations int
	if err := upgraded.QueryRow(`SELECT count(*) FROM companies WHERE id=$1`, companyID).Scan(&companies); err != nil || companies != 1 {
		t.Fatalf("company preserved across upgrade = %d, %v", companies, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM reporting_evaluations WHERE id=$1 AND company_id=$2`, evalID, companyID).Scan(&evaluations); err != nil || evaluations != 1 {
		t.Fatalf("evaluation preserved across upgrade = %d, %v", evaluations, err)
	}
}

// releaseCloneDatabase creates a scratch database from a migrated schema-0042
// template so rollback/replay subtests only run the new migrations (0043+).
func releaseCloneDatabase(t *testing.T, templateDSN, suffix string) string {
	t.Helper()
	targetDSN := scratchDSN(t, suffix)
	srcURL, err := url.Parse(templateDSN)
	if err != nil {
		t.Fatalf("parse template DSN: %v", err)
	}
	dstURL, err := url.Parse(targetDSN)
	if err != nil {
		t.Fatalf("parse target DSN: %v", err)
	}
	srcName := strings.TrimPrefix(srcURL.Path, "/")
	dstName := strings.TrimPrefix(dstURL.Path, "/")
	adminURL := *srcURL
	adminURL.Path = "/postgres"
	conn, err := sql.Open("pgx", adminURL.String())
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer conn.Close()
	if err := conn.Ping(); err != nil {
		SkipPGUnavailable(t, err)
	}
	if _, err := conn.Exec(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname=$1 AND pid <> pg_backend_pid()`, srcName); err != nil {
		t.Fatalf("terminate template sessions: %v", err)
	}
	if _, err := conn.Exec(`CREATE DATABASE "` + dstName + `" WITH TEMPLATE "` + srcName + `"`); err != nil {
		t.Fatalf("clone template database %s -> %s: %v", srcName, dstName, err)
	}
	return targetDSN
}

// TestReportingReleaseNewMigrationsRollbackAndReplay applies each new migration
// through the runner, executes its commented Down statements, asserts the
// objects are gone, then deletes the migration row and reopens the runner to
// prove replay records the same checksum and restores the objects.
func TestReportingReleaseNewMigrationsRollbackAndReplay(t *testing.T) {
	templateDSN := scratchDSN(t, "reporting_release_base_0042")
	template, err := openWithMigrations(templateDSN, reportingMigrationsThrough(t, "0042_reporting_evaluations.sql"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	if err := template.Close(); err != nil {
		t.Fatalf("close schema-0042 template: %v", err)
	}
	for _, spec := range releaseNewMigrations {
		t.Run(fmt.Sprintf("%04d", spec.version), func(t *testing.T) {
			dsn := releaseCloneDatabase(t, templateDSN, fmt.Sprintf("reporting_release_%04d", spec.version))
			d, err := openWithMigrations(dsn, reportingMigrationsThrough(t, spec.name))
			if err != nil {
				SkipPGUnavailable(t, err)
			}
			assertReleaseMigrationObjects(t, d, spec, true)
			assertReleaseMigrationRecorded(t, d, spec, true)

			down := releaseMigrationDownStatements(t, spec.name)
			for _, stmt := range down {
				if _, err := d.Exec(stmt); err != nil {
					t.Fatalf("down %q: %v", stmt, err)
				}
			}
			assertReleaseMigrationObjects(t, d, spec, false)

			if _, err := d.Exec(`DELETE FROM schema_migrations WHERE version=$1`, spec.version); err != nil {
				t.Fatalf("delete schema_migrations row %d: %v", spec.version, err)
			}
			assertReleaseMigrationRecorded(t, d, spec, false)
			if err := d.Close(); err != nil {
				t.Fatalf("close after rollback: %v", err)
			}

			replayed, err := openWithMigrations(dsn, reportingMigrationsThrough(t, spec.name))
			if err != nil {
				t.Fatalf("replay %s: %v", spec.name, err)
			}
			assertReleaseMigrationObjects(t, replayed, spec, true)
			assertReleaseMigrationRecorded(t, replayed, spec, true)
			if err := replayed.Close(); err != nil {
				t.Fatalf("close after replay: %v", err)
			}
		})
	}
}
