package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"model-relay/internal/relay"
)

func TestDeclaredUpgradeTargetContracts(test *testing.T) {
	for _, scenario := range []struct {
		name     string
		contract string
		target   int
		fails    bool
	}{
		{"declared_and_served", `{"storage":{"init_schema":12,"serve_schemas":[12]}}`, 12, false},
		{"served_among_multiple", `{"storage":{"init_schema":12,"serve_schemas":[11,12]}}`, 12, false},
		{"missing_init", `{"storage":{"serve_schemas":[12]}}`, 0, true},
		{"zero_init", `{"storage":{"init_schema":0,"serve_schemas":[0]}}`, 0, true},
		{"negative_init", `{"storage":{"init_schema":-3,"serve_schemas":[-3]}}`, 0, true},
		{"init_not_served", `{"storage":{"init_schema":12,"serve_schemas":[11]}}`, 0, true},
		{"missing_serve", `{"storage":{"init_schema":12}}`, 0, true},
		{"malformed", `{"storage":`, 0, true},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			target, err := declaredUpgradeTarget([]byte(scenario.contract))
			if scenario.fails {
				if err == nil {
					test.Fatalf("expected declarative failure, got target %d", target)
				}
				return
			}
			if err != nil || target != scenario.target {
				test.Fatalf("declared target mismatch: target=%d err=%v expected=%d", target, err, scenario.target)
			}
		})
	}
}

func TestMigrationUpgradeTargetContracts(test *testing.T) {
	root := test.TempDir()
	for _, scenario := range []struct {
		name   string
		target string
		schema int
		args   []string
	}{
		{"schema2_compatibility", "./tests/browser/schema2", 2, nil},
		{"production_cli", "./cmd/model-relay", relay.CurrentSchema, []string{"upgrade"}},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			binary := filepath.Join(root, scenario.name)
			build := exec.Command("go", "build", "-o", binary, scenario.target)
			build.Dir = "../.."
			if err := build.Run(); err != nil {
				test.Fatal("isolated migration binary build failed")
			}
			directory := filepath.Join(test.TempDir(), "data")
			key := filepath.Join(test.TempDir(), "key")
			if _, err := relay.Init(directory, key); err != nil {
				test.Fatal("isolated schema2 initialization failed")
			}
			archive := filepath.Join(test.TempDir(), "before.tar")
			args := append(append([]string{}, scenario.args...), "--data-dir", directory, "--key-file", key, "--output", archive)
			output, err := exec.Command(binary, args...).Output()
			if err != nil {
				test.Fatal("isolated migration command failed")
			}
			var result relay.UpgradeResult
			if json.Unmarshal(output, &result) != nil || result.Schema != scenario.schema || result.FromSchema != 2 {
				test.Fatal("migration target contract mismatch")
			}
			if scenario.schema == relay.CurrentSchema && result.Result != "migrated" || scenario.schema == 2 && result.Result != "already_current" {
				test.Fatal("migration disposition mismatch")
			}
			store, err := relay.Open(directory, key)
			if err != nil {
				test.Fatal("migration result unavailable")
			}
			if store.Schema != scenario.schema {
				store.Close()
				test.Fatal("response schema differs from opened installation")
			}
			if err := store.Close(); err != nil {
				test.Fatal("migration result did not close cleanly")
			}
			if scenario.schema != relay.CurrentSchema {
				return
			}
			// A second formal upgrade on the same already-current installation
			// must report already_current, leave the data directory untouched
			// and take no new backup. This covers the migration journey's
			// idempotency invariant without depending on the legacy fixture.
			digestBefore, err := directoryDigest(directory)
			if err != nil {
				test.Fatal("installation digest unavailable")
			}
			secondArchive := filepath.Join(test.TempDir(), "again.tar")
			repeatArgs := append(append([]string{}, scenario.args...), "--data-dir", directory, "--key-file", key, "--output", secondArchive)
			repeatOutput, err := exec.Command(binary, repeatArgs...).Output()
			if err != nil {
				test.Fatal("repeated migration command failed")
			}
			var repeat relay.UpgradeResult
			if json.Unmarshal(repeatOutput, &repeat) != nil || repeat.Result != "already_current" || repeat.FromSchema != scenario.schema || repeat.Schema != scenario.schema {
				test.Fatal("repeated migration disposition mismatch")
			}
			digestAfter, err := directoryDigest(directory)
			if err != nil {
				test.Fatal("repeated installation digest unavailable")
			}
			if digestBefore != digestAfter {
				test.Fatal("repeated migration rewrote the data directory")
			}
			if _, statErr := os.Stat(secondArchive); !os.IsNotExist(statErr) {
				test.Fatal("repeated migration created a backup")
			}
		})
	}
}
