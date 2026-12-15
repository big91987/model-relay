package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"model-relay/internal/relay"
)

var buildVersion = "dev"

const topLevelHelp = `Model Relay

Usage:
  model-relay <command> [arguments]
  model-relay --help | -h | help
  model-relay --version

Commands:
  version              Print the build version (also: --version)
  init                 Initialize an installation and print the administrator password once
  serve                Run the local gateway service
  backup               Back up an installation
  restore              Restore an installation from a backup
  verify-backup        Verify an offline backup and key without restoring
  upgrade              Upgrade an existing installation
  deployment-contract  Print the deployment contract as JSON
  reset-password       Reset the administrator password from standard input
  help                 Show this help (also: -h, --help)
`

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: model-relay version|init|serve|backup|restore|verify-backup|upgrade|deployment-contract|reset-password (or --version)")
	}
	// Top-level help is a read-only local query: handle it before flag
	// parsing, SQLITE_PATH lookup or any installation access so it works
	// without initialized data or keys.
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		if len(args) != 1 {
			return errors.New("help accepts no arguments")
		}
		fmt.Fprint(os.Stdout, topLevelHelp)
		return nil
	}
	// Version reporting is a read-only local query: handle it before flag
	// parsing, SQLITE_PATH lookup or any installation access so it works
	// without initialized data or keys.
	if args[0] == "version" || args[0] == "--version" {
		if len(args) != 1 {
			return errors.New("version accepts no arguments")
		}
		fmt.Fprintln(os.Stdout, buildVersion)
		return nil
	}
	// verify-backup is a standalone read-only query: it parses only its own
	// flags and never resolves an installation, SQLITE_PATH or key default.
	if args[0] == "verify-backup" {
		return runVerifyBackup(args[1:])
	}
	switch args[0] {
	case "init", "serve", "backup", "restore", "verify-backup", "upgrade", "deployment-contract", "reset-password":
	default:
		// Reject unknown top-level commands before shared flag parsing so
		// flag errors never echo the unknown command or raw argument values.
		return errors.New("unknown command")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	directory := flags.String("data-dir", "data", "installation directory")
	keyFile := flags.String("key-file", "relay.key", "separate encryption key")
	listen := flags.String("listen", "127.0.0.1:5544", "loopback listen authority")
	input := flags.String("input", "", "backup input")
	output := flags.String("output", "", "backup output")
	passwordStdin := flags.Bool("password-stdin", false, "read replacement password from standard input")
	privateAuthorities := flags.String("private-upstream-authorities", "", "explicit comma-separated private upstream host:port allowlist; never loopback or metadata")
	speechRetention := flags.Duration("speech-retention", 24*time.Hour, "audio retention window for generated speech (must be positive)")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	dataDirExplicit := false
	flags.Visit(func(current *flag.Flag) {
		if current.Name == "data-dir" {
			dataDirExplicit = true
		}
	})
	// SQLITE_PATH is read once; a variable that is present but blank must fail
	// instead of silently falling back to the default layout.
	sqlitePath, sqlitePathSet := os.LookupEnv("SQLITE_PATH")
	var configuredPath *string
	if sqlitePathSet {
		configuredPath = &sqlitePath
	}
	resolve := func() (relay.Location, error) {
		return relay.ResolveConfiguredLocation(*directory, *keyFile, configuredPath, dataDirExplicit)
	}
	switch args[0] {
	case "deployment-contract":
		if len(args) != 1 {
			return errors.New("deployment-contract accepts no flags")
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"contract_version": 1, "binary_version": buildVersion, "storage": map[string]any{"sqlite_path": true, "init_schema": relay.CurrentSchema, "serve_schemas": []int{relay.CurrentSchema}, "upgrade_from": []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, "explicit_upgrade": true, "backup_schemas": []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}, "restore_schemas": []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}}})
	case "upgrade":
		location, err := resolve()
		if err != nil {
			return err
		}
		result, err := relay.UpgradeConsoleAt(location, *output)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"binary_version": buildVersion, "result": result.Result, "from_schema": result.FromSchema, "schema": result.Schema})
	case "init":
		location, err := resolve()
		if err != nil {
			return err
		}
		password, err := relay.InitConsoleAt(location)
		if err != nil {
			return err
		}
		fmt.Println("Administrator password (shown once): " + password)
		return nil
	case "reset-password":
		if !*passwordStdin {
			return errors.New("--password-stdin required")
		}
		input, err := io.ReadAll(io.LimitReader(os.Stdin, 1027))
		if err != nil {
			return errors.New("cannot read password input")
		}
		password := strings.TrimSuffix(strings.TrimSuffix(string(input), "\n"), "\r")
		location, err := resolve()
		if err != nil {
			return err
		}
		if err := relay.ResetAdminPasswordAt(location, password); err != nil {
			return err
		}
		fmt.Println("Password reset complete.")
		return nil
	case "backup":
		if *output == "" {
			return errors.New("--output required")
		}
		location, err := resolve()
		if err != nil {
			return err
		}
		return relay.BackupAt(location, *output)
	case "restore":
		if *input == "" {
			return errors.New("--input required")
		}
		location, err := resolve()
		if err != nil {
			return err
		}
		return relay.RestoreAt(location, *input)
	case "serve":
		private := []string{}
		if *privateAuthorities != "" {
			for _, authority := range strings.Split(*privateAuthorities, ",") {
				host, port, err := net.SplitHostPort(authority)
				if err != nil || host == "" || port == "" || strings.TrimSpace(authority) != authority {
					return errors.New("private upstream allowlist requires exact host:port")
				}
				private = append(private, authority)
			}
		}
		host, _, err := net.SplitHostPort(*listen)
		if err != nil {
			return errors.New("invalid listen authority")
		}
		address := net.ParseIP(host)
		if address == nil || !address.IsLoopback() {
			return errors.New("v0.1 requires an explicit loopback address")
		}
		location, err := resolve()
		if err != nil {
			return err
		}
		store, err := relay.OpenAt(location)
		if err != nil {
			return err
		}
		defer store.Close()
		// `serve` accepts exactly the current schema; older installations must
		// run the explicit upgrade (which backs up first) before serving
		// (AC-9.1).
		if store.Schema != relay.CurrentSchema {
			return errors.New("explicit upgrade --data-dir --key-file --output required for this binary")
		}
		listener, err := net.Listen("tcp", *listen)
		if err != nil {
			return errors.New("listen failed; installation retained")
		}
		defer listener.Close()
		root, cancel := context.WithCancel(context.Background())
		defer cancel()
		if *speechRetention <= 0 {
			return errors.New("speech retention must be positive")
		}
		// Private sample bytes live only in this 0700 directory while the upload
		// call runs; a restart clears anything a crash left behind.
		cloneTemp := filepath.Join(filepath.Dir(location.Database), "speech-clone-tmp")
		if location.DataDir != "" {
			cloneTemp = filepath.Join(location.DataDir, "speech-clone-tmp")
		}
		if err := prepareSpeechCloneTempDir(cloneTemp); err != nil {
			return errors.New("speech clone temporary directory could not be prepared")
		}
		relayServer := relay.New(store, relay.Config{Authority: listener.Addr().String(), Version: buildVersion, Policy: relay.Policy{PrivateAuthorities: private}, SpeechRetention: *speechRetention, SpeechCloneTempDir: cloneTemp})
		server := &http.Server{Handler: relayServer, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 * 1024, BaseContext: func(net.Listener) context.Context { return root }}
		// The stop is a defer at the exact start site, so every return path —
		// including a serve error — unwinds the worker before the deferred
		// store close (architecture review round 2: state_ownership).
		// StopVideoWorker cancels the worker's own derived context first, so
		// this one call is the complete teardown.
		relayServer.StartVideoWorker(root)
		defer relayServer.StopVideoWorker()
		relayServer.StartSpeechRetention(root)
		defer relayServer.StopSpeechRetention()
		// Accepted streamed inputs expire after their short TTL; the sweep
		// releases the admission slot even when no browser ever fetched them.
		relayServer.StartSpeechStreams(root)
		defer relayServer.StopSpeechStreams()
		// Background long-text tasks persist across restarts; the worker resumes
		// querying them by their stored provider task id.
		relayServer.StartSpeechAsyncWorker(root)
		defer relayServer.StopSpeechAsyncWorker()
		// Voice-clone creation persists a job before any provider call; the
		// worker resumes uploaded rows and never re-sends an unknown attempt.
		relayServer.StartSpeechCloneWorker(root)
		defer relayServer.StopSpeechCloneWorker()
		// Voice-design creation persists an attempt and its single-use texts before
		// any provider call; the worker consumes them once and never re-sends an
		// unknown attempt.
		relayServer.StartSpeechDesignWorker(root)
		defer relayServer.StopSpeechDesignWorker()
		signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		done := make(chan struct{})
		shutdownDone := make(chan struct{})
		go func() {
			defer close(shutdownDone)
			select {
			case <-signals.Done():
				shutdown, release := context.WithTimeout(context.Background(), 10*time.Second)
				defer release()
				if server.Shutdown(shutdown) != nil {
					cancel()
					server.Close()
				}
			case <-done:
			}
		}()
		fmt.Println("Model Relay listening on http://" + listener.Addr().String() + "/admin/")
		err = server.Serve(listener)
		close(done)
		<-shutdownDone
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	default:
		return errors.New("unknown command")
	}
}

