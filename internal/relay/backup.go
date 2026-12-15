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
)

type manifest struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// Stable verification reason codes. Callers decide how to present them; the
// code itself is the contract.
const (
	VerifyReasonInvalidArguments   = "invalid_arguments"
	VerifyReasonInputUnavailable   = "input_unavailable"
	VerifyReasonKeyUnavailable     = "key_unavailable"
	VerifyReasonKeyInvalid         = "key_invalid"
	VerifyReasonArchiveInvalid     = "archive_invalid"
	VerifyReasonIntegrityMismatch  = "integrity_mismatch"
	VerifyReasonVersionUnsupported = "version_unsupported"
	VerifyReasonDatabaseInvalid    = "database_invalid"
	VerifyReasonKeyMismatch        = "key_mismatch"
	VerifyReasonWorkspaceFailed    = "workspace_failed"
	VerifyReasonCleanupFailed      = "cleanup_failed"
)

// BackupVerifyError carries a stable reason code alongside the safe message
// already used by restore. Callers must classify by Code, never by text.
type BackupVerifyError struct {
	code    string
	message string
}

func (e *BackupVerifyError) Error() string { return e.message }

// Code returns the stable reason code for automation.
func (e *BackupVerifyError) Code() string { return e.code }

func verifyFailure(code, message string) error {
	return &BackupVerifyError{code: code, message: message}
}

// BackupVerification is the outcome of a successful pre-restore material
// check.
type BackupVerification struct {
	StorageVersion int
	DatabaseBytes  int64
}

type extractedArchive struct {
	database      string
	version       int
	databaseBytes int64
}

// verifyRemoveAll is replaced only by focused tests to prove cleanup failure
// handling.
var verifyRemoveAll = os.RemoveAll

// Backup archives a stopped installation. The default layout keeps its
// historical signature; BackupAt accepts an already resolved location.
func Backup(directory, output string) error {
	location, err := ResolveLocation(directory, "relay.key", "", false)
	if err != nil {
		return err
	}
	return BackupAt(location, output)
}

func BackupAt(location Location, output string) error {
	locks, err := acquireInstallationLocks(location)
	if err != nil {
		return err
	}
	defer locks.close()
	return backupLockedAt(location, output)
}

// backupLocked archives while the caller already holds the installation lock.
func backupLocked(directory, output string) error {
	location, err := ResolveLocation(directory, "relay.key", "", false)
	if err != nil {
		return err
	}
	return backupLockedAt(location, output)
}

func backupLockedAt(location Location, output string) error {
	if info, err := os.Lstat(location.Database); err != nil || !info.Mode().IsRegular() {
		return errors.New("installation missing")
	}
	if output == "" {
		return errors.New("backup destination must be new")
	}
	if err := validateArchiveOutput(location, output); err != nil {
		return err
	}
	db, err := openDatabase(location.Database, "WAL")
	if err != nil {
		return err
	}
	var version int
	if err = db.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || (version < 1 || version > currentSchema) {
		db.Close()
		return errors.New("unsupported database version")
	}
	var busy, logFrames, checkpointed int
	if err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil || busy != 0 {
		db.Close()
		return errors.New("backup checkpoint incomplete")
	}
	if err = db.Close(); err != nil {
		return err
	}
	source, err := os.Open(location.Database)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, source); err != nil {
		return err
	}
	if _, err = source.Seek(0, io.SeekStart); err != nil {
		return err
	}
	metadata, _ := json.Marshal(manifest{Version: version, SHA256: hex.EncodeToString(hash.Sum(nil))})
	destination, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("backup destination must be new")
	}
	successful := false
	defer func() {
		destination.Close()
		if !successful {
			os.Remove(output)
		}
	}()
	archive := tar.NewWriter(destination)
	if err = archive.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(metadata))}); err != nil {
		return err
	}
	if _, err = archive.Write(metadata); err != nil {
		return err
	}
	if err = archive.WriteHeader(&tar.Header{Name: "relay.db", Mode: 0600, Size: info.Size()}); err != nil {
		return err
	}
	if _, err = io.Copy(archive, source); err != nil {
		return err
	}
	if err = archive.Close(); err != nil {
		return err
	}
	if err = destination.Sync(); err != nil {
		return err
	}
	successful = true
	return destination.Close()
}

