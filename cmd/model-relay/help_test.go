package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const expectedTopLevelHelp = `Model Relay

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

var topLevelHelpEntries = []string{"--help", "-h", "help"}

func TestTopLevelHelpEntriesAgree(t *testing.T) {
	binary := buildCLIBinary(t, "")
	if !strings.HasSuffix(expectedTopLevelHelp, "\n") || strings.HasSuffix(expectedTopLevelHelp, "\n\n") {
		t.Fatalf("expected help text must end with a single newline")
	}
	workspace := t.TempDir()
	for _, entry := range topLevelHelpEntries {
		result := runCLI(binary, workspace, nil, entry)
		if result.err != nil {
			t.Fatalf("%s failed: %v stderr=%q", entry, result.err, result.stderr)
		}
		if result.stderr != "" {
			t.Fatalf("%s stderr = %q, want empty", entry, result.stderr)
		}
		if result.stdout != expectedTopLevelHelp {
			t.Fatalf("%s stdout = %q, want %q", entry, result.stdout, expectedTopLevelHelp)
		}
	}
	commandIndex := strings.Index(expectedTopLevelHelp, "Commands:\n")
	if commandIndex < 0 {
		t.Fatalf("help text has no Commands section")
	}
	commandsBlock := expectedTopLevelHelp[commandIndex:]
	for _, command := range []string{
		"version", "init", "serve", "backup", "restore", "verify-backup", "upgrade",
		"deployment-contract", "reset-password", "help",
	} {
		if !strings.Contains(commandsBlock, "\n  "+command+" ") {
			t.Fatalf("help text does not list command %q", command)
		}
	}
	if !strings.Contains(commandsBlock, "--version") {
		t.Fatalf("help text does not advertise --version")
	}
	requireEmptyDirectory(t, workspace, "top-level help")
}

func TestTopLevelHelpIndependentOfLocalState(t *testing.T) {
	binary := buildCLIBinary(t, "")
	sentinel := "/nonexistent/help-secret-sentinel/relay.db"
	for _, entry := range topLevelHelpEntries {
		for _, testCase := range []struct {
			name        string
			environment []string
			readOnly    bool
		}{
			{name: "invalid SQLITE_PATH", environment: []string{"SQLITE_PATH=" + sentinel}},
			{name: "blank SQLITE_PATH", environment: []string{"SQLITE_PATH="}},
			{name: "read-only empty workspace", readOnly: true},
		} {
			t.Run(entry+"/"+testCase.name, func(t *testing.T) {
				workspace := t.TempDir()
				if testCase.readOnly {
					if err := os.Chmod(workspace, 0500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { os.Chmod(workspace, 0700) })
				}
				result := runCLI(binary, workspace, testCase.environment, entry)
				if result.err != nil || result.stdout != expectedTopLevelHelp || result.stderr != "" {
					t.Fatalf("%s failed: err=%v stdout=%q stderr=%q", entry, result.err, result.stdout, result.stderr)
				}
				if strings.Contains(result.stdout+result.stderr, sentinel) {
					t.Fatalf("%s leaked SQLITE_PATH sentinel in output", entry)
				}
				requireEmptyDirectory(t, workspace, entry)
			})
		}
	}

	t.Run("existing sentinel installation untouched", func(t *testing.T) {
		workspace := t.TempDir()
		dataDir := filepath.Join(workspace, "data")
		if err := os.Mkdir(dataDir, 0700); err != nil {
			t.Fatal(err)
		}
		databaseFile := filepath.Join(dataDir, "relay.db")
		keyFile := filepath.Join(workspace, "relay.key")
		if err := os.WriteFile(databaseFile, []byte("sentinel-database"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keyFile, []byte("sentinel-key"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, entry := range topLevelHelpEntries {
			result := runCLI(binary, workspace, []string{"SQLITE_PATH=" + databaseFile}, entry)
			if result.err != nil || result.stdout != expectedTopLevelHelp || result.stderr != "" {
				t.Fatalf("%s failed: err=%v stdout=%q stderr=%q", entry, result.err, result.stdout, result.stderr)
			}
			if strings.Contains(result.stdout+result.stderr, "sentinel") {
				t.Fatalf("%s leaked local state into output", entry)
			}
		}
		if contents, err := os.ReadFile(databaseFile); err != nil || string(contents) != "sentinel-database" {
			t.Fatalf("database sentinel changed: err=%v contents=%q", err, contents)
		}
		if contents, err := os.ReadFile(keyFile); err != nil || string(contents) != "sentinel-key" {
			t.Fatalf("key sentinel changed: err=%v contents=%q", err, contents)
		}
		entries, err := os.ReadDir(workspace)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 {
			t.Fatalf("workspace gained entries during help: %v", entries)
		}
		entries, err = os.ReadDir(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "relay.db" {
			t.Fatalf("sentinel data dir changed during help: %v", entries)
		}
	})
}

func TestTopLevelHelpRejectsExtraArguments(t *testing.T) {
	binary := buildCLIBinary(t, "")
	sentinel := "/nonexistent/help-argument-secret-sentinel"
	envSentinel := "/nonexistent/help-env-secret-sentinel/relay.db"
	for _, args := range [][]string{
		{"--help", "extra"},
		{"-h", "extra"},
		{"help", "extra"},
		{"help", "init"},
		{"help", "--version"},
		{"--help", "--version"},
		{"--help", "--data-dir", sentinel},
		{"-h", "--key-file", sentinel},
		{"help", "--key-file", sentinel},
		{"help", "--data-dir=" + sentinel},
		{"help", "--unknown=" + sentinel},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			workspace := t.TempDir()
			result := runCLI(binary, workspace, []string{"SQLITE_PATH=" + envSentinel}, args...)
			requireNonZeroExit(t, result, strings.Join(args, " "))
			if result.stdout != "" {
				t.Fatalf("rejected help command wrote stdout %q", result.stdout)
			}
			if !strings.Contains(result.stderr, "help accepts no arguments") {
				t.Fatalf("rejected help command reported %q, want help accepts no arguments", result.stderr)
			}
			if strings.Contains(result.stderr, sentinel) || strings.Contains(result.stderr, envSentinel) {
				t.Fatalf("error message leaked argument or environment value: %q", result.stderr)
			}
			requireEmptyDirectory(t, workspace, strings.Join(args, " "))
		})
	}
}

func TestTopLevelUnknownCommandDoesNotEchoArguments(t *testing.T) {
	binary := buildCLIBinary(t, "")
	sentinel := "/nonexistent/unknown-secret-sentinel"
	envSentinel := "/nonexistent/unknown-env-secret-sentinel/relay.db"
	for _, args := range [][]string{
		{"unknown-command"},
		{"unknown-command", sentinel},
		{"unknown-command", "--data-dir", sentinel},
		{"-help"},
		{"--h"},
		{"--help=true"},
		{"help=true"},
		{"--data-dir", sentinel},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			workspace := t.TempDir()
			result := runCLI(binary, workspace, []string{"SQLITE_PATH=" + envSentinel}, args...)
			requireNonZeroExit(t, result, strings.Join(args, " "))
			if result.stdout != "" {
				t.Fatalf("unknown command wrote stdout %q", result.stdout)
			}
			if !strings.Contains(result.stderr, "unknown command") {
				t.Fatalf("unknown command reported %q, want unknown command", result.stderr)
			}
			if strings.Contains(result.stderr, "unknown-command") ||
				strings.Contains(result.stderr, sentinel) ||
				strings.Contains(result.stderr, envSentinel) ||
				strings.Contains(result.stderr, "help=true") {
				t.Fatalf("error message leaked command or argument value: %q", result.stderr)
			}
			requireEmptyDirectory(t, workspace, strings.Join(args, " "))
		})
	}
}
