package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func loadProjectChangeRules(test *testing.T) *changeRulesFile {
	test.Helper()
	rules, hash, err := loadChangeRules(filepath.Join("..", ".."))
	if err != nil {
		test.Fatal(err)
	}
	if len(hash) != 64 {
		test.Fatalf("rules hash: %q", hash)
	}
	return rules
}

func selectionGroupIDs(selection changeSelection) []string {
	var ids []string
	for _, group := range selection.Groups {
		ids = append(ids, group.ID)
	}
	return ids
}

func TestChangeRelaySmokeOnce(t *testing.T) {
	rules := loadProjectChangeRules(t)
	quick := changedFile{Path: "Makefile", Status: "M"}
	full := changedFile{Path: "internal/relay/server.go", Status: "M"}
	plan := func(files ...changedFile) string {
		t.Helper()
		groups := selectChangeGroups(rules, files).Groups
		var commands []string
		for _, g := range groups {
			for _, cmd := range g.Commands {
				if cmd[0] == "make" {
					m := exec.Command("make", append([]string{"-n"}, cmd[1:]...)...)
					m.Dir = "../.."
					out, err := m.CombinedOutput()
					if err != nil {
						t.Fatalf("expand %v: %v: %s", cmd, err, out)
					}
					commands = append(commands, string(out))
				} else {
					commands = append(commands, strings.Join(cmd, " "))
				}
			}
		}
		return strings.Join(commands, "\n")
	}
	both := plan(quick, full)
	if strings.Count(both, "./internal/relay") != 1 || !strings.Contains(both, "-race -count=1 -v -timeout=0 ./internal/relay -parallel=4 -run=.") {
		t.Fatalf("expected one uncapped package run, without a second smoke run: %s", both)
	}
	onlyQuick := plan(quick)
	if !strings.Contains(onlyQuick, "./internal/relay -run ") {
		t.Fatal("standalone quick check lost the smoke cases")
	}
	for _, line := range []string{"go vet ./...", "go test -race -count=1 ./tests/verify", "go run ./tests/browser -quick", "node --test tests/browser/"} {
		if strings.Count(both, line) != 1 || strings.Count(onlyQuick, line) != 1 {
			t.Errorf("expected one %q in each plan", line)
		}
	}
	other := rules.Groups[fullQuickGroupID]
	other.Commands = [][]string{{"go", "test", "./custom/check"}}
	custom := loadProjectChangeRules(t)
	custom.Groups[fullQuickGroupID] = other
	selected := selectChangeGroups(custom, []changedFile{quick, full})
	if len(selected.Groups) != 2 || !reflect.DeepEqual(selected.Groups[0].Commands, other.Commands) {
		t.Fatal("changed custom check")
	}
	relay := rules.Groups[relayGroupID]
	relay.Commands = [][]string{{"go", "test", "-run", "TestOne", "./internal/relay"}}
	rules.Groups[relayGroupID] = relay
	if narrowed := plan(quick, full); !strings.Contains(narrowed, "./internal/relay -run ") || !strings.Contains(narrowed, "-run TestOne") {
		t.Fatal("filtered command cannot cover the smoke tests")
	}
}

func TestChangeSelectionFixtures(test *testing.T) {
	rules := loadProjectChangeRules(test)
	for _, fixture := range []struct {
		name           string
		files          []changedFile
		status         string
		groups         []string
		testGroupCount int
	}{
		{"react_css_only", []changedFile{{Path: "web/src/styles/app.css", Status: "M"}}, "ok", []string{"core", "browser-console-one-width"}, 1},
		{"react_feature", []changedFile{{Path: "web/src/features/models.tsx", Status: "M"}}, "ok", []string{"core", "node-lint", "node-react-components", "browser-console-one-width"}, 3},
		{"react_shared", []changedFile{{Path: "web/src/shared/ui.tsx", Status: "M"}}, "ok", []string{"core", "node-react-components", "browser-console-quick"}, 2},
		{"react_shared_covers_style", []changedFile{
			{Path: "web/src/styles/app.css", Status: "M"},
			{Path: "web/src/shared/ui.tsx", Status: "M"},
		}, "ok", []string{"core", "node-react-components", "browser-console-quick"}, 2},
		{"react_docs", []changedFile{{Path: "tests/README.md", Status: "A"}}, "ok", []string{"core"}, 0},
		{"relay_backup", []changedFile{{Path: "internal/relay/backup.go", Status: "M"}}, "ok", []string{"core", "go-relay-backup"}, 1},
		{"relay_import_tests", []changedFile{{Path: "internal/relay/model_import_test.go", Status: "M"}}, "ok", []string{"core", "go-relay-model-import"}, 1},
		{"browser_tool_unit_only", []changedFile{{Path: "tests/browser/focus_test.go", Status: "M"}}, "ok", []string{"core", "go-tests-browser"}, 1},
		{"browser_tool_and_driver", []changedFile{{Path: "tests/browser/focus_test.go", Status: "M"}, {Path: "tests/browser/console.go", Status: "M"}}, "ok", []string{"core", "go-tests-browser", "browser-console-quick"}, 2},
		{"realprovider_harness", []changedFile{{Path: "tests/realprovider/realprovider_test.go", Status: "M"}}, "ok", []string{"core", "go-tests-realprovider"}, 1},
		{"relay_reports", []changedFile{
			{Path: "internal/relay/console_reports.go", Status: "M"},
			{Path: "internal/relay/console_request_id_query_test.go", Status: "A"},
		}, "ok", []string{"core", "go-relay-reports", "browser-console-quick"}, 2},
		{"relay_unclassified_source", []changedFile{{Path: "internal/relay/new_module.go", Status: "A"}}, "ok", []string{"core", "browser-console-quick", "go-relay"}, 2},
		{"relay_shared_covers_module", []changedFile{
			{Path: "internal/relay/console_collection.go", Status: "M"},
			{Path: "internal/relay/console_reports.go", Status: "M"},
			{Path: "internal/relay/model_import_test.go", Status: "M"},
		}, "ok", []string{"core", "browser-console-quick", "go-relay"}, 2},
		{"relay_go_shared", []changedFile{{Path: "internal/relay/server.go", Status: "M"}}, "ok", []string{"core", "browser-console-quick", "go-relay"}, 2},
		{"relay_go_shared_glob", []changedFile{{Path: "internal/relay/console_api.go", Status: "M"}}, "ok", []string{"core", "browser-console-quick", "go-relay"}, 2},
		{"relay_go_test_stays_local", []changedFile{{Path: "internal/relay/console_test.go", Status: "M"}}, "ok", []string{"core", "go-relay"}, 1},
		{"docs_only", []changedFile{{Path: "docs/roadmap.md", Status: "M"}}, "ok", []string{"core"}, 0},
		{"cli_entry", []changedFile{{Path: "cmd/model-relay/main.go", Status: "M"}}, "ok", []string{"core", "go-cli", "go-relay-smoke"}, 2},
		{"cli_test", []changedFile{{Path: "cmd/model-relay/args_test.go", Status: "A"}}, "ok", []string{"core", "go-cli"}, 1},
		{"cli_and_shared_relay", []changedFile{{Path: "cmd/model-relay/main.go", Status: "M"}, {Path: "internal/relay/server.go", Status: "M"}}, "ok", []string{"core", "go-cli", "browser-console-quick", "go-relay"}, 3},
		{"cli_and_shared_ui", []changedFile{{Path: "cmd/model-relay/main.go", Status: "M"}, {Path: "web/src/shared/helpers.ts", Status: "M"}}, "ok", []string{"core", "go-cli", "go-relay-smoke", "node-react-components", "browser-console-quick"}, 4},
		{"cli_and_unknown", []changedFile{{Path: "cmd/model-relay/main.go", Status: "M"}, {Path: "unmapped.dat", Status: "M"}}, "widened", []string{"full-quick", "go-cli"}, 2},
		{"other_command", []changedFile{{Path: "cmd/other/main.go", Status: "A"}}, "ok", []string{"full-quick"}, 1},
		{"toolchain_widens", []changedFile{{Path: "Makefile", Status: "M"}}, "ok", []string{"full-quick"}, 1},
		{"unknown_path_widens", []changedFile{{Path: "third_party/new.bin", Status: "A"}}, "widened", []string{"full-quick"}, 1},
		{"fallback_preserves_relay_package", []changedFile{
			{Path: "internal/relay/embeddings_test.go", Status: "M"},
			{Path: "third_party/new.bin", Status: "A"},
		}, "widened", []string{"full-quick", "go-relay"}, 2},
		{"fallback_preserves_browser_go_tests", []changedFile{
			{Path: "tests/browser/main_test.go", Status: "M"},
			{Path: "web/src/features/models.tsx", Status: "M"},
			{Path: "third_party/new.bin", Status: "A"},
		}, "widened", []string{"full-quick", "go-tests-browser"}, 2},
		{"fallback_builds_console_before_retained_go_groups", []changedFile{
			{Path: "internal/relay/console_api.go", Status: "M"},
			{Path: "tests/browser/console.go", Status: "M"},
			{Path: "third_party/new.bin", Status: "A"},
		}, "widened", []string{"full-quick", "go-tests-browser", "go-relay"}, 3},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			selection := selectChangeGroups(rules, fixture.files)
			if selection.Status != fixture.status {
				test.Fatalf("status=%s reason=%q", selection.Status, selection.BlockReason)
			}
			if ids := selectionGroupIDs(selection); !reflect.DeepEqual(ids, fixture.groups) {
				test.Fatalf("groups=%v", ids)
			}
			if selection.TestGroupCount != fixture.testGroupCount {
				test.Fatalf("test_group_count=%d", selection.TestGroupCount)
			}
			for _, group := range selection.Groups {
				if len(group.Commands) == 0 || group.Reason == "" {
					test.Fatalf("group missing auditable fields: %+v", group)
				}
				if group.Uncapped && group.BudgetMilliseconds != 0 {
					test.Fatalf("uncapped group kept a budget: %+v", group)
				}
				if !group.Uncapped && group.BudgetMilliseconds <= 0 {
					test.Fatalf("group missing auditable fields: %+v", group)
				}
			}
			if fixture.name == "unknown_path_widens" {
				if !reflect.DeepEqual(selection.OutsideRules, []string{"third_party/new.bin"}) {
					test.Fatalf("outside rules=%v", selection.OutsideRules)
				}
				if len(selection.Widenings) == 0 || !strings.Contains(selection.Widenings[0].Reason, "third_party/new.bin") {
					test.Fatalf("widening reason lost the path: %+v", selection.Widenings)
				}
			}
		})
	}
}