const verifyBackupHelp = `Usage:
  model-relay verify-backup --input <backup> --key-file <key-file>

Validate an offline backup archive and its installation master key without
starting the service, opening an installation, or publishing a restore target.
Both --input and --key-file are required; unknown or extra arguments fail with
invalid_arguments. The command does not read SQLITE_PATH or --data-dir.

On success the command exits 0 and prints one JSON object to stdout:
  {"ok":true,"storage_version":13,"database_bytes":20480}
where storage_version is the manifest storage version and database_bytes is
the number of relay.db bytes extracted from the archive.

On failure the command exits 1 and prints one JSON object to stdout:
  {"ok":false,"error_code":"archive_invalid","message":"..."}
Scripts should check the exit code and the ok field. error_code is one of:
  invalid_arguments      missing --input or --key-file, unknown or extra arguments
  input_unavailable      backup file cannot be opened read-only
  key_unavailable        key file is missing or unreadable
  key_invalid            key file is not exactly 32 bytes
  archive_invalid        archive is truncated, malformed, or has invalid entries
  integrity_mismatch     relay.db checksum does not match manifest.json
  version_unsupported    manifest storage version is not supported
  database_invalid       extracted database cannot be opened or fails validation
  key_mismatch           key does not decrypt the backup's encrypted material
  workspace_failed       private temporary workspace could not be created or used
  cleanup_failed         private temporary workspace could not be removed

Help:
  model-relay verify-backup --help | -h

A passing verify-backup means the backup and key passed the same pre-restore
material checks used by restore. It does not create a restore target and does
not guarantee that target directory, lock, or publish conditions are met.
Diagnostics never print the key, credentials, or database contents.
`