// validateArchiveOutput keeps an archive from being written over the very
// files it protects. O_EXCL already refuses an existing path; this also covers
// an alias of the database/key/WAL/lock and refuses to try in the first place.
func validateArchiveOutput(location Location, output string) error {
	candidate := canonicalPath(output)
	protected := []string{location.Database, location.KeyFile, location.Database + "-wal", location.Database + "-shm", location.Database + ".lock"}
	if !location.Custom {
		protected = append(protected, filepath.Join(location.DataDir, ".lock"))
	}
	for _, path := range protected {
		if candidate == canonicalPath(path) {
			return errors.New("backup destination must be new")
		}
	}
	return nil
}

// Restore keeps the historical directory signature for the default layout.
func Restore(input, directory, keyFile string) error {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return err
	}
	return RestoreAt(location, input)
}

// RestoreAt validates an archive and publishes it at location. Custom
// locations must not exist yet; publication uses an atomic hard link.
func RestoreAt(location Location, input string) error {
	if input == "" {
		return errors.New("--input required")
	}
	if location.Custom {
		if _, err := os.Lstat(location.Database); err == nil {
			return errors.New("restore target must not exist")
		} else if !os.IsNotExist(err) {
			return errors.New("restore target must not exist")
		}
		parent := filepath.Dir(location.Database)
		if info, err := os.Stat(parent); err != nil || !info.IsDir() {
			return errors.New("SQLITE_PATH parent directory must exist")
		}
		temporary, err := os.MkdirTemp(parent, ".restore-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temporary)
		database, version, err := extractArchive(input, temporary)
		if err != nil {
			return err
		}
		temporaryLocation := Location{Database: database, KeyFile: location.KeyFile, DataDir: temporary, Custom: true}
		if err = validateRestoredDatabase(temporaryLocation, version); err != nil {
			return err
		}
		_ = os.Remove(database + ".lock")
		_ = os.Remove(filepath.Join(temporary, ".lock"))
		if err = os.Link(database, location.Database); err != nil {
			if os.IsExist(err) {
				return errors.New("restore target must not exist")
			}
			if unsupportedPublish(errorCause(err)) {
				return errors.New("filesystem does not support atomic exclusive publish")
			}
			return err
		}
		syncDirectory(parent)
		return nil
	}
	if entries, err := os.ReadDir(location.DataDir); err == nil && len(entries) > 0 {
		return errors.New("restore directory must be empty")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(location.DataDir), 0700); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(filepath.Dir(location.DataDir), ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	database, version, err := extractArchive(input, temporary)
	if err != nil {
		return err
	}
	temporaryLocation := Location{Database: database, KeyFile: location.KeyFile, DataDir: temporary}
	if err = validateRestoredDatabase(temporaryLocation, version); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(temporary, ".lock"))
	_ = os.Remove(database + ".lock")
	if entries, err := os.ReadDir(location.DataDir); err == nil {
		if len(entries) != 0 {
			return errors.New("restore target changed")
		}
		if err = os.Remove(location.DataDir); err != nil {
			return err
		}
	}
	if err = os.Rename(temporary, location.DataDir); err != nil {
		return err
	}
	return nil
}

// extractArchive writes the archive's relay.db into directory and returns its
// path, manifest version and extracted database byte count after validating
// entry names, sizes, supported version and the manifest checksum.
func extractArchive(input, directory string) (string, int, error) {
	extracted, err := extractArchiveVerified(input, directory)
	if err != nil {
		return "", 0, err
	}
	return extracted.database, extracted.version, nil
}

func extractArchiveVerified(input, directory string) (extractedArchive, error) {
	source, err := os.Open(input)
	if err != nil {
		return extractedArchive{}, verifyFailure(VerifyReasonInputUnavailable, err.Error())
	}
	defer source.Close()
	archive := tar.NewReader(source)
	seen := map[string]bool{}
	var metadata manifest
	var checksum string
	var databaseBytes int64
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "corrupt backup")
		}
		if seen[header.Name] || header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > 1<<30 {
			return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "invalid backup entry")
		}
		seen[header.Name] = true
		switch header.Name {
		case "manifest.json":
			if header.Size > 4096 {
				return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "manifest too large")
			}
			data, err := io.ReadAll(archive)
			if err != nil || json.Unmarshal(data, &metadata) != nil {
				return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "invalid manifest")
			}
		case "relay.db":
			destination, err := os.OpenFile(filepath.Join(directory, "relay.db"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return extractedArchive{}, verifyFailure(VerifyReasonWorkspaceFailed, err.Error())
			}
			hash := sha256.New()
			written, copyErr := io.Copy(io.MultiWriter(destination, hash), archive)
			closeErr := destination.Close()
			if copyErr != nil {
				if errors.Is(copyErr, io.ErrUnexpectedEOF) || errors.Is(copyErr, io.EOF) {
					return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "corrupt backup")
				}
				return extractedArchive{}, verifyFailure(VerifyReasonWorkspaceFailed, copyErr.Error())
			}
			if closeErr != nil {
				return extractedArchive{}, verifyFailure(VerifyReasonWorkspaceFailed, closeErr.Error())
			}
			checksum = hex.EncodeToString(hash.Sum(nil))
			databaseBytes = written
		default:
			return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "unexpected backup entry")
		}
	}
	if !seen["manifest.json"] || !seen["relay.db"] {
		return extractedArchive{}, verifyFailure(VerifyReasonArchiveInvalid, "backup checksum or version invalid")
	}
	if metadata.Version < 1 || metadata.Version > currentSchema {
		return extractedArchive{}, verifyFailure(VerifyReasonVersionUnsupported, "backup checksum or version invalid")
	}
	if checksum != metadata.SHA256 {
		return extractedArchive{}, verifyFailure(VerifyReasonIntegrityMismatch, "backup checksum or version invalid")
	}
	return extractedArchive{database: filepath.Join(directory, "relay.db"), version: metadata.Version, databaseBytes: databaseBytes}, nil
}

