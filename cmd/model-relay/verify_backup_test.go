package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type verifyCLIFixture struct {
	binary   string
	archive  string
	keyFile  string
	password string
	version  int
	database []byte
}

func prepareVerifyCLIFixture(t *testing.T) verifyCLIFixture {
	t.Helper()
	binary := buildCLIBinary(t, "")
	root := t.TempDir()
	dataDir := filepath.Join(root, "install", "data")
	keyFile := filepath.Join(root, "install", "relay.key")
	initResult := runCLI(binary, root, nil, "init", "--data-dir", dataDir, "--key-file", keyFile)
	if initResult.err != nil {
		t.Fatalf("CLI init failed: %v stdout=%q stderr=%q", initResult.err, initResult.stdout, initResult.stderr)
	}
	const prefix = "Administrator password (shown once): "
	if !strings.HasPrefix(initResult.stdout, prefix) {
		t.Fatalf("unexpected init stdout %q", initResult.stdout)
	}
	password := strings.TrimSpace(strings.TrimPrefix(initResult.stdout, prefix))
	archive := filepath.Join(root, "backup.tar")
	backupResult := runCLI(binary, root, nil, "backup", "--data-dir", dataDir, "--key-file", keyFile, "--output", archive)
	if backupResult.err != nil {
		t.Fatalf("CLI backup failed: %v stdout=%q stderr=%q", backupResult.err, backupResult.stdout, backupResult.stderr)
	}
	version, database := readVerifyArchiveMaterial(t, archive)
	if len(database) == 0 {
		t.Fatal("real CLI backup produced an empty database")
	}
	return verifyCLIFixture{binary: binary, archive: archive, keyFile: keyFile, password: password, version: version, database: database}
}

func readVerifyArchiveMaterial(t *testing.T, archive string) (int, []byte) {
	t.Helper()
	source, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	reader := tar.NewReader(source)
	var version int
	var database []byte
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		switch header.Name {
		case "manifest.json":
			var metadata struct {
				Version int    `json:"version"`
				SHA256  string `json:"sha256"`
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				t.Fatal(err)
			}
			version = metadata.Version
		case "relay.db":
			database = data
		}
	}
	if version == 0 || database == nil {
		t.Fatal("backup archive missing manifest or database")
	}
	return version, database
}

