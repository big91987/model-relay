package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
)

var consoleWidths = [...]int{1280, 1440, 390}

func viewportWorkers(widths []int) int {
	return max(1, min(len(widths), runtime.GOMAXPROCS(0)/4))
}

// Each width owns a process. Several controlled suppliers use package-level
// fixtures, so running those handlers in parallel goroutines would mix evidence.
func quickConsole() error {
	workers := viewportWorkers(consoleWidths[:])
	if workers < 2 {
		return consoleJourney()
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Printf("BROWSER_WORKERS viewport_workers=%d\n", workers)
	return runViewportWorkers(self, consoleWidths[:], workers, "-quick")
}

// A parallel driver must own the entire lifetime of its installation. Forking
// Node while a sibling releases its initialization lock can keep the descriptor
// alive long enough for the sibling's non-blocking reopen to fail.
func runViewportWorkers(self string, widths []int, workers int, mode string, files ...string) error {
	return checkViewports(widths, workers, func(width int) error {
		args := append([]string{mode, "-console-width=" + strconv.Itoa(width)}, files...)
		cmd := exec.Command(self, args...)
		// Keep the parent process group for cancellation and stream progress.
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	})
}

// Wait for every result, including on failure. A later green result cannot
// hide an earlier failing viewport. Report errors in a stable order.
func checkViewports(widths []int, workers int, check func(int) error) error {
	if workers < 1 || len(widths) == 0 {
		return errors.New("a viewport and browser worker are required")
	}
	slots := make(chan struct{}, workers)
	failures := make([]error, len(widths))
	var running sync.WaitGroup
	for i, width := range widths {
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			if err := check(width); err != nil {
				failures[i] = fmt.Errorf("viewport %d: %w", width, err)
			}
		})
	}
	running.Wait()
	return errors.Join(failures...)
}