// TestProjectRulesKeepRelayUncappedWithProgress pins the maintenance decision
// behind the two reproduced go-relay cancellations (host receipts
// 20261201T214243Z and 20261201T221005Z: cancelled=true at the 600s boundary
// with no assertion failure, while the same command completes green in
// 504-521s under normal load). The relay race package runs uncapped with -v
// per-test progress instead of a fixed duration cut; uncapped execution stays
// auditable and explicitly cancellable.
func TestProjectRulesKeepRelayUncappedWithProgress(test *testing.T) {
	rules := loadProjectChangeRules(test)
	group, ok := rules.Groups["go-relay"]
	if !ok {
		test.Fatal("go-relay group missing")
	}
	if !group.Uncapped || group.BudgetMilliseconds != 0 {
		test.Fatalf("go-relay lost the uncapped contract: %+v", group)
	}
	expected := [][]string{{"go", "test", "-race", "-count=1", "-v", "-timeout=0", "./internal/relay", "-parallel=4"}}
	if !reflect.DeepEqual(group.Commands, expected) {
		test.Fatalf("go-relay commands: %v", group.Commands)
	}
	if err := validateChangeRules(rules); err != nil {
		test.Fatal(err)
	}
}

func TestUncappedRelaySelectionCarriesThrough(test *testing.T) {
	rules := loadProjectChangeRules(test)
	selection := selectChangeGroups(rules, []changedFile{{Path: "internal/relay/configuration.go", Status: "M"}})
	if ids := selectionGroupIDs(selection); !reflect.DeepEqual(ids, []string{"core", "go-relay"}) {
		test.Fatalf("groups=%v", ids)
	}
	group := selection.Groups[1]
	if !group.Uncapped || group.BudgetMilliseconds != 0 || group.Reason == "" {
		test.Fatalf("selected go-relay lost the uncapped contract: %+v", group)
	}
}

func TestChangeRulesUncappedValidation(test *testing.T) {
	base := func() *changeRulesFile {
		return &changeRulesFile{
			Version:  1,
			Groups:   map[string]changeGroup{"core": {Commands: [][]string{{"make", "vet"}}, BudgetMilliseconds: 1}, "relay": {Commands: [][]string{{"go", "test"}}, Uncapped: true}},
			Rules:    []changeRule{{ID: "docs", Match: []string{"docs/**"}, Groups: []string{"relay"}}},
			Fallback: changeFallback{Groups: []string{"core"}, Reason: "widen"},
		}
	}
	if err := validateChangeRules(base()); err != nil {
		test.Fatal(err)
	}
	invalid := map[string]func(*changeRulesFile){
		"uncapped_with_budget": func(rules *changeRulesFile) {
			group := rules.Groups["relay"]
			group.BudgetMilliseconds = 600000
			rules.Groups["relay"] = group
		},
		"missing_budget_without_uncapped": func(rules *changeRulesFile) {
			group := rules.Groups["core"]
			group.BudgetMilliseconds = 0
			rules.Groups["core"] = group
		},
		"negative_budget_without_uncapped": func(rules *changeRulesFile) {
			group := rules.Groups["core"]
			group.BudgetMilliseconds = -1
			rules.Groups["core"] = group
		},
	}
	for name, mutate := range invalid {
		rules := base()
		mutate(rules)
		if err := validateChangeRules(rules); err == nil {
			test.Fatalf("%s accepted", name)
		}
	}
}

// changeFlowFixture builds a minimal real git repo whose selection runs one
// uncapped group and one capped group, with fake go/node/npm prerequisites so
// the change flow executes end to end without a real toolchain while every
// stage still runs for real in the standard isolated candidate.
func changeFlowFixture(test *testing.T, uncappedScript string) string {
	test.Helper()
	root := test.TempDir()
	tools := filepath.Join(root, "tools")
	if err := os.Mkdir(tools, 0700); err != nil {
		test.Fatal(err)
	}
	for name, script := range map[string]string{
		"go":   "#!/bin/sh\ncase \"$1\" in version) echo go-fixture;; run) echo '{\"head\":\"fixture\",\"working_tree_sha256\":\"fixture\"}';; *) exit 19;; esac\n",
		"node": "#!/bin/sh\nif [ \"$1\" = --version ]; then echo node-fixture; else exit 19; fi\n",
		"npm":  "#!/bin/sh\necho npm-fixture\n",
	} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0700); err != nil {
			test.Fatal(err)
		}
	}
	test.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "tests"), 0700); err != nil {
		test.Fatal(err)
	}
	changeTestGit(test, repo, "init", "-q", ".")
	changeTestGit(test, repo, "config", "user.email", "change-fixture@example.invalid")
	changeTestGit(test, repo, "config", "user.name", "change-fixture")
	rules := `{"version":1,"groups":{` +
		`"core":{"commands":[["/usr/bin/true"]],"budget_ms":60000},` +
		`"go-a-long":{"commands":[["/bin/sh","-c","` + uncappedScript + `"]],"uncapped":true,"budget_ms":0},` +
		`"go-b-after":{"commands":[["/bin/sh","-c","echo after-capped-marker"]],"budget_ms":60000}},` +
		`"rules":[{"id":"fixture-input","match":["input.txt"],"groups":["go-a-long","go-b-after"]}],` +
		`"fallback":{"groups":["go-b-after"],"reason":"widen"}}`
	if err := os.WriteFile(filepath.Join(repo, "tests", "change-rules.json"), []byte(rules), 0600); err != nil {
		test.Fatal(err)
	}
	for name, content := range map[string]string{".gitignore": "test-results/\n", "input.txt": "base\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0600); err != nil {
			test.Fatal(err)
		}
	}
	changeTestGit(test, repo, "add", ".")
	changeTestGit(test, repo, "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(repo, "input.txt"), []byte("candidate change\n"), 0600); err != nil {
		test.Fatal(err)
	}
	return repo
}

func TestGitFixtureDoesNotCommitIntoTask(test *testing.T) {
	// The test command needs the historical tree and the candidate files.
	// Its own nested repository must never inherit the task's git directory.
	repo := changeFlowFixture(test, `set -eu; test $(git show HEAD:input.txt) = base; grep -q candidate input.txt; git archive HEAD input.txt >/dev/null; git init -q scratch; cd scratch; echo probe > child; git add .; git -c user.name=Fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -qm child; test $(git show HEAD:child) = probe`)
	test.Chdir(repo)
	inspect := func() string {
		return changeTestGit(test, repo, "--git-dir="+filepath.Join(repo, ".git"), "--work-tree="+repo, "rev-parse", "HEAD") + "\n" +
			changeTestGit(test, repo, "--git-dir="+filepath.Join(repo, ".git"), "--work-tree="+repo, "ls-files", "--stage") + "\n" +
			changeTestGit(test, repo, "--git-dir="+filepath.Join(repo, ".git"), "--work-tree="+repo, "config", "--local", "--list")
	}
	before := inspect()
	err := runChangeVerification(context.Background(), "HEAD")
	if inspect() != before {
		test.Fatal("nested git fixture changed task HEAD, index or config")
	}
	if err != nil {
		test.Fatalf("nested checkout or historical lookup: %v", err)
	}
}

