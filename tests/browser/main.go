package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	quick := flag.Bool("quick", false, "run the console smoke journey")
	consoleWidth := flag.Int("console-width", 0, "diagnostic viewport for the console smoke journey")
	flag.Parse()
	if *focus && !*quick && *consoleWidth == 0 {
		if err := browserPhase(os.Stdout, "focused", func() error {
			files := flag.Args()
			if len(files) == 0 {
				var err error
				files, err = editedJourneys()
				if err != nil {
					return err
				}
			}
			return runFocused(files)
		}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *focus || flag.NArg() != 0 || (*consoleWidth != 0 && (!*quick || (*consoleWidth != 390 && *consoleWidth != 1280 && *consoleWidth != 1440))) {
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
			if err := browserPhase(os.Stdout, "focused", func() error { return runFocused(files) }); err != nil {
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
