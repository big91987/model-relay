package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func browserPhase(output io.Writer, name string, action func() error) error {
	started := time.Now()
	fmt.Fprintf(output, "BROWSER_PHASE name=%s state=start utc=%s\n", name, started.UTC().Format(time.RFC3339Nano))
	err := action()
	fmt.Fprintf(output, "BROWSER_PHASE name=%s state=end utc=%s elapsed_ms=%d ok=%t\n", name, time.Now().UTC().Format(time.RFC3339Nano), time.Since(started).Milliseconds(), err == nil)
	return err
}

func main() {
	focus := flag.Bool("focus", false, "run only the selected page journeys against isolated installations")
	allWidths := flag.Bool("all-widths", false, "exercise focused journeys at all console widths")
	quick := flag.Bool("quick", false, "run the console smoke journey")
	consoleWidth := flag.Int("console-width", 0, "diagnostic viewport for the console smoke journey")
	flag.Parse()
	if *consoleWidth != 0 && !slices.Contains(consoleWidths[:], *consoleWidth) {
		flag.Usage()
		os.Exit(2)
	}
	if *focus && !*quick && (*consoleWidth == 0 || (!*allWidths && flag.NArg() == 1)) {
		phase := "focused"
		if *consoleWidth != 0 {
			phase = fmt.Sprintf("focused-%d", *consoleWidth)
		}
		if err := browserPhase(os.Stdout, phase, func() error {
			files := flag.Args()
			if len(files) == 0 {
				var err error
				files, err = editedJourneys()
				if err != nil {
					return err
				}
			}
			widths := []int{1280, 390}
			if *allWidths {
				widths = consoleWidths[:]
			} else if *consoleWidth != 0 {
				widths = []int{*consoleWidth}
			}
			return runFocused(files, widths)
		}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *focus || *allWidths || flag.NArg() != 0 || (*consoleWidth != 0 && !*quick) {
		flag.Usage()
		os.Exit(2)
	}
	if !*quick {
		if err := browserPhase(os.Stdout, "migration", func() error { return migrationJourney() }); err != nil {
			fmt.Fprintln(os.Stderr, "migration browser verification failed:", err)
			os.Exit(1)
		}
	}
	console, phase := consoleJourney, "console"
	if *consoleWidth != 0 {
		phase = fmt.Sprintf("console-%d", *consoleWidth)
		console = func() error { return consoleJourneyAtWidth(*consoleWidth) }
	} else if *quick {
		console = quickConsole
	}
	if err := browserPhase(os.Stdout, phase, console); err != nil {
		fmt.Fprintln(os.Stderr, "console browser verification failed:", err)
		os.Exit(1)
	}
	if !*quick {
		files, err := filepath.Glob("tests/browser/focus/*.mjs")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if len(files) > 0 {
			if err := browserPhase(os.Stdout, "focused", func() error { return runFocused(files, []int{1280, 390}) }); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if err := browserPhase(os.Stdout, "full-console", func() error { return fullConsoleJourneys() }); err != nil {
			fmt.Fprintln(os.Stderr, "continuous console browser verification failed:", err)
			os.Exit(1)
		}
	}
}
