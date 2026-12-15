package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFocusedJourneyRejectsMissingAndEscapingInputs(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("tests/browser/focus", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", "tests/browser/focus/link.mjs"); err != nil {
		t.Fatal(err)
	}
	for _, files := range [][]string{nil, {"../helper.mjs"}, {"tests/browser/focus/link.mjs"}, {"tests/browser/focus/../runner.mjs"}, {"tests/browser/focus/missing.mjs"}} {
		if err := runFocused(files, []int{1280, 390}); err == nil {
			t.Fatalf("unexpectedly accepted %v", files)
		}
	}
}

// isolateGitEnvironment keeps the temporary fixture repository independent of
// any GIT_* variable injected by an isolated verifier, worktree wrapper, or
// caller environment. Without this, git init/commit and focus-plan.mjs would
// operate on the real checkout instead of the test's temporary directory.
// Every inherited GIT_* variable is restored when the test finishes.
func isolateGitEnvironment(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			continue
		}
		t.Setenv(name, value)
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func focusFixture(t *testing.T) (func(...string), func(string, string)) {
	t.Helper()
	selection, err := os.ReadFile("focus-plan.mjs")
	if err != nil {
		t.Fatal(err)
	}
	isolateGitEnvironment(t)
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		setup := []string{"-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}
		if b, e := exec.Command("git", append(setup, args...)...).CombinedOutput(); e != nil {
			t.Fatalf("git %s: %v", b, e)
		}
	}
	git("init", "-q")
	if err := os.MkdirAll("tests/browser/focus", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("tests/browser/focus-plan.mjs", selection, 0600); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join("tests/browser/focus", name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("kept.mjs", "a")
	write("edited.mjs", "a")
	git("add", ".")
	git("commit", "-qm", "fixture")
	return git, write
}

func TestFocusedJourneyListsEditsAndNewFiles(t *testing.T) {
	_, write := focusFixture(t)
	if _, err := editedJourneys(); err == nil {
		t.Fatal("empty change cannot pass")
	}
	write("edited.mjs", "b")
	write("new.mjs", "a")
	got, err := editedJourneys()
	if err != nil || !reflect.DeepEqual(got, []string{"tests/browser/focus/edited.mjs", "tests/browser/focus/new.mjs"}) {
		t.Fatalf("%v: %v", got, err)
	}
}

func TestFocusedJourneyAfterMainMoves(t *testing.T) {
	git, write := focusFixture(t)
	git("branch", "upstream")
	git("checkout", "-qb", "feature")
	write("edited.mjs", "feature")
	write("first.mjs", "feature")
	git("add", ".")
	git("commit", "-qm", "published")
	git("checkout", "-q", "upstream")
	write("unrelated.mjs", "upstream")
	git("add", ".")
	git("commit", "-qm", "upstream")
	git("checkout", "-q", "feature")
	git("merge", "--no-ff", "--no-commit", "upstream")
	write("second.mjs", "untracked")
	want := []string{"tests/browser/focus/edited.mjs", "tests/browser/focus/first.mjs", "tests/browser/focus/second.mjs"}
	got, err := editedJourneys()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("pending merge should select only the task's journeys, got %v: %v", got, err)
	}
}

func TestFocusedJourneyRejectsAmbiguousMerge(t *testing.T) {
	git, write := focusFixture(t)
	git("branch", "base")
	for _, branch := range []string{"first", "second", "task"} {
		git("checkout", "-qb", branch, "base")
		write(branch+".mjs", branch)
		git("add", ".")
		git("commit", "-qm", branch)
	}
	git("merge", "--no-ff", "--no-commit", "first", "second")
	if files, err := editedJourneys(); err == nil {
		t.Fatalf("expected an ambiguous merge to stop, got %v", files)
	}
}

// Exercise the real process launcher without requiring a local listener here.
func TestFocusedWorkersIsolateDriversAndKeepTheFailingWidth(t *testing.T) {
	t.Chdir(t.TempDir())
	const file = "tests/browser/focus/table.mjs"
	driver := filepath.Join(t.TempDir(), "viewport")
	if err := os.WriteFile(driver, []byte(`#!/bin/sh
set -eu
test "$1" = "-focus"
test "$3" = "tests/browser/focus/table.mjs"
width=${2#-console-width=}
echo $$ > "$width"
test "$width" != 390
`), 0700); err != nil {
		t.Fatal(err)
	}
	err := runViewportWorkers(driver, consoleWidths[:], 2, "-focus", file)
	if err == nil || !strings.Contains(err.Error(), "viewport 390:") {
		t.Fatalf("missing failed worker: %v", err)
	}
	seen := map[string]bool{}
	for _, name := range []string{"1280", "390", "1440"} {
		pid, err := os.ReadFile(name)
		if err != nil || len(pid) == 0 || seen[string(pid)] {
			t.Fatalf("worker %s missing or reused: %v", name, err)
		}
		seen[string(pid)] = true
	}
}
