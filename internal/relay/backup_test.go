package relay

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func verifyTestFixture(t *testing.T) (archive, keyFile, directory string, database []byte) {
	t.Helper()
	root := t.TempDir()
	directory = filepath.Join(root, "data")
	keyFile = filepath.Join(root, "relay.key")
	if _, err := InitConsole(directory, keyFile); err != nil {
		t.Fatal(err)
	}
	archive = filepath.Join(root, "backup.tar")
	if err := Backup(directory, archive); err != nil {
		t.Fatal(err)
	}
	database = readArchiveDatabase(t, archive)
	if len(database) == 0 {
		t.Fatal("fixture backup database is empty")
	}
	return archive, keyFile, directory, database
}

func readArchiveDatabase(t *testing.T, archive string) []byte {
	t.Helper()
	source, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	reader := tar.NewReader(source)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Name == "relay.db" {
			data, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
	}
}

func writeVerifyArchive(t *testing.T, path string, entries []struct {
	name     string
	data     []byte
	typeflag byte
}) {
	t.Helper()
	destination, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(destination)
	for _, entry := range entries {
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		header := &tar.Header{Name: entry.name, Mode: 0600, Size: int64(len(entry.data)), Typeflag: typeflag}
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := destination.Close(); err != nil {
		t.Fatal(err)
	}
}

type verifyArchiveEntry = struct {
	name     string
	data     []byte
	typeflag byte
}

func makeVerifyArchive(t *testing.T, path string, version int, sha string, database []byte, extra ...verifyArchiveEntry) {
	t.Helper()
	metadata, err := json.Marshal(manifest{Version: version, SHA256: sha})
	if err != nil {
		t.Fatal(err)
	}
	entries := []verifyArchiveEntry{
		{name: "manifest.json", data: metadata},
		{name: "relay.db", data: database},
	}
	entries = append(entries, extra...)
	writeVerifyArchive(t, path, entries)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func requireVerifyCode(t *testing.T, err error, want string) {
	t.Helper()
	var verifyErr *BackupVerifyError
	if !errors.As(err, &verifyErr) {
		t.Fatalf("expected verified failure code %q, got err=%v", want, err)
	}
	if verifyErr.Code() != want {
		t.Fatalf("failure code = %q, want %q (message %q)", verifyErr.Code(), want, verifyErr.Error())
	}
	if strings.TrimSpace(verifyErr.Error()) == "" {
		t.Fatal("failure message must be non-empty")
	}
}

func requireEmptyVerifyTemp(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary workspace not cleaned: %v", entries)
	}
}

func TestBackupVerifyAcceptsMatchingBackup(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)
	archive, keyFile, _, database := verifyTestFixture(t)
	// A readable copy with wider permissions proves verify never tightens or
	// rewrites the caller's key file.
	keyCopy := filepath.Join(t.TempDir(), "copy.key")
	keyBytes, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyCopy, keyBytes, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keyCopy, 0644); err != nil {
		t.Fatal(err)
	}
	archiveBefore := digestFile(t, archive)
	keyBefore := digestFile(t, keyCopy)
	result, err := VerifyBackup(archive, keyCopy)
	if err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	if result.StorageVersion != currentSchema {
		t.Fatalf("storage version = %d, want %d", result.StorageVersion, currentSchema)
	}
	if result.DatabaseBytes != int64(len(database)) {
		t.Fatalf("database bytes = %d, want %d", result.DatabaseBytes, len(database))
	}
	if digestFile(t, archive) != archiveBefore {
		t.Fatal("verify changed the backup input")
	}
	if digestFile(t, keyCopy) != keyBefore {
		t.Fatal("verify changed the key input")
	}
	if info, err := os.Stat(keyCopy); err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("verify changed key permissions: info=%v err=%v", info, err)
	}
	if info, err := os.Stat(archive); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("verify changed archive permissions: info=%v err=%v", info, err)
	}
	requireEmptyVerifyTemp(t, tempRoot)
}

func TestBackupVerifyInvalidArguments(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)
	_, err := VerifyBackup("", "key")
	requireVerifyCode(t, err, VerifyReasonInvalidArguments)
	_, err = VerifyBackup("input", "")
	requireVerifyCode(t, err, VerifyReasonInvalidArguments)
	requireEmptyVerifyTemp(t, tempRoot)
}

