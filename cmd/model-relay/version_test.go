package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildCLIBinary(t *testing.T, ldflags string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "model-relay")
	args := []string{"build"}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	args = append(args, "-o", binary, ".")
	build := exec.Command("go", args...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("CLI build failed: %v %s", err, output)
	}
	return binary
}

func cliEnvironment(extra []string) []string {
	environment := make([]string, 0, len(os.Environ())+len(extra))
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "SQLITE_PATH=") {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, extra...)
}

type cliResult struct {
	stdout string
	stderr string
	err    error
}

func runCLI(binary, directory string, environment []string, args ...string) cliResult {
	command := exec.Command(binary, args...)
	command.Dir = directory
	command.Env = cliEnvironment(environment)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return cliResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func requireNonZeroExit(t *testing.T, result cliResult, context string) {
	t.Helper()
	var exitErr *exec.ExitError
	if !errors.As(result.err, &exitErr) || exitErr.ExitCode() == 0 {
		t.Fatalf("%s: expected non-zero exit, got err=%v stdout=%q stderr=%q", context, result.err, result.stdout, result.stderr)
	}
}

func requireEmptyDirectory(t *testing.T, directory, context string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("%s: read directory: %v", context, err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s: created %d filesystem entries", context, len(entries))
	}
}

func TestVersionCLIEntriesAndContractAgreement(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		ldflags string
		want    string
	}{
		{name: "default build reports dev", want: "dev"},
		{name: "injected build reports injected value", ldflags: "-X main.buildVersion=9.9.9-test", want: "9.9.9-test"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			binary := buildCLIBinary(t, testCase.ldflags)
			workspace := t.TempDir()
			for _, entry := range []string{"version", "--version"} {
				result := runCLI(binary, workspace, nil, entry)
				if result.err != nil {
					t.Fatalf("%s failed: %v stderr=%q", entry, result.err, result.stderr)
				}
				if result.stdout != testCase.want+"\n" {
					t.Fatalf("%s stdout = %q, want %q", entry, result.stdout, testCase.want+"\n")
				}
				if result.stderr != "" {
					t.Fatalf("%s stderr = %q, want empty", entry, result.stderr)
				}
			}
			contract := runCLI(binary, workspace, nil, "deployment-contract")
			if contract.err != nil {
				t.Fatalf("deployment-contract failed: %v stderr=%q", contract.err, contract.stderr)
			}
			if contract.stderr != "" {
				t.Fatalf("deployment-contract stderr = %q, want empty", contract.stderr)
			}
			var decoded map[string]any
			decoder := json.NewDecoder(strings.NewReader(contract.stdout))
			if err := decoder.Decode(&decoded); err != nil {
				t.Fatalf("deployment-contract is not JSON: %v %q", err, contract.stdout)
			}
			var trailing json.RawMessage
			if err := decoder.Decode(&trailing); err != io.EOF {
				t.Fatalf("deployment-contract returned more than one JSON value: %q", contract.stdout)
			}
			if decoded["contract_version"] != float64(1) || decoded["binary_version"] != testCase.want {
				t.Fatalf("deployment-contract version mismatch: %v", decoded)
			}
			storage, ok := decoded["storage"].(map[string]any)
			if !ok || storage["sqlite_path"] != true || storage["explicit_upgrade"] != true {
				t.Fatalf("deployment-contract storage fields changed: %v", decoded["storage"])
			}
			requireEmptyDirectory(t, workspace, "version and deployment-contract")
		})
	}
}

func TestVersionCLIIndependentOfLocalState(t *testing.T) {
	binary := buildCLIBinary(t, "")
	for _, entry := range []string{"version", "--version"} {
		for _, testCase := range []struct {
			name        string
			environment []string
			readOnly    bool
		}{
			{name: "invalid SQLITE_PATH", environment: []string{"SQLITE_PATH=/nonexistent/model-relay-sentinel/relay.db"}},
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
				if result.err != nil || result.stdout != "dev\n" || result.stderr != "" {
					t.Fatalf("%s failed: err=%v stdout=%q stderr=%q", entry, result.err, result.stdout, result.stderr)
				}
				requireEmptyDirectory(t, workspace, entry)
			})
		}
	}
}

func TestVersionCLIRejectsExtraArguments(t *testing.T) {
	binary := buildCLIBinary(t, "")
	sentinel := "/nonexistent/version-secret-sentinel"
	for _, args := range [][]string{
		{"version", "extra"},
		{"version", "--unknown"},
		{"version", "--help"},
		{"version", "--data-dir", sentinel},
		{"version", "--key-file", sentinel},
		{"version", "--data-dir=" + sentinel},
		{"--version", "extra"},
		{"--version", "--unknown"},
		{"--version", "--help"},
		{"--version", "--data-dir", sentinel},
		{"--version", "--key-file", sentinel},
		{"--version", "--data-dir=" + sentinel},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			workspace := t.TempDir()
			result := runCLI(binary, workspace, nil, args...)
			requireNonZeroExit(t, result, strings.Join(args, " "))
			if result.stdout != "" {
				t.Fatalf("failed version command wrote stdout %q", result.stdout)
			}
			if !strings.Contains(result.stderr, "version accepts no arguments") {
				t.Fatalf("failed version command reported %q, want the fixed argument error", result.stderr)
			}
			if strings.Contains(result.stderr, sentinel) {
				t.Fatalf("error message leaked argument value: %q", result.stderr)
			}
			requireEmptyDirectory(t, workspace, strings.Join(args, " "))
		})
	}
	for _, args := range [][]string{{"-version"}, {"--version=true"}} {
		t.Run("not a version entry: "+strings.Join(args, " "), func(t *testing.T) {
			workspace := t.TempDir()
			result := runCLI(binary, workspace, nil, args...)
			requireNonZeroExit(t, result, strings.Join(args, " "))
			if result.stdout != "" {
				t.Fatalf("unsupported entry wrote stdout %q", result.stdout)
			}
			requireEmptyDirectory(t, workspace, strings.Join(args, " "))
		})
	}
}

func TestCLIUsageAdvertisesVersion(t *testing.T) {
	binary := buildCLIBinary(t, "")
	workspace := t.TempDir()
	result := runCLI(binary, workspace, nil)
	requireNonZeroExit(t, result, "no arguments")
	if result.stdout != "" {
		t.Fatalf("usage failure wrote stdout %q", result.stdout)
	}
	if !strings.Contains(result.stderr, "version") || !strings.Contains(result.stderr, "--version") {
		t.Fatalf("usage does not advertise version and --version: %q", result.stderr)
	}
	requireEmptyDirectory(t, workspace, "usage")
	contract := runCLI(binary, workspace, nil, "deployment-contract", "extra")
	requireNonZeroExit(t, contract, "deployment-contract extra")
	if contract.stdout != "" {
		t.Fatalf("rejected deployment-contract wrote stdout %q", contract.stdout)
	}
}
