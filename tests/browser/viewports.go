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

// Each width owns a process. Several controlled suppliers use package-level
// fixtures, so running those handlers in parallel goroutines would mix evidence.
func quickConsole() error {
	workers := min(len(consoleWidths), runtime.GOMAXPROCS(0)/4)
	if workers < 2 {
		return consoleJourney()
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Printf("BROWSER_WORKERS viewport_workers=%d\n", workers)
	return checkViewports(workers, func(width int) error {
		cmd := exec.Command(self, "-quick", "-console-width="+strconv.Itoa(width))
		// Keep the parent process group for cancellation and stream progress.
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	})
}

// Wait for every result, including on failure. A later green result cannot
// hide an earlier failing viewport. Report errors in a stable order.
func checkViewports(workers int, check func(int) error) error {
	if workers < 1 {
		return errors.New("at least one browser worker is required")
	}
	slots := make(chan struct{}, workers)
	failures := make([]error, len(consoleWidths))
	var running sync.WaitGroup
	for i, width := range consoleWidths {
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