var verifyBackupMessages = map[string]string{
	relay.VerifyReasonInvalidArguments:   "verify-backup requires --input and --key-file",
	relay.VerifyReasonInputUnavailable:   "backup input file is unavailable",
	relay.VerifyReasonKeyUnavailable:     "key file is unavailable",
	relay.VerifyReasonKeyInvalid:         "key file must contain exactly 32 bytes",
	relay.VerifyReasonArchiveInvalid:     "backup archive is malformed or outside allowed bounds",
	relay.VerifyReasonIntegrityMismatch:  "backup database checksum does not match manifest",
	relay.VerifyReasonVersionUnsupported: "backup storage version is not supported",
	relay.VerifyReasonDatabaseInvalid:    "backup database failed validation",
	relay.VerifyReasonKeyMismatch:        "encryption key does not match backup",
	relay.VerifyReasonWorkspaceFailed:    "private temporary workspace is unavailable",
	relay.VerifyReasonCleanupFailed:      "private temporary workspace could not be removed",
}

type verifyBackupSuccess struct {
	OK             bool  `json:"ok"`
	StorageVersion int   `json:"storage_version"`
	DatabaseBytes  int64 `json:"database_bytes"`
}

type verifyBackupFailure struct {
	OK        bool   `json:"ok"`
	ErrorCode string `json:"error_code"`
	Message   string `json:"message"`
}

func verifyBackupFailed(code string) error {
	message, ok := verifyBackupMessages[code]
	if !ok {
		message = verifyBackupMessages[relay.VerifyReasonDatabaseInvalid]
		code = relay.VerifyReasonDatabaseInvalid
	}
	_ = json.NewEncoder(os.Stdout).Encode(verifyBackupFailure{OK: false, ErrorCode: code, Message: message})
	return errors.New(code)
}

func runVerifyBackup(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(os.Stdout, verifyBackupHelp)
		return nil
	}
	flags := flag.NewFlagSet("verify-backup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	input := flags.String("input", "", "backup input")
	keyFile := flags.String("key-file", "", "separate encryption key")
	if err := flags.Parse(args); err != nil {
		return verifyBackupFailed(relay.VerifyReasonInvalidArguments)
	}
	if flags.NArg() != 0 || *input == "" || *keyFile == "" {
		return verifyBackupFailed(relay.VerifyReasonInvalidArguments)
	}
	result, err := relay.VerifyBackup(*input, *keyFile)
	if err != nil {
		code := relay.VerifyReasonDatabaseInvalid
		var verifyErr *relay.BackupVerifyError
		if errors.As(err, &verifyErr) {
			code = verifyErr.Code()
		}
		return verifyBackupFailed(code)
	}
	if err := json.NewEncoder(os.Stdout).Encode(verifyBackupSuccess{OK: true, StorageVersion: result.StorageVersion, DatabaseBytes: result.DatabaseBytes}); err != nil {
		return errors.New("verify-backup output failed")
	}
	return nil
}

// prepareSpeechCloneTempDir is the startup component's owner of the private
// sample directory: it creates a 0700 directory and clears anything a crash
// left behind before the relay server is built. The relay module only consumes
// the configured location (architecture review: dependency_direction).
func prepareSpeechCloneTempDir(directory string) error {
	if directory == "" {
		return errors.New("speech clone temporary directory is required")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(directory, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	syscall.Umask(0077)
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Model Relay operation failed:", err)
		os.Exit(1)
	}
}