func writeVerifyCLIArchive(t *testing.T, path string, version int, sha string, database []byte, extraName string, extraData []byte) {
	t.Helper()
	metadata, err := json.Marshal(struct {
		Version int    `json:"version"`
		SHA256  string `json:"sha256"`
	}{Version: version, SHA256: sha})
	if err != nil {
		t.Fatal(err)
	}
	destination, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	writer := tar.NewWriter(destination)
	writeEntry := func(name string, data []byte) {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("manifest.json", metadata)
	writeEntry("relay.db", database)
	if extraName != "" {
		writeEntry(extraName, extraData)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := destination.Close(); err != nil {
		t.Fatal(err)
	}
}

func verifyCLIEnviron(extra ...string) []string {
	base := cliEnvironment(nil)
	filtered := make([]string, 0, len(base)+len(extra))
	for _, entry := range base {
		if strings.HasPrefix(entry, "TMPDIR=") {
			continue
		}
		filtered = append(filtered, entry)
	}
	return append(filtered, extra...)
}

func runVerifyCLI(binary, directory string, environment []string, args ...string) cliResult {
	command := exec.Command(binary, args...)
	command.Dir = directory
	command.Env = verifyCLIEnviron(environment...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return cliResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func requireCLIExit(t *testing.T, result cliResult, want int, context string) {
	t.Helper()
	var exitErr *exec.ExitError
	if want == 0 {
		if result.err != nil {
			t.Fatalf("%s: expected exit 0, err=%v stdout=%q stderr=%q", context, result.err, result.stdout, result.stderr)
		}
		return
	}
	if !errors.As(result.err, &exitErr) || exitErr.ExitCode() != want {
		t.Fatalf("%s: expected exit %d, err=%v stdout=%q stderr=%q", context, want, result.err, result.stdout, result.stderr)
	}
}

func decodeSingleJSON(t *testing.T, stdout, context string) map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" || strings.Contains(trimmed, "\n") {
		t.Fatalf("%s: stdout must be one JSON line, got %q", context, stdout)
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		t.Fatalf("%s: stdout is not JSON: %v (%q)", context, err, stdout)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		t.Fatalf("%s: stdout has trailing content: %q", context, stdout)
	}
	return object
}

func snapshotVerifyTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entry := info.Mode().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			entry += ":" + hex.EncodeToString(sum[:])
		}
		snapshot[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func prepareVerifyCase(t *testing.T, fixture verifyCLIFixture) (caseRoot, input, key, tmpDir, workDir, sentinelDB string) {
	t.Helper()
	caseRoot = t.TempDir()
	input = filepath.Join(caseRoot, "input", "backup.tar")
	key = filepath.Join(caseRoot, "keys", "relay.key")
	if err := os.MkdirAll(filepath.Dir(input), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(key), 0700); err != nil {
		t.Fatal(err)
	}
	archiveBytes, err := os.ReadFile(fixture.archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, archiveBytes, 0644); err != nil {
		t.Fatal(err)
	}
	keyBytes, err := os.ReadFile(fixture.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, keyBytes, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(input, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	tmpDir = filepath.Join(caseRoot, "tmpdir")
	if err := os.Mkdir(tmpDir, 0700); err != nil {
		t.Fatal(err)
	}
	workDir = filepath.Join(caseRoot, "work")
	sentinelData := filepath.Join(workDir, "data")
	if err := os.MkdirAll(sentinelData, 0700); err != nil {
		t.Fatal(err)
	}
	sentinelDB = filepath.Join(caseRoot, "external", "relay.db")
	if err := os.MkdirAll(filepath.Dir(sentinelDB), 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(sentinelData, "relay.db"):      "sentinel-database",
		filepath.Join(sentinelData, "relay.db.lock"): "sentinel-lock",
		filepath.Join(sentinelData, ".lock"):         "sentinel-dotlock",
		sentinelDB:                                   "sentinel-external-database",
		sentinelDB + ".lock":                         "sentinel-external-lock",
	} {
		if err := os.WriteFile(path, []byte(content), 0640); err != nil {
			t.Fatal(err)
		}
	}
	return caseRoot, input, key, tmpDir, workDir, sentinelDB
}

func requireVerifyOutputSafe(t *testing.T, result cliResult, secrets ...string) {
	t.Helper()
	combined := result.stdout + result.stderr
	for _, secret := range secrets {
		if secret != "" && strings.Contains(combined, secret) {
			t.Fatalf("output leaked sensitive sentinel %q: stdout=%q stderr=%q", secret, result.stdout, result.stderr)
		}
	}
}

func TestVerifyBackupCLIHelp(t *testing.T) {
	binary := buildCLIBinary(t, "")
	for _, entry := range []string{"--help", "-h"} {
		workspace := t.TempDir()
		tmpDir := filepath.Join(t.TempDir(), "tmpdir")
		if err := os.Mkdir(tmpDir, 0700); err != nil {
			t.Fatal(err)
		}
		sentinel := "/nonexistent/verify-help-secret/relay.db"
		result := runVerifyCLI(binary, workspace, []string{
			"SQLITE_PATH=" + sentinel,
			"TMPDIR=" + tmpDir,
		}, "verify-backup", entry)
		requireCLIExit(t, result, 0, "verify-backup "+entry)
		if result.stderr != "" {
			t.Fatalf("verify-backup %s stderr = %q, want empty", entry, result.stderr)
		}
		if result.stdout != verifyBackupHelp {
			t.Fatalf("verify-backup %s output mismatch", entry)
		}
		if strings.HasPrefix(strings.TrimSpace(result.stdout), "{") {
			t.Fatalf("verify-backup %s help must not print JSON", entry)
		}
		for _, required := range []string{
			"verify-backup --input <backup> --key-file <key-file>",
			"storage_version", "database_bytes", "exits 0", "exits 1", "error_code",
			"invalid_arguments", "input_unavailable", "key_unavailable", "key_invalid",
			"archive_invalid", "integrity_mismatch", "version_unsupported",
			"database_invalid", "key_mismatch", "workspace_failed", "cleanup_failed",
			"pre-restore", "does not create a restore target",
		} {
			if !strings.Contains(result.stdout, required) {
				t.Fatalf("verify-backup help missing %q", required)
			}
		}
		if strings.Contains(result.stdout, sentinel) {
			t.Fatal("verify-backup help leaked SQLITE_PATH")
		}
		requireEmptyDirectory(t, workspace, "verify-backup help")
		requireEmptyDirectory(t, tmpDir, "verify-backup help")
	}
}

func TestVerifyBackupCLIArgumentErrors(t *testing.T) {
	fixture := prepareVerifyCLIFixture(t)
	sentinelArgument := "/nonexistent/verify-argument-secret.tar"
	// Valid paths that would succeed if parsing accepted them.
	validInput := fixture.archive
	for _, args := range [][]string{
		{},
		{"--input", validInput},
		{"--key-file", fixture.keyFile},
		{"--input", validInput, "--key-file", fixture.keyFile, "extra"},
		{"--input", validInput, "--key-file", fixture.keyFile, "--data-dir", sentinelArgument},
		{"--input", validInput, "--key-file", fixture.keyFile, "--listen", "127.0.0.1:1"},
		{"--input"},
		{"--input", validInput, "--key-file", fixture.keyFile, "--help"},
		{"--unknown=" + sentinelArgument, "--input", validInput, "--key-file", fixture.keyFile},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			caseRoot, _, _, tmpDir, workDir, sentinelDB := prepareVerifyCase(t, fixture)
			before := snapshotVerifyTree(t, caseRoot)
			result := runVerifyCLI(fixture.binary, workDir, []string{
				"SQLITE_PATH=" + sentinelDB,
				"TMPDIR=" + tmpDir,
			}, append([]string{"verify-backup"}, args...)...)
			requireCLIExit(t, result, 1, "verify-backup "+strings.Join(args, " "))
			object := decodeSingleJSON(t, result.stdout, "verify-backup "+strings.Join(args, " "))
			if object["ok"] != false || object["error_code"] != "invalid_arguments" {
				t.Fatalf("unexpected failure JSON: %v", object)
			}
			if message, _ := object["message"].(string); message == "" {
				t.Fatalf("failure JSON missing message: %v", object)
			}
			if len(object) != 3 {
				t.Fatalf("failure JSON has unexpected fields: %v", object)
			}
			if strings.Contains(result.stdout, `"ok":true`) {
				t.Fatalf("failure wrote success JSON: %q", result.stdout)
			}
			if !strings.Contains(result.stderr, "invalid_arguments") {
				t.Fatalf("stderr missing reason code: %q", result.stderr)
			}
			requireVerifyOutputSafe(t, result,
				sentinelArgument, sentinelDB, fixture.password,
				"sentinel-database", "sentinel-lock", "verify-argument-secret")
			if !reflect.DeepEqual(before, snapshotVerifyTree(t, caseRoot)) {
				t.Fatal("argument failure modified the case tree")
			}
			requireEmptyDirectory(t, tmpDir, "argument failure")
		})
	}
}

func TestVerifyBackupCLIValidAndRestoreAgreement(t *testing.T) {
	fixture := prepareVerifyCLIFixture(t)
	caseRoot, input, key, tmpDir, workDir, sentinelDB := prepareVerifyCase(t, fixture)
	keyBytes, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	beforeCase := snapshotVerifyTree(t, caseRoot)
	result := runVerifyCLI(fixture.binary, workDir, []string{
		"SQLITE_PATH=" + sentinelDB,
		"TMPDIR=" + tmpDir,
	}, "verify-backup", "--input="+input, "--key-file="+key)
	requireCLIExit(t, result, 0, "valid verify-backup")
	if result.stderr != "" {
		t.Fatalf("successful verify-backup stderr = %q, want empty", result.stderr)
	}
	object := decodeSingleJSON(t, result.stdout, "valid verify-backup")
	if object["ok"] != true {
		t.Fatalf("success JSON ok = %v: %q", object["ok"], result.stdout)
	}
	if len(object) != 3 {
		t.Fatalf("success JSON has unexpected fields: %v", object)
	}
	if want := float64(fixture.version); object["storage_version"] != want {
		t.Fatalf("storage_version = %v, want %v", object["storage_version"], want)
	}
	if want := float64(len(fixture.database)); object["database_bytes"] != want {
		t.Fatalf("database_bytes = %v, want %v", object["database_bytes"], want)
	}
	if len(fixture.database) == 0 {
		t.Fatal("fixture database must be non-empty")
	}
	requireVerifyOutputSafe(t, result, fixture.password, string(keyBytes), key, input, sentinelDB, "sentinel-database")
	afterVerify := snapshotVerifyTree(t, caseRoot)
	if !reflect.DeepEqual(beforeCase, afterVerify) {
		t.Fatalf("verify-backup modified the working tree: before=%v after=%v", beforeCase, afterVerify)
	}
	if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("verify-backup changed input key permissions: info=%v err=%v", info, err)
	}
	if info, err := os.Stat(input); err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("verify-backup changed input archive permissions: info=%v err=%v", info, err)
	}
	requireEmptyDirectory(t, tmpDir, "valid verify-backup")

	// The same real CLI material restores successfully into an isolated empty target.
	restoreTarget := filepath.Join(caseRoot, "restored")
	restore := runVerifyCLI(fixture.binary, caseRoot, []string{"TMPDIR=" + tmpDir},
		"restore", "--input", input, "--data-dir", restoreTarget, "--key-file", key)
	requireCLIExit(t, restore, 0, "restore valid backup")
	entries, err := os.ReadDir(restoreTarget)
	if err != nil || len(entries) == 0 {
		t.Fatalf("restore produced no target contents: entries=%v err=%v", entries, err)
	}
}

