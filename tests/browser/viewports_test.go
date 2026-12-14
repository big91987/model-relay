package main

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestWidthsIndependentAndFailuresRetained(t *testing.T) {
	var mu sync.Mutex
	counts := map[int]int{}
	active, high := 0, 0
	ready := make(chan struct{})
	stop1 := errors.New("first assertion")
	stop2 := errors.New("second assertion")
	err := checkViewports(consoleWidths[:], 2, func(w int) error {
		mu.Lock()
		counts[w]++
		active++
		if active > high {
			high = active
			if high == 2 {
				close(ready)
			}
		}
		mu.Unlock()
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			return errors.New("no concurrent progress")
		}
		mu.Lock()
		active--
		mu.Unlock()
		switch w {
		case 1280:
			return stop1
		case 390:
			return stop2
		}
		return nil
	})
	if high != 2 || active != 0 || len(counts) != 3 || counts[1280] != 1 || counts[1440] != 1 || counts[390] != 1 {
		t.Fatalf("high=%d active=%d visits=%v", high, active, counts)
	}
	if !errors.Is(err, stop1) || !errors.Is(err, stop2) {
		t.Fatalf("lost failing viewport: %v", err)
	}
}

func TestWidthsCanRunOnSingleWorker(t *testing.T) {
	var seen []int
	if err := checkViewports(consoleWidths[:], 1, func(w int) error { seen = append(seen, w); return nil }); err != nil || len(seen) != 3 || seen[0] != 1280 || seen[1] != 1440 || seen[2] != 390 {
		t.Fatalf("viewports=%v result=%v", seen, err)
	}
}

func TestFocusedWidthsKeepNarrowFailure(t *testing.T) {
	narrow := errors.New("missing control")
	var mu sync.Mutex
	seen := map[int]int{}
	err := checkViewports([]int{1280, 390}, 2, func(width int) error {
		mu.Lock()
		defer mu.Unlock()
		seen[width]++
		if width == 390 {
			return narrow
		}
		return nil
	})
	if !errors.Is(err, narrow) || len(seen) != 2 || seen[1280] != 1 || seen[390] != 1 {
		t.Fatalf("visits=%v error=%v", seen, err)
	}
}
