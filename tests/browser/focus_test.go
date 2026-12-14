package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
		if err := runFocused(files); err == nil {
			t.Fatalf("unexpectedly accepted %v", files)
		}
	}
}

func TestFocusedJourneyListsEditsAndNewFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		if b, e := exec.Command("git", args...).CombinedOutput(); e != nil {
			t.Fatalf("git %s: %v", b, e)
		}
	}
	git("init", "-q")
	if err := os.MkdirAll("tests/browser/focus", 0700); err != nil {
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
	git("-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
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