func findChangeStage(test *testing.T, state receipt, prefix string) commandReceipt {
	test.Helper()
	for _, entry := range state.AuxiliaryCommands {
		if strings.HasPrefix(entry.Stage, prefix) {
			return entry
		}
	}
	test.Fatalf("stage %q missing from receipt", prefix)
	return commandReceipt{}
}

func changeFlowLog(test *testing.T, repo string) string {
	test.Helper()
	logData, err := os.ReadFile(filepath.Join(filepath.Dir(changeReceiptPath(test, repo)), "verify.log"))
	if err != nil {
		test.Fatal(err)
	}
	return string(logData)
}

func TestBrowserSweepWaitsForWorkingDriver(test *testing.T) {
	repo := changeFlowFixture(test, "echo tool-failed; exit 8")
	rules, _, err := loadChangeRules(repo)
	if err != nil {
		test.Fatal(err)
	}
	rules.Groups["browser-console-quick"] = rules.Groups["go-b-after"]
	delete(rules.Groups, "go-b-after")
	rules.Rules[0].Groups = []string{"go-a-long", "browser-console-quick"}
	rules.Fallback.Groups = []string{"browser-console-quick"}
	data, err := json.Marshal(rules)
	if err != nil {
		test.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(repo, changeRulesPath), data, 0600); err != nil {
		test.Fatal(err)
	}
	test.Chdir(repo)
	if err = runChangeVerification(context.Background(), "HEAD"); err == nil {
		test.Fatal("broken driver passed")
	}
	state := readChangeReceipt(test, repo)
	log := changeFlowLog(test, repo)
	if state.GateExit == 0 || !strings.Contains(log, "tool-failed") || strings.Contains(log, "COMMAND_START stage=browser-console-quick:") || !strings.Contains(log, "COMMAND_SKIPPED stage=browser-console-quick reason=earlier-selected-check-failed") {
		test.Fatal("failed prerequisite must keep the gate red and defer the browser sweep explicitly")
	}
}

func TestChangeRunsRelayAfterIndependentChecks(test *testing.T) {
	for _, scenario := range []struct {
		name          string
		browserScript string
		wantFailure   bool
	}{
		{"browser failure stops before relay", "echo browser-marker; exit 9", true},
		{"passing browser still requires relay", "echo browser-marker", false},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			repo := changeFlowFixture(test, "echo relay-marker")
			rules, _, err := loadChangeRules(repo)
			if err != nil {
				test.Fatal(err)
			}
			rules.Groups["go-relay"] = rules.Groups["go-a-long"]
			delete(rules.Groups, "go-a-long")
			browser := rules.Groups["go-b-after"]
			browser.Commands = [][]string{{"/bin/sh", "-c", scenario.browserScript}}
			rules.Groups["browser-console-quick"] = browser
			delete(rules.Groups, "go-b-after")
			rules.Rules[0].Groups = []string{"go-relay", "browser-console-quick"}
			rules.Fallback.Groups = []string{"browser-console-quick"}
			data, err := json.Marshal(rules)
			if err != nil {
				test.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, changeRulesPath), data, 0600); err != nil {
				test.Fatal(err)
			}
			test.Chdir(repo)
			if err := runChangeVerification(context.Background(), "HEAD"); (err != nil) != scenario.wantFailure {
				test.Fatalf("gate error = %v, want failure %t", err, scenario.wantFailure)
			}
			state := readChangeReceipt(test, repo)
			logData := changeFlowLog(test, repo)
			browserStart := strings.Index(logData, "COMMAND_START stage=browser-console-quick:")
			relayStart := strings.Index(logData, "COMMAND_START stage=go-relay:")
			if browserStart < 0 {
				test.Fatal("browser check did not execute")
			}
			if scenario.wantFailure {
				if state.GateExit == 0 || relayStart >= 0 || !strings.Contains(logData, "COMMAND_SKIPPED stage=go-relay") {
					test.Fatal("failed browser should leave a failed gate and an explicit skipped Relay group")
				}
			} else if state.GateExit != 0 || relayStart < browserStart {
				test.Fatal("passing browser should be followed by the Relay group before a green gate")
			}
		})
	}
}

// TestChangeUncappedLongGroupThenCappedGroups is the short equivalent of the
// reproduced go-relay path inside the same runChangeVerification flow. It
// pins the maintainer decision that removed every fixed wall clock from the
// change gate: a long uncapped group completes, the subsequent original
// capped groups still execute for real instead of inheriting a cancelled
// context, and explicit cancellation remains the only early terminator while
// still preserving the receipt.
func TestChangeUncappedLongGroupThenCappedGroups(test *testing.T) {
	test.Run("long_uncapped_group_completes_and_capped_groups_execute", func(test *testing.T) {
		repo := changeFlowFixture(test, "echo long-uncapped-marker; sleep 1")
		test.Chdir(repo)
		if err := runChangeVerification(context.Background(), "HEAD"); err != nil {
			test.Fatal(err)
		}
		state := readChangeReceipt(test, repo)
		if state.Exit != 0 || state.GateExit != 0 || state.GateCancelled || state.GateTimeoutMilliseconds != 0 {
			test.Fatalf("gate receipt: exit=%d gate=%d cancelled=%t timeout=%d", state.Exit, state.GateExit, state.GateCancelled, state.GateTimeoutMilliseconds)
		}
		long, after := findChangeStage(test, state, "go-a-long:"), findChangeStage(test, state, "go-b-after:")
		if !long.Uncapped || long.BudgetMilliseconds != 0 || long.Cancelled || long.Exit != 0 || long.ExecuteMilliseconds < 900 {
			test.Fatalf("uncapped long group did not run to completion: %+v", long)
		}
		if after.Uncapped || after.BudgetMilliseconds <= 0 || after.Cancelled || after.Exit != 0 || after.ExecuteMilliseconds <= 0 {
			test.Fatalf("subsequent capped group did not really execute: %+v", after)
		}
		if state.Change == nil || len(state.Change.Selection.Groups) != 3 || state.Change.Selection.Groups[1].ID != "go-a-long" || !state.Change.Selection.Groups[1].Uncapped {
			test.Fatalf("selection lost uncapped carry: %+v", state.Change.Selection)
		}
		logData := changeFlowLog(test, repo)
		for _, marker := range []string{"long-uncapped-marker", "after-capped-marker", "budget_ms=0 uncapped=true", "GATE_START timeout_ms=0"} {
			if !strings.Contains(logData, marker) {
				test.Fatal("missing flow marker: " + marker)
			}
		}
	})
	test.Run("explicit_stop_cancels_and_preserves_receipt", func(test *testing.T) {
		repo := changeFlowFixture(test, "echo uncapped-stop-marker; sleep 30")
		test.Chdir(repo)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := runChangeVerification(ctx, "HEAD"); err == nil {
			test.Fatal("explicit stop did not fail the gate")
		}
		state := readChangeReceipt(test, repo)
		if state.Exit == 0 || !state.GateCancelled || state.GateFinishedUTC == "" {
			test.Fatalf("stop not recorded in receipt: %+v", state)
		}
		long, after := findChangeStage(test, state, "go-a-long:"), findChangeStage(test, state, "go-b-after:")
		if !long.Cancelled || long.Exit != -1 || !long.Uncapped {
			test.Fatalf("uncapped group ignored explicit stop: %+v", long)
		}
		if long.GroupAbsent == nil || !*long.GroupAbsent {
			test.Fatal("stopped uncapped group left its process group")
		}
		if !after.Cancelled || after.Exit != -1 {
			test.Fatalf("post-stop capped group receipt: %+v", after)
		}
		if !strings.Contains(changeFlowLog(test, repo), "uncapped-stop-marker") {
			test.Fatal("partial log lost on explicit stop")
		}
	})
}

func TestChangeSelectionTestFiles(test *testing.T) {
	rules := loadProjectChangeRules(test)
	for _, status := range []string{"M", "untracked"} {
		selection := selectChangeGroups(rules, []changedFile{{Path: "tests/browser/stream-capture.test.mjs", Status: status}})
		ids := selectionGroupIDs(selection)
		if !reflect.DeepEqual(ids, []string{"core", "node-test-files-matched"}) {
			test.Fatalf("%s: groups=%v", status, ids)
		}
		self := selection.Groups[1]
		if !reflect.DeepEqual(self.Commands, [][]string{{"node", "--test", "--", "tests/browser/stream-capture.test.mjs"}}) || !self.NeedsNodeDeps {
			test.Fatalf("%s: self run lost: %+v", status, self)
		}
	}
	spacedPath := "tests/browser/stream capture.test.mjs"
	selectionWithSpace := selectChangeGroups(rules, []changedFile{{Path: spacedPath, Status: "untracked"}})
	if got := selectionWithSpace.Groups[1].Commands; !reflect.DeepEqual(got, [][]string{{"node", "--test", "--", spacedPath}}) {
		test.Fatalf("test path was not preserved as one argument: %v", got)
	}
	selection := selectChangeGroups(rules, []changedFile{{Path: "tests/browser/stream-capture.test.mjs", Status: "D"}})
	ids := selectionGroupIDs(selection)
	if !reflect.DeepEqual(ids, []string{"core", "node-frontend"}) {
		test.Fatalf("deleted test: groups=%v", ids)
	}
}