func TestBackupVerifyMaterialFailureClassification(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)
	archive, keyFile, _, database := verifyTestFixture(t)
	root := t.TempDir()
	writeKey := func(name string, data []byte) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	wrongKey := writeKey("wrong.key", make([]byte, 32))
	shortKey := writeKey("short.key", []byte("too-short"))
	missingKey := filepath.Join(root, "missing.key")

	garbage := filepath.Join(root, "garbage.tar")
	if err := os.WriteFile(garbage, []byte("not an archive"), 0600); err != nil {
		t.Fatal(err)
	}
	archiveBytes, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	truncated := filepath.Join(root, "truncated.tar")
	if err := os.WriteFile(truncated, archiveBytes[:len(archiveBytes)/2], 0600); err != nil {
		t.Fatal(err)
	}
	missingManifest := filepath.Join(root, "missing-manifest.tar")
	writeVerifyArchive(t, missingManifest, []verifyArchiveEntry{{name: "relay.db", data: database}})
	unexpectedEntry := filepath.Join(root, "unexpected.tar")
	makeVerifyArchive(t, unexpectedEntry, currentSchema, sha256Hex(database), database, verifyArchiveEntry{name: "extra.txt", data: []byte("x")})
	checksumMismatch := filepath.Join(root, "checksum.tar")
	makeVerifyArchive(t, checksumMismatch, currentSchema, strings.Repeat("0", 64), database)
	unsupportedVersion := filepath.Join(root, "version.tar")
	makeVerifyArchive(t, unsupportedVersion, currentSchema+100, sha256Hex(database), database)
	unsupportedZero := filepath.Join(root, "version-zero.tar")
	makeVerifyArchive(t, unsupportedZero, 0, sha256Hex(database), database)
	metadataMismatch := filepath.Join(root, "metadata-mismatch.tar")
	makeVerifyArchive(t, metadataMismatch, currentSchema-1, sha256Hex(database), database)
	garbageDatabase := []byte("not a sqlite database")
	invalidDatabase := filepath.Join(root, "invalid-database.tar")
	makeVerifyArchive(t, invalidDatabase, currentSchema, sha256Hex(garbageDatabase), garbageDatabase)
	// Header claims more bytes than the archive contains.
	truncatedDBFile := filepath.Join(root, "truncated-db-raw.tar")
	metadata, _ := json.Marshal(manifest{Version: currentSchema, SHA256: sha256Hex(database)})
	raw, err := os.Create(truncatedDBFile)
	if err != nil {
		t.Fatal(err)
	}
	writer := tar.NewWriter(raw)
	_ = writer.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(metadata))})
	_, _ = writer.Write(metadata)
	_ = writer.WriteHeader(&tar.Header{Name: "relay.db", Mode: 0600, Size: int64(len(database))})
	_, _ = writer.Write(database[:len(database)/2])
	_ = writer.Close()
	_ = raw.Close()

	cases := []struct {
		name       string
		input      string
		key        string
		want       string
		restoreErr string
	}{
		{name: "matching", input: archive, key: keyFile, want: "", restoreErr: ""},
		{name: "wrong key", input: archive, key: wrongKey, want: VerifyReasonKeyMismatch, restoreErr: "incorrect encryption key"},
		{name: "short key", input: archive, key: shortKey, want: VerifyReasonKeyInvalid, restoreErr: "key file invalid"},
		{name: "missing key", input: archive, key: missingKey, want: VerifyReasonKeyUnavailable, restoreErr: "key file invalid"},
		{name: "missing input", input: filepath.Join(root, "missing.tar"), key: keyFile, want: VerifyReasonInputUnavailable, restoreErr: "no such file"},
		{name: "garbage archive", input: garbage, key: keyFile, want: VerifyReasonArchiveInvalid, restoreErr: "corrupt backup"},
		{name: "truncated archive", input: truncated, key: keyFile, want: VerifyReasonArchiveInvalid, restoreErr: "corrupt backup"},
		{name: "truncated database entry", input: truncatedDBFile, key: keyFile, want: VerifyReasonArchiveInvalid, restoreErr: "corrupt backup"},
		{name: "missing manifest", input: missingManifest, key: keyFile, want: VerifyReasonArchiveInvalid, restoreErr: "backup checksum or version invalid"},
		{name: "unexpected entry", input: unexpectedEntry, key: keyFile, want: VerifyReasonArchiveInvalid, restoreErr: "unexpected backup entry"},
		{name: "checksum mismatch", input: checksumMismatch, key: keyFile, want: VerifyReasonIntegrityMismatch, restoreErr: "backup checksum or version invalid"},
		{name: "unsupported version", input: unsupportedVersion, key: keyFile, want: VerifyReasonVersionUnsupported, restoreErr: "backup checksum or version invalid"},
		{name: "zero version", input: unsupportedZero, key: keyFile, want: VerifyReasonVersionUnsupported, restoreErr: "backup checksum or version invalid"},
		{name: "metadata version mismatch", input: metadataMismatch, key: keyFile, want: VerifyReasonDatabaseInvalid, restoreErr: "backup schema mismatch"},
		{name: "invalid database", input: invalidDatabase, key: keyFile, want: VerifyReasonDatabaseInvalid, restoreErr: ""},
		{name: "archive error precedes missing key", input: garbage, key: missingKey, want: VerifyReasonArchiveInvalid, restoreErr: "corrupt backup"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			result, err := VerifyBackup(testCase.input, testCase.key)
			if testCase.want == "" {
				if err != nil {
					t.Fatalf("verify failed: %v", err)
				}
				if result.StorageVersion != currentSchema || result.DatabaseBytes != int64(len(database)) {
					t.Fatalf("unexpected verification result: %+v", result)
				}
			} else {
				requireVerifyCode(t, err, testCase.want)
				if _, statErr := os.Stat(testCase.input); statErr == nil {
					// successful verify never leaves a target
				}
			}
			requireEmptyVerifyTemp(t, tempRoot)

			restoreTarget := filepath.Join(t.TempDir(), "restored")
			restoreKey := testCase.key
			if testCase.name == "missing key" || (testCase.name == "archive error precedes missing key") {
				restoreKey = missingKey
			}
			restoreErr := Restore(testCase.input, restoreTarget, restoreKey)
			if testCase.want == "" {
				if restoreErr != nil {
					t.Fatalf("restore failed on valid material: %v", restoreErr)
				}
				if _, statErr := os.Stat(filepath.Join(restoreTarget, "relay.db")); statErr != nil {
					t.Fatalf("restore target missing database: %v", statErr)
				}
			} else {
				if restoreErr == nil {
					t.Fatal("restore unexpectedly succeeded on invalid material")
				}
				if testCase.restoreErr != "" && !strings.Contains(restoreErr.Error(), testCase.restoreErr) {
					t.Fatalf("restore error = %q, want substring %q", restoreErr.Error(), testCase.restoreErr)
				}
				if _, statErr := os.Stat(restoreTarget); !os.IsNotExist(statErr) {
					t.Fatalf("failed restore left target directory: err=%v", statErr)
				}
			}
		})
	}
}

