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
		{"react_feature", []changedFile{{Path: "web/src/features/models.tsx", Status: "M"}}, "ok", []string{"core", "node-react-components", "browser-console-one-width"}, 2},
		{"react_shared", []changedFile{{Path: "web/src/shared/ui.tsx", Status: "M"}}, "ok", []string{"core", "node-react-components", "browser-console-quick"}, 2},
		{"react_shared_covers_style", []changedFile{
			{Path: "web/src/styles/app.css", Status: "M"},
			{Path: "web/src/shared/ui.tsx", Status: "M"},
		}, "ok", []string{"core", "node-react-components", "browser-console-quick"}, 2},
		{"react_docs", []changedFile{{Path: "tests/README.md", Status: "A"}}, "ok", []string{"core"}, 0},
		{"relay_go_local", []changedFile{{Path: "internal/relay/backup.go", Status: "M"}}, "ok", []string{"core", "go-relay"}, 1},
		{"relay_go_shared", []changedFile{{Path: "internal/relay/server.go", Status: "M"}}, "ok", []string{"core", "go-relay", "browser-console-quick"}, 2},
		{"relay_go_shared_glob", []changedFile{{Path: "internal/relay/console_api.go", Status: "M"}}, "ok", []string{"core", "go-relay", "browser-console-quick"}, 2},
		{"relay_go_test_stays_local", []changedFile{{Path: "internal/relay/console_test.go", Status: "M"}}, "ok", []string{"core", "go-relay"}, 1},
		{"docs_only", []changedFile{{Path: "docs/roadmap.md", Status: "M"}}, "ok", []string{"core"}, 0},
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
		}, "widened", []string{"full-quick", "go-relay", "go-tests-browser"}, 3},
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
				if len(group.Commands) == 0 || group.BudgetMilliseconds <= 0 || group.Reason == "" {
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
		err := runChangeVerification(context.Background(), gateTimeout, "")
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
		err := runChangeVerification(context.Background(), gateTimeout, base)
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
		if err := runChangeVerification(context.Background(), gateTimeout, ""); err == nil {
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
			name:         "relay_go_local",
			path:         "internal/relay/backup.go",
			append:       "\n// verify-change selftest fixture\n",
			groups:       []string{"core", "go-relay"},
			forbidden:    []string{"node --test", "verification-deps", "tests/browser -quick", "verify-quick-gates"},
			requiredCmds: []string{"core: make format-check", "core: make vet", "core: make build", "go-relay: go test -race -count=1 ./internal/relay -parallel=4"},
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
			if err := runChangeVerification(context.Background(), gateTimeout, "HEAD"); err != nil {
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