func TestChangeSelectionNeverZeroCommandGreen(test *testing.T) {
	rules := &changeRulesFile{
		Version: 1,
		Groups:  map[string]changeGroup{"core": {Commands: nil, BudgetMilliseconds: 1}},
		Rules:   []changeRule{{ID: "docs", Match: []string{"docs/**"}}},
	}
	selection := selectChangeGroups(rules, []changedFile{{Path: "docs/x.md", Status: "M"}})
	if selection.Status != "blocked" || !strings.Contains(selection.BlockReason, "no executable commands") {
		test.Fatalf("zero-command selection not blocked: %+v", selection)
	}
}

func TestChangeRulesValidation(test *testing.T) {
	valid := func() *changeRulesFile {
		return &changeRulesFile{
			Version:  1,
			Groups:   map[string]changeGroup{"core": {Commands: [][]string{{"make", "vet"}}, BudgetMilliseconds: 1}, "extra": {Commands: [][]string{{"true"}}, BudgetMilliseconds: 1}},
			Rules:    []changeRule{{ID: "docs", Match: []string{"docs/**"}, Groups: []string{"extra"}}},
			Fallback: changeFallback{Groups: []string{"extra"}, Reason: "widen"},
		}
	}
	if err := validateChangeRules(valid()); err != nil {
		test.Fatal(err)
	}
	broken := map[string]func(*changeRulesFile){
		"version":      func(rules *changeRulesFile) { rules.Version = 2 },
		"no_rules":     func(rules *changeRulesFile) { rules.Rules = nil },
		"missing_core": func(rules *changeRulesFile) { delete(rules.Groups, "core") },
		"empty_commands": func(rules *changeRulesFile) {
			group := rules.Groups["core"]
			group.Commands = nil
			rules.Groups["core"] = group
		},
		"unknown_group":    func(rules *changeRulesFile) { rules.Rules[0].Groups = []string{"ghost"} },
		"duplicate_rule":   func(rules *changeRulesFile) { rules.Rules = append(rules.Rules, rules.Rules[0]) },
		"bad_run_matched":  func(rules *changeRulesFile) { rules.Rules[0].RunMatched = &changeRunMatched{} },
		"fallback_missing": func(rules *changeRulesFile) { rules.Fallback.Groups = nil },
		"fallback_unknown": func(rules *changeRulesFile) { rules.Fallback.Groups = []string{"ghost"} },
	}
	for name, mutate := range broken {
		rules := valid()
		mutate(rules)
		if err := validateChangeRules(rules); err == nil {
			test.Fatalf("%s accepted", name)
		}
	}
	directory := test.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "tests"), 0700); err != nil {
		test.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, changeRulesPath), []byte("{corrupt"), 0600); err != nil {
		test.Fatal(err)
	}
	if _, _, err := loadChangeRules(directory); err == nil {
		test.Fatal("corrupt rules file accepted")
	}
}

func TestChangeGlobMatching(test *testing.T) {
	for _, fixture := range []struct {
		pattern, name string
		matches       bool
	}{
		{"web/src/styles/**", "web/src/styles/app.css", true},
		{"internal/relay/web/workspace.*", "internal/relay/web/style.css", false},
		{"internal/relay/console*.go", "internal/relay/console_api.go", true},
		{"internal/relay/console*.go", "internal/relay/console/api.go", false},
		{"docs/**", "docs/workflow/runs/x/design.md", true},
		{"docs/**", "docs", true},
		{"docs/**", "documentation/x.md", false},
		{"*.md", "AGENTS.md", true},
		{"*.md", "docs/x.md", false},
		{"tests/browser/**/*.go", "tests/browser/main.go", true},
		{"tests/browser/**/*.go", "tests/browser/legacy/main.go", true},
		{"tests/verify/**", "tests/verify/change.go", true},
	} {
		if got := matchChangeGlob(fixture.pattern, fixture.name); got != fixture.matches {
			test.Fatalf("match(%q, %q)=%t", fixture.pattern, fixture.name, got)
		}
	}
	rule := changeRule{ID: "x", Match: []string{"internal/relay/console*.go"}, Exclude: []string{"internal/relay/*_test.go"}}
	if !ruleMatches(rule, "internal/relay/console_api.go") || ruleMatches(rule, "internal/relay/console_test.go") || ruleMatches(rule, "internal/relay/server.go") {
		test.Fatal("exclude semantics broken")
	}
}

func TestParseNameStatus(test *testing.T) {
	files, err := parseNameStatus([]byte("M\x00a.go\x00R100\x00old.go\x00new.go\x00D\x00gone.go\x00"))
	if err != nil {
		test.Fatal(err)
	}
	expected := []changedFile{{Path: "a.go", Status: "M"}, {Path: "new.go", Status: "R"}, {Path: "old.go", Status: "D"}, {Path: "gone.go", Status: "D"}}
	if !reflect.DeepEqual(files, expected) {
		test.Fatalf("files=%v", files)
	}
	if _, err = parseNameStatus([]byte("R100\x00old.go\x00")); err == nil {
		test.Fatal("truncated rename accepted")
	}
	if _, err = parseNameStatus([]byte("X\x00a.go\x00")); err == nil {
		test.Fatal("unsupported status accepted")
	}
}

func changeTestGit(test *testing.T, directory string, args ...string) string {
	test.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = changeGitEnv()
	output, err := command.CombinedOutput()
	if err != nil {
		test.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

// changeTestRepo builds a base commit with one tracked file per worktree
// state plus an ignore rule, returning the repo path and base commit.
func changeTestRepo(test *testing.T) (string, string) {
	test.Helper()
	repo := test.TempDir()
	changeTestGit(test, repo, "init", "-q", ".")
	changeTestGit(test, repo, "config", "user.email", "change-fixture@example.invalid")
	changeTestGit(test, repo, "config", "user.name", "change-fixture")
	for name, content := range map[string]string{"committed.txt": "base\n", "staged.txt": "base\n", "unstaged.txt": "base\n", ".gitignore": "ignored.txt\ntest-results/\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0600); err != nil {
			test.Fatal(err)
		}
	}
	changeTestGit(test, repo, "add", ".")
	changeTestGit(test, repo, "commit", "-qm", "base")
	return repo, changeTestGit(test, repo, "rev-parse", "HEAD")
}

func TestChangeDiffCoversAllWorktreeStates(test *testing.T) {
	repo, base := changeTestRepo(test)
	if err := os.WriteFile(filepath.Join(repo, "committed.txt"), []byte("committed change\n"), 0600); err != nil {
		test.Fatal(err)
	}
	changeTestGit(test, repo, "add", "committed.txt")
	changeTestGit(test, repo, "commit", "-qm", "committed change")
	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged change\n"), 0600); err != nil {
		test.Fatal(err)
	}
	changeTestGit(test, repo, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(repo, "unstaged.txt"), []byte("unstaged change\n"), 0600); err != nil {
		test.Fatal(err)
	}
	for name, content := range map[string]string{"new-test.txt": "untracked\n", "ignored.txt": "ignored\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0600); err != nil {
			test.Fatal(err)
		}
	}
	var state receipt
	candidate, err := computeCandidateDiff(context.Background(), repo, base, &state, io.Discard)
	if err != nil {
		test.Fatal(err)
	}
	if candidate.Head == "" || len(candidate.WorktreeDiffSHA256) != 64 {
		test.Fatalf("candidate identity incomplete: %+v", candidate)
	}
	got := map[string]string{}
	for _, file := range candidate.ChangedFiles {
		got[file.Path] = file.Status
	}
	expected := map[string]string{"committed.txt": "M", "staged.txt": "M", "unstaged.txt": "M", "new-test.txt": "untracked"}
	if !reflect.DeepEqual(got, expected) {
		test.Fatalf("changed files=%v", got)
	}
	if err := os.WriteFile(filepath.Join(repo, "unstaged.txt"), []byte("different unstaged content\n"), 0600); err != nil {
		test.Fatal(err)
	}
	changed, err := computeCandidateDiff(context.Background(), repo, base, &state, io.Discard)
	if err != nil {
		test.Fatal(err)
	}
	if changed.WorktreeDiffSHA256 == candidate.WorktreeDiffSHA256 {
		test.Fatal("content digest ignored unstaged content")
	}
}