func validateRestoredDatabase(location Location, expected int) error {
	return validateRestoredDatabaseVerified(location, expected)
}

func validateRestoredDatabaseVerified(location Location, expected int) error {
	store, err := openLocation(location, true)
	if err != nil {
		if errors.Is(err, errIncorrectEncryptionKey) {
			return verifyFailure(VerifyReasonKeyMismatch, err.Error())
		}
		return verifyFailure(VerifyReasonDatabaseInvalid, err.Error())
	}
	var version int
	if err = store.DB.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || version != expected {
		store.Close()
		return verifyFailure(VerifyReasonDatabaseInvalid, "backup schema mismatch")
	}
	if err = store.Close(); err != nil {
		return verifyFailure(VerifyReasonDatabaseInvalid, err.Error())
	}
	return nil
}

// VerifyBackup checks an offline backup archive and master key without
// installing, serving, locking a live installation or touching the inputs. It
// extracts into a private system temporary directory that is removed before
// returning on every path.
func VerifyBackup(input, keyFile string) (BackupVerification, error) {
	if input == "" || keyFile == "" {
		return BackupVerification{}, verifyFailure(VerifyReasonInvalidArguments, "verify-backup requires --input and --key-file")
	}
	workspace, err := os.MkdirTemp("", "model-relay-verify-")
	if err != nil {
		return BackupVerification{}, verifyFailure(VerifyReasonWorkspaceFailed, "private temporary workspace is unavailable")
	}
	completed := false
	defer func() {
		if !completed {
			_ = os.RemoveAll(workspace)
		}
	}()
	extracted, err := extractArchiveVerified(input, workspace)
	if err != nil {
		return BackupVerification{}, err
	}
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return BackupVerification{}, verifyFailure(VerifyReasonKeyUnavailable, "key file is unavailable")
	}
	if len(key) != 32 {
		return BackupVerification{}, verifyFailure(VerifyReasonKeyInvalid, "key file must contain exactly 32 bytes")
	}
	// openLocation tightens permissions and creates locks beside the key. Work
	// on a private copy so the caller's key file is only ever read.
	workspaceKey := filepath.Join(workspace, "verify.key")
	handle, err := os.OpenFile(workspaceKey, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return BackupVerification{}, verifyFailure(VerifyReasonWorkspaceFailed, "private temporary workspace is unavailable")
	}
	_, writeErr := handle.Write(key)
	closeErr := handle.Close()
	if writeErr != nil || closeErr != nil {
		return BackupVerification{}, verifyFailure(VerifyReasonWorkspaceFailed, "private temporary workspace is unavailable")
	}
	temporary := Location{Database: extracted.database, KeyFile: workspaceKey, DataDir: workspace, Custom: true}
	if err = validateRestoredDatabaseVerified(temporary, extracted.version); err != nil {
		return BackupVerification{}, err
	}
	if err = verifyRemoveAll(workspace); err != nil {
		return BackupVerification{}, verifyFailure(VerifyReasonCleanupFailed, "private temporary workspace could not be removed")
	}
	completed = true
	return BackupVerification{StorageVersion: extracted.version, DatabaseBytes: extracted.databaseBytes}, nil
}