func TestBackupVerifyWorkspaceFailureAndCleanupFailure(t *testing.T) {
	archive, keyFile, _, _ := verifyTestFixture(t)

	t.Run("workspace unavailable", func(t *testing.T) {
		root := t.TempDir()
		blocked := filepath.Join(root, "not-a-directory")
		if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", blocked)
		_, err := VerifyBackup(archive, keyFile)
		requireVerifyCode(t, err, VerifyReasonWorkspaceFailed)
	})

	t.Run("cleanup failure is not reported as success", func(t *testing.T) {
		tempRoot := t.TempDir()
		t.Setenv("TMPDIR", tempRoot)
		original := verifyRemoveAll
		verifyRemoveAll = func(string) error { return errors.New("simulated cleanup failure") }
		defer func() { verifyRemoveAll = original }()
		_, err := VerifyBackup(archive, keyFile)
		requireVerifyCode(t, err, VerifyReasonCleanupFailed)
		requireEmptyVerifyTemp(t, tempRoot)
	})
}

func TestBackupVerifyRestoreLegacyErrorsPreserved(t *testing.T) {
	archive, keyFile, _, _ := verifyTestFixture(t)
	wrong := filepath.Join(t.TempDir(), "wrong.key")
	if err := os.WriteFile(wrong, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	err := Restore(archive, filepath.Join(root, "wrong"), wrong)
	if err == nil || err.Error() != "incorrect encryption key" {
		t.Fatalf("restore wrong key error = %v, want incorrect encryption key", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "wrong")); !os.IsNotExist(statErr) {
		t.Fatal("failed restore created target")
	}
	// Ensure restore still works after the shared extraction refactor.
	if err := Restore(archive, filepath.Join(root, "ok"), keyFile); err != nil {
		t.Fatalf("restore after refactor failed: %v", err)
	}
}