func TestCandidateDigestRejectsNonRegularFile(test *testing.T) {
	root := test.TempDir()
	if err := os.Mkdir(filepath.Join(root, "directory"), 0700); err != nil {
		test.Fatal(err)
	}
	_, err := candidateContentDigest(root, []changedFile{{Path: "directory", Status: "untracked"}})
	if err == nil || !strings.Contains(err.Error(), "expected a regular file") {
		test.Fatalf("candidate digest error = %v, want regular-file rejection", err)
	}
}

func TestChangeBaselineResolutionAndBlocking(test *testing.T) {
	repo, base := changeTestRepo(test)
	head := changeTestGit(test, repo, "rev-parse", "HEAD")
	if base != head {
		test.Fatal("fixture should have a single commit")
	}
	test.Setenv("VERIFY_CHANGE_BASE", "")
	test.Setenv("HARNESS_BASE_COMMIT", "")
	if _, err := resolveChangeBase(context.Background(), repo, "", &receipt{}, io.Discard); err == nil || !strings.Contains(err.Error(), "no baseline") {
		test.Fatalf("missing baseline: %v", err)
	}
	if _, err := resolveChangeBase(context.Background(), repo, "no-such-ref", &receipt{}, io.Discard); err == nil || !strings.Contains(err.Error(), "not a resolvable commit") {
		test.Fatalf("unresolvable baseline: %v", err)
	}
	branch := changeTestGit(test, repo, "symbolic-ref", "--short", "HEAD")
	changeTestGit(test, repo, "checkout", "-q", "--orphan", "unrelated")
	changeTestGit(test, repo, "commit", "-qm", "unrelated root")
	unrelated := changeTestGit(test, repo, "rev-parse", "HEAD")
	changeTestGit(test, repo, "checkout", "-q", branch)
	if other, err := resolveChangeBase(context.Background(), repo, unrelated, &receipt{}, io.Discard); err != nil || other.Resolved != unrelated {
		test.Fatalf("explicit comparison point: %+v %v", other, err)
	}
	resolved, err := resolveChangeBase(context.Background(), repo, base, &receipt{}, io.Discard)
	if err != nil || resolved.Source != "flag" || resolved.Resolved != base {
		test.Fatalf("flag baseline: %+v %v", resolved, err)
	}
	test.Setenv("HARNESS_BASE_COMMIT", unrelated)
	if pinned, err := resolveChangeBase(context.Background(), repo, "", &receipt{}, io.Discard); err != nil || pinned.Resolved != unrelated || pinned.Source != "HARNESS_BASE_COMMIT" {
		test.Fatalf("pinned comparison point: %+v %v", pinned, err)
	}
	test.Setenv("VERIFY_CHANGE_BASE", base)
	test.Setenv("HARNESS_BASE_COMMIT", base)
	resolved, err = resolveChangeBase(context.Background(), repo, "", &receipt{}, io.Discard)
	if err != nil || resolved.Source != "VERIFY_CHANGE_BASE" || resolved.Resolved != base {
		test.Fatalf("env baseline: %+v %v", resolved, err)
	}
	test.Setenv("VERIFY_CHANGE_BASE", "")
	resolved, err = resolveChangeBase(context.Background(), repo, "", &receipt{}, io.Discard)
	if err != nil || resolved.Source != "HARNESS_BASE_COMMIT" || resolved.Resolved != base {
		test.Fatalf("harness baseline: %+v %v", resolved, err)
	}
}

func changeReceiptPath(test *testing.T, repo string) string {
	test.Helper()
	matches, err := filepath.Glob(filepath.Join(repo, "test-results", "verification", "*", "state.json"))
	if err != nil || len(matches) != 1 {
		test.Fatalf("receipts=%v err=%v", matches, err)
	}
	return matches[0]
}

func readChangeReceipt(test *testing.T, repo string) receipt {
	test.Helper()
	data, err := os.ReadFile(changeReceiptPath(test, repo))
	if err != nil {
		test.Fatal(err)
	}
	var state receipt
	if err := json.Unmarshal(data, &state); err != nil {
		test.Fatal(err)
	}
	return state
}

func TestChangeBlockedReceipts(test *testing.T) {
	test.Setenv("VERIFY_CHANGE_BASE", "")
	test.Setenv("HARNESS_BASE_COMMIT", "")
	test.Run("missing_baseline", func(test *testing.T) {
		repo, _ := changeTestRepo(test)
		test.Chdir(repo)
		err := runChangeVerification(context.Background(), "")
		if err == nil {
			test.Fatal("missing baseline did not fail")
		}
		state := readChangeReceipt(test, repo)
		if state.Change == nil || state.Change.Selection.Status != "blocked" || !strings.Contains(state.Change.Selection.BlockReason, "no baseline") || state.Exit == 0 {
			test.Fatalf("blocked receipt: %+v", state.Change)
		}
		for _, entry := range state.AuxiliaryCommands {
			if !strings.HasPrefix(entry.Stage, "change-") {
				test.Fatalf("blocked run executed candidate stages: %+v", entry)
			}
		}
	})
	test.Run("empty_diff", func(test *testing.T) {
		repo, base := changeTestRepo(test)
		test.Chdir(repo)
		err := runChangeVerification(context.Background(), base)
		if err == nil {
			test.Fatal("empty diff did not fail")
		}
		state := readChangeReceipt(test, repo)
		if state.Change == nil || state.Change.Selection.Status != "blocked" || !strings.Contains(state.Change.Selection.BlockReason, "empty candidate diff") || state.Exit == 0 {
			test.Fatalf("empty diff receipt: %+v", state.Change)
		}
		if state.Change.Base.Resolved == "" || state.Change.Base.Source != "flag" {
			test.Fatalf("blocked receipt lost baseline audit: %+v", state.Change.Base)
		}
	})
	test.Run("git_cannot_compare_task_start", func(test *testing.T) {
		repo, _ := changeTestRepo(test)
		test.Chdir(repo)
		test.Setenv("HARNESS_BASE_COMMIT", "missing-task-start")
		if err := runChangeVerification(context.Background(), ""); err == nil {
			test.Fatal("invalid comparison did not fail")
		}
		state := readChangeReceipt(test, repo)
		if state.Change == nil || state.Change.Selection.Status != "blocked" ||
			!strings.Contains(state.Change.Selection.BlockReason, "compare candidate with task start") || state.Exit == 0 {
			test.Fatalf("blocked receipt: %+v", state.Change)
		}
		var stages []string
		for _, entry := range state.AuxiliaryCommands {
			stages = append(stages, entry.Stage)
		}
		if !reflect.DeepEqual(stages, []string{"change-head", "change-diff"}) {
			test.Fatalf("task start must be used directly: %v", stages)
		}
	})
}

// carryCandidateIntoClone commits the source worktree's uncommitted state
// (tracked diff plus untracked, non-ignored files) into the fresh clone so the
// fixtures exercise the same candidate revision. In a clean pipeline checkout
// the worktree matches HEAD and the carry is a no-op.
func carryCandidateIntoClone(test *testing.T, source, clone string) {
	test.Helper()
	diff := exec.Command("git", "diff", "--binary", "HEAD")
	diff.Dir = source
	diff.Env = changeGitEnv()
	patch, err := diff.Output()
	if err != nil {
		test.Fatal(err)
	}
	if len(bytes.TrimSpace(patch)) != 0 {
		apply := exec.Command("git", "apply", "--whitespace=nowarn")
		apply.Dir, apply.Env = clone, changeGitEnv()
		apply.Stdin = bytes.NewReader(patch)
		if output, err := apply.CombinedOutput(); err != nil {
			test.Fatalf("carry patch: %v\n%s", err, output)
		}
	}
	untracked := exec.Command("git", "ls-files", "--others", "--exclude-standard", "-z")
	untracked.Dir, untracked.Env = source, changeGitEnv()
	names, err := untracked.Output()
	if err != nil {
		test.Fatal(err)
	}
	carried := len(bytes.TrimSpace(patch)) != 0
	for _, name := range bytes.Split(names, []byte{0}) {
		if len(name) == 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(string(name))))
		if err != nil {
			test.Fatal(err)
		}
		target := filepath.Join(clone, filepath.FromSlash(string(name)))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			test.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			test.Fatal(err)
		}
		changeTestGit(test, clone, "add", "--", string(name))
		carried = true
	}
	if !carried {
		return
	}
	changeTestGit(test, clone, "add", "--all")
	changeTestGit(test, clone, "-c", "user.email=change-fixture@example.invalid", "-c", "user.name=change-fixture", "commit", "-qm", "carry candidate under test")
}