func TestVerifyBackupCLIMaterialFailuresMatchRestore(t *testing.T) {
	fixture := prepareVerifyCLIFixture(t)
	garbageDB := []byte("not a sqlite database")
	cases := []struct {
		name     string
		setup    func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string)
		wantCode string
	}{
		{
			name: "wrong key",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				wrong := filepath.Join(caseRoot, "keys", "wrong.key")
				if err := os.WriteFile(wrong, bytes.Repeat([]byte{0x5a}, 32), 0600); err != nil {
					t.Fatal(err)
				}
				return input, wrong
			},
			wantCode: "key_mismatch",
		},
		{
			name: "short key",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				short := filepath.Join(caseRoot, "keys", "short.key")
				if err := os.WriteFile(short, []byte("sixteen-byte-key"), 0600); err != nil {
					t.Fatal(err)
				}
				return input, short
			},
			wantCode: "key_invalid",
		},
		{
			name: "missing key",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				return input, filepath.Join(caseRoot, "keys", "missing.key")
			},
			wantCode: "key_unavailable",
		},
		{
			name: "missing input",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				return filepath.Join(caseRoot, "input", "missing.tar"), key
			},
			wantCode: "input_unavailable",
		},
		{
			name: "garbage archive",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				if err := os.WriteFile(input, []byte("not an archive"), 0600); err != nil {
					t.Fatal(err)
				}
				return input, key
			},
			wantCode: "archive_invalid",
		},
		{
			name: "truncated archive",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				data, err := os.ReadFile(input)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(input, data[:len(data)/2], 0600); err != nil {
					t.Fatal(err)
				}
				return input, key
			},
			wantCode: "archive_invalid",
		},
		{
			name: "unexpected entry",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				_ = os.Remove(input)
				writeVerifyCLIArchive(t, input, fixture.version, sha256HexBytes(fixture.database), fixture.database, "extra.txt", []byte("x"))
				return input, key
			},
			wantCode: "archive_invalid",
		},
		{
			name: "integrity mismatch",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				_ = os.Remove(input)
				writeVerifyCLIArchive(t, input, fixture.version, strings.Repeat("0", 64), fixture.database, "", nil)
				return input, key
			},
			wantCode: "integrity_mismatch",
		},
		{
			name: "unsupported version",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				_ = os.Remove(input)
				writeVerifyCLIArchive(t, input, fixture.version+1000, sha256HexBytes(fixture.database), fixture.database, "", nil)
				return input, key
			},
			wantCode: "version_unsupported",
		},
		{
			name: "database invalid",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				_ = os.Remove(input)
				writeVerifyCLIArchive(t, input, fixture.version, sha256HexBytes(garbageDB), garbageDB, "", nil)
				return input, key
			},
			wantCode: "database_invalid",
		},
		{
			name: "metadata version mismatch",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				_ = os.Remove(input)
				manifestVersion := fixture.version - 1
				if manifestVersion < 1 {
					manifestVersion = 1
				}
				if manifestVersion == fixture.version {
					t.Skip("single supported schema cannot be mismatched")
				}
				writeVerifyCLIArchive(t, input, manifestVersion, sha256HexBytes(fixture.database), fixture.database, "", nil)
				return input, key
			},
			wantCode: "database_invalid",
		},
		{
			name: "archive error precedes missing key",
			setup: func(t *testing.T, caseRoot, input, key, tmpDir string) (string, string) {
				if err := os.WriteFile(input, []byte("not an archive"), 0600); err != nil {
					t.Fatal(err)
				}
				return input, filepath.Join(caseRoot, "keys", "missing.key")
			},
			wantCode: "archive_invalid",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			caseRoot, input, key, tmpDir, workDir, sentinelDB := prepareVerifyCase(t, fixture)
			runInput, runKey := testCase.setup(t, caseRoot, input, key, tmpDir)
			beforeVerify := snapshotVerifyTree(t, caseRoot)
			result := runVerifyCLI(fixture.binary, workDir, []string{
				"SQLITE_PATH=" + sentinelDB,
				"TMPDIR=" + tmpDir,
			}, "verify-backup", "--input", runInput, "--key-file", runKey)
			requireCLIExit(t, result, 1, "verify-backup "+testCase.name)
			object := decodeSingleJSON(t, result.stdout, "verify-backup "+testCase.name)
			if object["ok"] != false || object["error_code"] != testCase.wantCode {
				t.Fatalf("failure JSON = %v, want error_code %q", object, testCase.wantCode)
			}
			if message, _ := object["message"].(string); message == "" {
				t.Fatalf("failure JSON missing message: %v", object)
			}
			if len(object) != 3 {
				t.Fatalf("failure JSON has unexpected fields: %v", object)
			}
			if strings.Contains(result.stdout, `"ok":true`) {
				t.Fatalf("failed verify wrote success JSON: %q", result.stdout)
			}
			if !strings.Contains(result.stderr, testCase.wantCode) {
				t.Fatalf("stderr missing reason code %q: %q", testCase.wantCode, result.stderr)
			}
			keyBytes, err := os.ReadFile(fixture.keyFile)
			if err != nil {
				t.Fatal(err)
			}
			requireVerifyOutputSafe(t, result,
				fixture.password, string(keyBytes), runInput, runKey, sentinelDB,
				"sentinel-database", "sentinel-lock", "not an archive", "not a sqlite database")
			if !reflect.DeepEqual(beforeVerify, snapshotVerifyTree(t, caseRoot)) {
				t.Fatalf("failed verify modified the case tree")
			}
			requireEmptyDirectory(t, tmpDir, "failed verify-backup "+testCase.name)

			// Actual restore to a fresh isolated empty target agrees on validity.
			restoreCaseRoot, err := os.MkdirTemp(caseRoot, "restore-case-")
			if err != nil {
				t.Fatal(err)
			}
			restoreTarget := filepath.Join(restoreCaseRoot, "restored")
			restoreTmp := filepath.Join(t.TempDir(), "tmp")
			if err := os.Mkdir(restoreTmp, 0700); err != nil {
				t.Fatal(err)
			}
			restore := runVerifyCLI(fixture.binary, restoreCaseRoot, []string{"TMPDIR=" + restoreTmp},
				"restore", "--input", runInput, "--data-dir", restoreTarget, "--key-file", runKey)
			requireCLIExit(t, restore, 1, "restore invalid material "+testCase.name)
			if _, statErr := os.Stat(restoreTarget); !os.IsNotExist(statErr) {
				t.Fatalf("failed restore left target directory: err=%v", statErr)
			}
			entries, err := os.ReadDir(restoreCaseRoot)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() == "restored" {
					t.Fatal("failed restore created target")
				}
			}
			requireEmptyDirectory(t, restoreTmp, "failed restore temporary directory")
			requireEmptyDirectory(t, restoreCaseRoot, "failed restore temporary directory")
		})
	}
}

