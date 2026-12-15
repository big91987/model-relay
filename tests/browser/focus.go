package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"model-relay/internal/relay"
)

var focusFile = regexp.MustCompile("^tests/browser/focus/[a-zA-Z0-9_-]+[.]mjs$")

// The Agent tool has a fixed command. Only the project's checked-in or
// newly written journey modules are selectable, never an arbitrary command.
func editedJourneys() ([]string, error) {
	cmd := exec.Command("node", "tests/browser/focus-plan.mjs")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("select browser journeys: %w", err)
	}
	var plan struct {
		Base  string
		Files []string
	}
	if err := json.Unmarshal(out, &plan); err != nil {
		return nil, fmt.Errorf("read browser selection: %w", err)
	}
	fmt.Println("FOCUS_BASE", plan.Base)
	return plan.Files, nil
}

func runFocused(files []string, widths []int) error {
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
		// Keep files sequential so the same worker cap covers all journeys.
		workers := viewportWorkers(widths)
		var err error
		if workers > 1 {
			self, pathErr := os.Executable()
			if pathErr != nil {
				return pathErr
			}
			err = runViewportWorkers(self, widths, workers, "-focus", file)
		} else {
			err = checkViewports(widths, workers, func(width int) error {
				return runFocusedPage(file, width)
			})
		}
		if err != nil {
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
	// Isolated controlled loopback chat upstream for this journey viewport:
	// explicitly a test fixture, admitted only through TestAuthority and never
	// available to the shipped binary's operator defaults.
	upstream, err := startFocusUpstream()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, upstream.close()) }()
	ui, err := startConsoleUI(location, upstream.address)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, ui.stop()) }()
	cmd := exec.Command("node", "tests/browser/focused.mjs", file, fmt.Sprint(width))
	cmd.Env = append(os.Environ(),
		"RELAY_CONSOLE_ORIGIN="+ui.origin,
		"RELAY_CONSOLE_PASSWORD="+password,
		"RELAY_CONSOLE_SEED_TOKEN="+ui.seedToken,
		"RELAY_FOCUS_UPSTREAM="+upstream.url,
	)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