// TestChangeEndToEnd is the env-gated selftest behind make
// verify-change-selftest. It clones the repository, applies one real change
// per fixture, and actually runs make verify-change against the clone,
// asserting the receipt executed exactly the selected groups. Skipped unless
// VERIFY_CHANGE_E2E=1.
func TestChangeEndToEnd(test *testing.T) {
	if os.Getenv("VERIFY_CHANGE_E2E") != "1" {
		test.Skip("set VERIFY_CHANGE_E2E=1 (make verify-change-selftest) to run the change-selection end-to-end fixtures")
	}
	root := strings.TrimSpace(changeTestGit(test, ".", "rev-parse", "--show-toplevel"))
	for _, fixture := range []struct {
		name         string
		path         string
		append       string
		groups       []string
		forbidden    []string
		requiredCmds []string
	}{
		{
			name:         "react_css_only",
			path:         "web/src/styles/app.css",
			append:       "\n/* verify-change selftest fixture */\n",
			groups:       []string{"core", "browser-console-one-width"},
			forbidden:    []string{"go test", "browser-console-quick:", "verify-quick-gates"},
			requiredCmds: []string{"core: make format-check", "core: make vet", "core: make build", "browser-console-one-width: go run ./tests/browser -quick -console-width=390", "verification-deps"},
		},
		{
			name:         "relay_test_impact",
			path:         "internal/relay/key_concurrency_process_test.go",
			append:       "\n// verify-change selftest fixture\n",
			groups:       []string{"core", "go-relay-affected"},
			forbidden:    []string{"go-relay:", "verify-quick-gates", "tests/browser -quick"},
			requiredCmds: []string{"relay-test-base", "go-relay-affected: make verify-relay-module MODULE=affected RELAY_CASES=TestKeyConcurrencyRealProcessCrashRecovery"},
		},
		{
			name:         "relay_go_local",
			path:         "internal/relay/backup.go",
			append:       "\n// verify-change selftest fixture\n",
			groups:       []string{"core", "go-relay-backup"},
			forbidden:    []string{"go-relay:", "node --test", "verification-deps", "tests/browser -quick", "verify-quick-gates"},
			requiredCmds: []string{"core: make format-check", "core: make vet", "core: make build", "go-relay-backup: make verify-relay-module MODULE=backup"},
		},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			clone := filepath.Join(test.TempDir(), "clone")
			changeTestGit(test, ".", "clone", "-q", "--no-hardlinks", root, clone)
			carryCandidateIntoClone(test, root, clone)
			path := filepath.Join(clone, filepath.FromSlash(fixture.path))
			data, err := os.ReadFile(path)
			if err != nil {
				test.Fatal(err)
			}
			if err := os.WriteFile(path, append(data, []byte(fixture.append)...), 0600); err != nil {
				test.Fatal(err)
			}
			test.Chdir(clone)
			started := time.Now()
			if err := runChangeVerification(context.Background(), "HEAD"); err != nil {
				test.Fatalf("verify-change %s: %v", fixture.name, err)
			}
			state := readChangeReceipt(test, clone)
			if state.Change == nil {
				test.Fatal("receipt missing change section")
			}
			if ids := selectionGroupIDs(state.Change.Selection); !reflect.DeepEqual(ids, fixture.groups) {
				test.Fatalf("groups=%v", ids)
			}
			if state.Exit != 0 || state.GateExit != 0 || state.Change.Selection.Status != "ok" || len(state.Change.Selection.OutsideRules) != 0 {
				test.Fatalf("selection receipt: exit=%d gate=%d %+v", state.Exit, state.GateExit, state.Change.Selection)
			}
			if len(state.Change.Candidate.ChangedFiles) != 1 || state.Change.Candidate.ChangedFiles[0].Path != fixture.path {
				test.Fatalf("changed files: %+v", state.Change.Candidate.ChangedFiles)
			}
			if state.Change.Base.Source != "flag" || state.Change.Base.Resolved == "" || state.Change.RulesSHA256 == "" || state.Change.Candidate.Head == "" || state.Change.Candidate.WorktreeDiffSHA256 == "" {
				test.Fatalf("audit fields missing: %+v", state.Change)
			}
			var stages []string
			for _, entry := range state.AuxiliaryCommands {
				stages = append(stages, entry.Stage)
				if entry.Exit != 0 {
					test.Fatalf("command failed: %+v", entry)
				}
			}
			for _, required := range fixture.requiredCmds {
				found := false
				for _, stage := range stages {
					if stage == required {
						found = true
					}
				}
				if !found {
					test.Fatalf("missing executed command %q in %v", required, stages)
				}
			}
			for _, stage := range stages {
				for _, forbidden := range fixture.forbidden {
					if strings.Contains(stage, forbidden) {
						test.Fatalf("unrelated command executed: %q", stage)
					}
				}
			}
			log, err := os.ReadFile(filepath.Join(filepath.Dir(changeReceiptPath(test, clone)), "verify.log"))
			if err != nil {
				test.Fatal(err)
			}
			if fmtHash(log) != state.LogSHA256 {
				test.Fatal("log digest mismatch")
			}
			test.Logf("verify-change %s receipt groups=%v elapsed=%s", fixture.name, fixture.groups, time.Since(started))
		})
	}
}

func TestChangePostGroupContract(test *testing.T) {
	rules := loadProjectChangeRules(test)
	post := rules.Groups["real-speech-private"]
	if post.Post == nil || post.Post.RequiresEnv != "REALPROVIDER_SPEECH_ENV_FILE" || post.Post.ReportName != "real-speech.md" || post.Post.DefaultPath != "test-results/private/minimax-tts.env" {
		test.Fatalf("project post group contract drifted: %+v", post.Post)
	}
	asyncSpeech := rules.Groups["real-speech-async-private"]
	if asyncSpeech.Post == nil || asyncSpeech.Post.RequiresEnv != "REALPROVIDER_SPEECH_ASYNC_ENV_FILE" || asyncSpeech.Post.ReportEnv != "REALPROVIDER_SPEECH_ASYNC_REPORT" || asyncSpeech.Post.ReportName != "real-speech-async.md" || asyncSpeech.Post.DefaultPath != "test-results/private/minimax-tts-async.env" {
		test.Fatalf("project async speech post group contract drifted: %+v", asyncSpeech.Post)
	}
	if len(asyncSpeech.Commands) != 1 || !strings.Contains(strings.Join(asyncSpeech.Commands[0], " "), "TestRealProviderSpeechAsyncPrivateReference") {
		test.Fatalf("async speech post group must run the real entry: %v", asyncSpeech.Commands)
	}
	seedance := rules.Groups["real-seedance-private"]
	if seedance.Post == nil || seedance.Post.RequiresEnv != "REALPROVIDER_ARK_VIDEO_ENV_FILE" || seedance.Post.ReportEnv != "REALPROVIDER_ARK_VIDEO_REPORT" || seedance.Post.ReportName != "real-seedance.md" || seedance.Post.DefaultPath != "test-results/private/ark-seedance.env" {
		test.Fatalf("project Seedance post group contract drifted: %+v", seedance.Post)
	}
	if len(seedance.Commands) != 1 || !strings.Contains(strings.Join(seedance.Commands[0], " "), "TestRealProviderSeedanceVideo") || !strings.Contains(strings.Join(seedance.Commands[0], " "), "-timeout=50m") {
		test.Fatalf("Seedance post group must run the real entry with a package timeout that covers both generations: %v", seedance.Commands)
	}
	// Post groups never join ordinary rule selection.
	for _, file := range []changedFile{{Path: "tests/realprovider/realprovider_test.go", Status: "M"}, {Path: "internal/relay/speech_api.go", Status: "M"}, {Path: "tests/change-rules.json", Status: "M"}} {
		selection := selectChangeGroups(rules, []changedFile{file})
		for _, group := range selection.Groups {
			if group.ID == "real-speech-private" || group.ID == "real-speech-async-private" || group.ID == "real-seedance-private" {
				test.Fatalf("post group selected by rule for %s", file.Path)
			}
		}
	}

	broken := func(mutate func(*changeRulesFile)) error {
		copy := &changeRulesFile{Version: 1, Groups: map[string]changeGroup{
			"core": {Commands: [][]string{{"make", "vet"}}, BudgetMilliseconds: 1},
			"post": {Commands: [][]string{{"true"}}, BudgetMilliseconds: 1, Post: &changePost{RequiresEnv: "PRIVATE_CONFIG", ReportName: "report.md"}},
		}, Rules: []changeRule{{ID: "docs", Match: []string{"docs/**"}, Groups: []string{"core"}}}, Fallback: changeFallback{Groups: []string{"core"}, Reason: "widen"}}
		mutate(copy)
		return validateChangeRules(copy)
	}
	if err := broken(func(*changeRulesFile) {}); err != nil {
		test.Fatal("valid post group rejected", err)
	}
	for name, mutate := range map[string]func(*changeRulesFile){
		"selected_by_rule": func(r *changeRulesFile) { r.Rules[0].Groups = []string{"post"} },
		"selected_by_fallback": func(r *changeRulesFile) {
			r.Fallback.Groups = []string{"post"}
		},
		"missing_requires_env": func(r *changeRulesFile) {
			group := r.Groups["post"]
			group.Post = &changePost{}
			r.Groups["post"] = group
		},
		"report_path": func(r *changeRulesFile) {
			group := r.Groups["post"]
			group.Post = &changePost{RequiresEnv: "PRIVATE_CONFIG", ReportName: "../report.md"}
			r.Groups["post"] = group
		},
		"default_path_absolute": func(r *changeRulesFile) {
			group := r.Groups["post"]
			group.Post = &changePost{RequiresEnv: "PRIVATE_CONFIG", DefaultPath: "/etc/private.env"}
			r.Groups["post"] = group
		},
		"default_path_escape": func(r *changeRulesFile) {
			group := r.Groups["post"]
			group.Post = &changePost{RequiresEnv: "PRIVATE_CONFIG", DefaultPath: "../private.env"}
			r.Groups["post"] = group
		},
	} {
		if err := broken(mutate); err == nil {
			test.Fatalf("broken post group %s accepted", name)
		}
	}
}

