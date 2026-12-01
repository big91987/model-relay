package main

import (
	"flag"
	"fmt"
	"io"
	"os"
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
	quick := flag.Bool("quick", false, "run the console smoke journey")
	consoleWidth := flag.Int("console-width", 0, "diagnostic viewport for the console smoke journey")
	flag.Parse()
	if flag.NArg() != 0 || (*consoleWidth != 0 && (!*quick || (*consoleWidth != 390 && *consoleWidth != 1280 && *consoleWidth != 1440))) {
		flag.Usage()
		os.Exit(2)
	}
	if !*quick {
		if err := browserPhase(os.Stdout, "migration", func() error { return migrationJourney() }); err != nil {
			fmt.Fprintln(os.Stderr, "migration browser verification failed:", err)
			os.Exit(1)
		}
	}
	console := func() error { return consoleJourney() }
	if *consoleWidth != 0 {
		console = func() error { return consoleJourneyAtWidth(*consoleWidth) }
	}
	if err := browserPhase(os.Stdout, "console", console); err != nil {
		fmt.Fprintln(os.Stderr, "console browser verification failed:", err)
		os.Exit(1)
	}
	if !*quick {
		if err := browserPhase(os.Stdout, "full-console", func() error { return fullConsoleJourneys() }); err != nil {
			fmt.Fprintln(os.Stderr, "continuous console browser verification failed:", err)
			os.Exit(1)
		}
	}
}