func TestVerifyBackupCLIWorkspaceFailure(t *testing.T) {
	fixture := prepareVerifyCLIFixture(t)
	caseRoot, input, key, _, workDir, sentinelDB := prepareVerifyCase(t, fixture)
	blocked := filepath.Join(caseRoot, "blocked-tmp")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	before := snapshotVerifyTree(t, caseRoot)
	result := runVerifyCLI(fixture.binary, workDir, []string{
		"SQLITE_PATH=" + sentinelDB,
		"TMPDIR=" + blocked,
	}, "verify-backup", "--input", input, "--key-file", key)
	requireCLIExit(t, result, 1, "verify-backup workspace failure")
	object := decodeSingleJSON(t, result.stdout, "verify-backup workspace failure")
	if object["ok"] != false || object["error_code"] != "workspace_failed" {
		t.Fatalf("failure JSON = %v, want workspace_failed", object)
	}
	if strings.Contains(result.stdout, `"ok":true`) {
		t.Fatal("workspace failure wrote success JSON")
	}
	requireVerifyOutputSafe(t, result, fixture.password, input, key, sentinelDB, "sentinel-database")
	if !reflect.DeepEqual(before, snapshotVerifyTree(t, caseRoot)) {
		t.Fatal("workspace failure modified the case tree")
	}
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