func TestChangePostConfigResolution(test *testing.T) {
	root := test.TempDir()
	test.Setenv("REALPROVIDER_SPEECH_ENV_FILE", "")
	if path, source, explicit := changePostConfig(root, "REALPROVIDER_SPEECH_ENV_FILE", ""); path != "" || source != "" || explicit {
		test.Fatalf("absent config must stay not_run: %q %q %t", path, source, explicit)
	}
	private := filepath.Join(root, filepath.FromSlash(defaultRealSpeechConfig))
	if err := os.MkdirAll(filepath.Dir(private), 0700); err != nil {
		test.Fatal(err)
	}
	if err := os.WriteFile(private, []byte("PRIVATE=1\n"), 0600); err != nil {
		test.Fatal(err)
	}
	if path, source, explicit := changePostConfig(root, "REALPROVIDER_SPEECH_ENV_FILE", ""); path != private || source != "workspace" || explicit {
		test.Fatalf("workspace config resolution: %q %q %t", path, source, explicit)
	}
	// A declared default path is used per group, so a second private supplier
	// does not have to share the speech file.
	seedancePrivate := filepath.Join(root, "test-results", "private", "ark-seedance.env")
	if err := os.WriteFile(seedancePrivate, []byte("PRIVATE=1\n"), 0600); err != nil {
		test.Fatal(err)
	}
	if path, source, explicit := changePostConfig(root, "REALPROVIDER_ARK_VIDEO_ENV_FILE", "test-results/private/ark-seedance.env"); path != seedancePrivate || source != "workspace" || explicit {
		test.Fatalf("declared default path resolution: %q %q %t", path, source, explicit)
	}
	if path, _, _ := changePostConfig(root, "REALPROVIDER_ARK_VIDEO_ENV_FILE", "test-results/private/absent.env"); path != "" {
		test.Fatalf("absent declared default path must stay not_run: %q", path)
	}
	explicitPath := filepath.Join(root, "explicit.env")
	if err := os.WriteFile(explicitPath, []byte("PRIVATE=1\n"), 0600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("REALPROVIDER_SPEECH_ENV_FILE", "explicit.env")
	if path, source, explicit := changePostConfig(root, "REALPROVIDER_SPEECH_ENV_FILE", ""); path != explicitPath || source != "env" || !explicit {
		test.Fatalf("explicit config resolution: %q %q %t", path, source, explicit)
	}
}

func TestChangePostEnvReplacesPrivateVariables(test *testing.T) {
	environment := changePostEnv([]string{"PATH=/bin", "REALPROVIDER_SPEECH_ENV_FILE=/old", "REALPROVIDER_SPEECH_REPORT=/old-report"}, changePost{RequiresEnv: "REALPROVIDER_SPEECH_ENV_FILE", ReportEnv: "REALPROVIDER_SPEECH_REPORT"}, "/private/config", "/receipt/real-speech.md")
	joined := strings.Join(environment, "\n")
	if strings.Count(joined, "REALPROVIDER_SPEECH_ENV_FILE=") != 1 || !strings.Contains(joined, "REALPROVIDER_SPEECH_ENV_FILE=/private/config") || !strings.Contains(joined, "REALPROVIDER_SPEECH_REPORT=/receipt/real-speech.md") || strings.Contains(joined, "/old") {
		test.Fatalf("post environment not replaced: %v", environment)
	}
}

func TestChangePostGroupExecutionGate(test *testing.T) {
	source, temporary, output := test.TempDir(), test.TempDir(), test.TempDir()
	private := filepath.Join(source, filepath.FromSlash(defaultRealSpeechConfig))
	if err := os.MkdirAll(filepath.Dir(private), 0700); err != nil {
		test.Fatal(err)
	}
	if err := os.WriteFile(private, []byte("PRIVATE=1\n"), 0600); err != nil {
		test.Fatal(err)
	}
	seedancePrivate := filepath.Join(source, "test-results", "private", "ark-seedance.env")
	if err := os.WriteFile(seedancePrivate, []byte("PRIVATE=1\n"), 0600); err != nil {
		test.Fatal(err)
	}
	rules := &changeRulesFile{Version: 1, Groups: map[string]changeGroup{
		"core":                  {Commands: [][]string{{"true"}}, BudgetMilliseconds: 1},
		"real-speech-private":   {Commands: [][]string{{"sh", "-c", "test -f \"$REALPROVIDER_SPEECH_ENV_FILE\" && printf '# 脱敏报告\\n' > \"$REALPROVIDER_SPEECH_REPORT\""}}, BudgetMilliseconds: 60000, Post: &changePost{RequiresEnv: "REALPROVIDER_SPEECH_ENV_FILE", ReportEnv: "REALPROVIDER_SPEECH_REPORT", ReportName: "real-speech.md"}},
		"real-seedance-private": {Commands: [][]string{{"sh", "-c", "test -f \"$REALPROVIDER_ARK_VIDEO_ENV_FILE\" && printf '# 方舟脱敏报告\\n' > \"$REALPROVIDER_ARK_VIDEO_REPORT\""}}, BudgetMilliseconds: 60000, Post: &changePost{RequiresEnv: "REALPROVIDER_ARK_VIDEO_ENV_FILE", ReportEnv: "REALPROVIDER_ARK_VIDEO_REPORT", ReportName: "real-seedance.md", DefaultPath: "test-results/private/ark-seedance.env"}},
	}, Rules: []changeRule{{ID: "docs", Match: []string{"docs/**"}, Groups: []string{"core"}}}, Fallback: changeFallback{Groups: []string{"core"}, Reason: "widen"}}
	state := &receipt{}
	failures := []string{}
	values := runChangePostGroups(context.Background(), source, temporary, output, rules, []string{"PATH=/usr/bin:/bin"}, io.Discard, state, &failures)
	if len(values) != 2 || len(failures) != 0 {
		test.Fatalf("both post groups must run after controlled success: %+v failures=%v", values, failures)
	}
	for _, value := range values {
		if value.Status != "ran" || value.Exit != 0 || value.ConfigSource != "workspace" || value.Report == "" {
			test.Fatalf("post group did not run after controlled success: %+v failures=%v", value, failures)
		}
	}
	for name, marker := range map[string]string{"real-speech.md": "脱敏报告", "real-seedance.md": "方舟脱敏报告"} {
		if data, err := os.ReadFile(filepath.Join(output, name)); err != nil || !strings.Contains(string(data), marker) {
			test.Fatalf("report %s not written: %v", name, err)
		}
	}

	// A controlled failure suppresses every real run (no billing).
	failures = []string{"core: controlled"}
	values = runChangePostGroups(context.Background(), source, temporary, output, rules, []string{"PATH=/usr/bin:/bin"}, io.Discard, &receipt{}, &failures)
	if len(values) != 2 || len(failures) != 1 {
		test.Fatalf("post groups must not run after a controlled failure: %+v failures=%v", values, failures)
	}
	for _, value := range values {
		if value.Status != "not_run" || value.Reason != "controlled_regression_failed" {
			test.Fatalf("post group must not run after a controlled failure: %+v failures=%v", value, failures)
		}
	}

	// No private configuration stays an explicit Not Run on ordinary CI.
	other := test.TempDir()
	state = &receipt{}
	failures = []string{}
	values = runChangePostGroups(context.Background(), other, temporary, output, rules, []string{"PATH=/usr/bin:/bin"}, io.Discard, state, &failures)
	if len(values) != 2 || len(failures) != 0 {
		test.Fatalf("absent private configuration must stay Not Run: %+v failures=%v", values, failures)
	}
	for _, value := range values {
		if value.Status != "not_run" || value.Reason != "private_config_absent" {
			test.Fatalf("absent private configuration must be Not Run: %+v failures=%v", values, failures)
		}
	}
}

// A private real case that reports Blocked exits 0 (no controlled assertion
// failed) but must not be receipted as a plain ran/passed group: the gate
// receipt says blocked. A non-zero exit always wins over the marker.
func TestChangePostGroupBlockedReceipt(test *testing.T) {
	source, temporary, output := test.TempDir(), test.TempDir(), test.TempDir()
	private := filepath.Join(source, filepath.FromSlash(defaultRealSpeechConfig))
	if err := os.MkdirAll(filepath.Dir(private), 0700); err != nil {
		test.Fatal(err)
	}
	if err := os.WriteFile(private, []byte("PRIVATE=1\n"), 0600); err != nil {
		test.Fatal(err)
	}
	rules := &changeRulesFile{Version: 1, Groups: map[string]changeGroup{
		"real-speech-private": {
			Commands:           [][]string{{"sh", "-c", `test -f "$REALPROVIDER_SPEECH_ENV_FILE" && printf 'REALPROVIDER_STATUS=blocked stage=x code=y reachability=dial\n' && printf '# Blocked\n' > "$REALPROVIDER_SPEECH_REPORT"`}},
			BudgetMilliseconds: 60000,
			Post:               &changePost{RequiresEnv: "REALPROVIDER_SPEECH_ENV_FILE", ReportEnv: "REALPROVIDER_SPEECH_REPORT", ReportName: "real-speech.md"},
		},
	}}
	failures := []string{}
	values := runChangePostGroups(context.Background(), source, temporary, output, rules, []string{"PATH=/usr/bin:/bin"}, io.Discard, &receipt{}, &failures)
	if len(values) != 1 || len(failures) != 0 {
		test.Fatalf("blocked post group must not fail the gate: %+v failures=%v", values, failures)
	}
	if value := values[0]; value.Status != "blocked" || value.Exit != 0 || value.Report != "real-speech.md" {
		test.Fatalf("blocked post group receipt must stay distinguishable from ran: %+v", value)
	}

	rules.Groups["real-speech-private"] = changeGroup{
		Commands:           [][]string{{"sh", "-c", `printf 'REALPROVIDER_STATUS=blocked\n'; exit 1`}},
		BudgetMilliseconds: 60000,
		Post:               &changePost{RequiresEnv: "REALPROVIDER_SPEECH_ENV_FILE", ReportEnv: "REALPROVIDER_SPEECH_REPORT", ReportName: "real-speech.md"},
	}
	failures = []string{}
	values = runChangePostGroups(context.Background(), source, temporary, output, rules, []string{"PATH=/usr/bin:/bin"}, io.Discard, &receipt{}, &failures)
	if len(values) != 1 || len(failures) != 1 {
		test.Fatalf("a non-zero post group must stay failed: %+v failures=%v", values, failures)
	}
	if value := values[0]; value.Status != "failed" || value.Exit != 1 {
		test.Fatalf("marker must not relabel a failed command: %+v", value)
	}
}

func TestFocusedFeatureSelection(t *testing.T) {
	rules := loadProjectChangeRules(t)
	view := changedFile{Path: "web/src/features/example.tsx", Status: "M"}
	test := changedFile{Path: "tests/browser/focus/example.mjs", Status: "A"}
	for _, tt := range []struct {
		name  string
		files []changedFile
		want  []string
	}{
		{"matched journey", []changedFile{view, test, {Path: "web/tests/example.test.tsx", Status: "M"}}, []string{"core", "node-lint", "node-react-components", "browser-focus-matched"}},
		{"unrelated journey", []changedFile{view, {Path: "tests/browser/focus/other.mjs", Status: "A"}}, []string{"core", "node-lint", "node-react-components", "browser-console-one-width", "browser-focus-matched"}},
		{"second page", []changedFile{view, test, {Path: "web/src/features/other.tsx", Status: "M"}}, []string{"core", "node-lint", "node-react-components", "browser-console-one-width", "browser-focus-matched"}},
		{"shared source", []changedFile{view, test, {Path: "web/src/shared/format.ts", Status: "M"}}, []string{"core", "node-lint", "node-react-components", "browser-console-quick", "browser-focus-matched"}},
		{"deleted scenario", []changedFile{view, {Path: test.Path, Status: "D"}}, []string{"core", "node-lint", "node-react-components", "browser-console-quick"}},
		{"global styles", []changedFile{view, test, {Path: "web/src/styles/app.css", Status: "M"}}, []string{"core", "node-lint", "node-react-components", "browser-console-one-width", "browser-focus-matched"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			selected := selectChangeGroups(rules, tt.files)
			if got := selectionGroupIDs(selected); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("groups=%v want=%v", got, tt.want)
			}
			if tt.name == "matched journey" {
				cmd := selected.Groups[len(selected.Groups)-1].Commands[0]
				if cmd[len(cmd)-1] != test.Path {
					t.Fatal(cmd)
				}
			}
		})
	}
}

