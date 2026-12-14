package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"

	"model-relay/internal/relay"
)

var focusFile = regexp.MustCompile("^tests/browser/focus/[a-zA-Z0-9_-]+[.]mjs$")

// The Agent tool has a fixed command. Only the project's checked-in or
// newly written journey modules are selectable, never an arbitrary command.
func editedJourneys() ([]string, error) {
	files := map[string]bool{}
	for _, args := range [][]string{
		{"diff", "--name-only", "--diff-filter=AM", "-z", "HEAD", "--", "tests/browser/focus/"},
		{"ls-files", "--others", "--exclude-standard", "-z", "--", "tests/browser/focus/"},
	} {
		out, err := exec.Command("git", args...).Output()
		if err != nil {
			return nil, fmt.Errorf("select browser journeys: %w", err)
		}
		for _, name := range bytes.Split(out, []byte{0}) {
			if len(name) > 0 {
				files[string(name)] = true
			}
		}
	}
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, errors.New("no new or changed tests/browser/focus/<page>.mjs journey")
	}
	return names, nil
}

func runFocused(files []string) error {
	if len(files) == 0 {
		return errors.New("no focused browser journeys selected")
	}
	var failures error
	for _, file := range files {
		if !focusFile.MatchString(file) {
			return fmt.Errorf("invalid focused journey path %q", file)
		}
		for dir := file; dir != "."; dir = filepath.Dir(dir) {
			info, err := os.Lstat(dir)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 || dir == file && !info.Mode().IsRegular() {
				return fmt.Errorf("not a regular project journey: %s", file)
			}
		}
		// Each call owns its SQLite installation, loopback service, and browser.
		// Keep files sequential so the worker limit applies across all journeys.
		widths := []int{1280, 390}
		if err := checkViewports(widths, viewportWorkers(widths), func(width int) error {
			return runFocusedPage(file, width)
		}); err != nil {
			failures = errors.Join(failures, fmt.Errorf("focused journey %s: %w", file, err))
		}
	}
	return failures
}

func runFocusedPage(file string, width int) (err error) {
	root, err := os.MkdirTemp("", "relay-focus-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()
	location, err := relay.ResolveLocation("data", filepath.Join(root, "relay.key"), filepath.Join(root, "relay.db"), false)
	if err != nil {
		return err
	}
	password, err := relay.InitConsoleAt(location)
	if err != nil {
		return err
	}
	ui, err := startConsoleUI(location, "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, ui.stop()) }()
	cmd := exec.Command("node", "tests/browser/focused.mjs", file, fmt.Sprint(width))
	cmd.Env = append(os.Environ(), "RELAY_CONSOLE_ORIGIN="+ui.origin, "RELAY_CONSOLE_PASSWORD="+password)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