func TestReviewedPageJourneySurvivesLaterEdits(t *testing.T) {
	rules := loadProjectChangeRules(t)
	p := changedFile{Path: "web/src/features/example.tsx", Status: "M"}
	f := "tests/browser/focus/example.mjs"
	s := selectChangeGroups(rules, []changedFile{p}, f, "tests/browser/focus/other.mjs")
	if got := selectionGroupIDs(s); !reflect.DeepEqual(got, []string{"core", "node-lint", "node-react-components", "browser-console-one-width", "browser-focus-matched"}) {
		t.Fatal(got)
	}
	for _, files := range [][]changedFile{{p}, {p, {Path: f, Status: "M"}}} {
		s := selectChangeGroups(rules, files, f, "tests/browser/focus/other.mjs")
		got := s.Groups[len(s.Groups)-1].Commands[0]
		if !reflect.DeepEqual(got, []string{"go", "run", "./tests/browser", "-focus", f}) {
			t.Fatal(got)
		}
	}
}

func TestChangeInputsSkipOnlyUnchangedArchivedEvidence(t *testing.T) {
	paths := []string{"docs/workflow/runs/a/test.png", "docs/workflow/runs/a/test.log", "docs/workflow/runs/a/test.json", "docs/workflow/runs/a/test.jsonl", "docs/workflow/runs/a/architecture.md", "docs/workflow/runs/b/test.png", "tests/browser/case.png", "architecture.json", "docs/workflow/other.json"}
	names := make([][]byte, len(paths))
	for i, name := range paths {
		names[i] = []byte(name)
	}
	got := changeInputs(names, []changedFile{{Path: paths[5], Status: "A"}})
	if !reflect.DeepEqual(got, names[4:]) {
		t.Fatalf("unexpected change inputs %q", got)
	}
}

func TestPageStyleSelection(t *testing.T) {
	rules := loadProjectChangeRules(t)
	repo, _ := changeTestRepo(t)
	write := func(name, data string) {
		t.Helper()
		target := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const css = "web/src/styles/app.css"
	const feature = "web/src/features/report.tsx"
	const journey = "tests/browser/focus/report.mjs"
	const initial = ".table{display:block}"
	const local = ".report-badge{flex:0 0 auto;color:var(--muted);white-space:nowrap}"
	const view = `<span className="report-badge" />`
	write(css, initial+"\n")
	write(feature, "<div/>")
	write("web/src/shared/ui.tsx", `<div className="shared-label"/>`)
	write("web/index.html", `<body class="index-label"/>`)
	write(journey, "before")
	changeTestGit(t, repo, "add", ".")
	changeTestGit(t, repo, "commit", "-qm", "baseline")
	for _, tc := range []struct {
		name, styles, element, steps string
		single                       bool
	}{
		{"page class with matching journey", initial + local, view, "after", true},
		{"selector without owner", initial + local, "<span/>", "after", false},
		{"shared class", initial + ".shared-label{padding:1px}", `<b className="shared-label"/>`, "after", false},
		{"also in shell", initial + ".index-label{margin:0}", `<b className="index-label"/>`, "after", false},
		{"existing declaration edited", ".table{display:grid}" + local, view, "after", false},
		{"shared override appended", initial + local + ".table{display:none}", view, "after", false},
		{"multiple targets", initial + ".report-badge,button{margin:0}", view, "after", false},
		{"nested rule", initial + ".report-badge{ & + * {display:none}}", view, "after", false},
		{"dynamic class", initial + local, `<b className={prefix+"-badge"}/>`, "after", false},
		{"unchanged journey", initial + local, view, "before", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(css, tc.styles+"\n")
			write(feature, tc.element)
			write(journey, tc.steps)
			candidate, err := computeCandidateDiff(context.Background(), repo, "HEAD", &receipt{}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			selected := selectChangeGroups(rules, candidate.ChangedFiles, journey)
			want := []string{"core", "node-lint", "node-react-components"}
			if !tc.single {
				want = append(want, "browser-console-one-width")
			}
			want = append(want, "browser-focus-matched")
			if got := selectionGroupIDs(selected); !reflect.DeepEqual(got, want) {
				t.Fatalf("groups=%v want=%v", got, want)
			}
		})
	}
}
