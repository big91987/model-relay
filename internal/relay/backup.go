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
	if err = db.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || (version != 1 && version != 2 && version != 3 && version != 4 && version != 5 && version != 6 && version != 7 && version != 8 && version != 9) {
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
// path after validating entry names, sizes and the manifest checksum.
func extractArchive(input, directory string) (string, int, error) {
	source, err := os.Open(input)
	if err != nil {
		return "", 0, err
	}
	defer source.Close()
	archive := tar.NewReader(source)
	seen := map[string]bool{}
	var metadata manifest
	var checksum string
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", 0, errors.New("corrupt backup")
		}
		if seen[header.Name] || header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > 1<<30 {
			return "", 0, errors.New("invalid backup entry")
		}
		seen[header.Name] = true
		switch header.Name {
		case "manifest.json":
			if header.Size > 4096 {
				return "", 0, errors.New("manifest too large")
			}
			data, err := io.ReadAll(archive)
			if err != nil || json.Unmarshal(data, &metadata) != nil {
				return "", 0, errors.New("invalid manifest")
			}
		case "relay.db":
			destination, err := os.OpenFile(filepath.Join(directory, "relay.db"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return "", 0, err
			}
			hash := sha256.New()
			_, err = io.Copy(io.MultiWriter(destination, hash), archive)
			closeErr := destination.Close()
			if err != nil {
				return "", 0, err
			}
			if closeErr != nil {
				return "", 0, closeErr
			}
			checksum = hex.EncodeToString(hash.Sum(nil))
		default:
			return "", 0, errors.New("unexpected backup entry")
		}
	}
	if !seen["manifest.json"] || !seen["relay.db"] || (metadata.Version != 1 && metadata.Version != 2 && metadata.Version != 3 && metadata.Version != 4 && metadata.Version != 5 && metadata.Version != 6 && metadata.Version != 7 && metadata.Version != 8 && metadata.Version != 9) || checksum != metadata.SHA256 {
		return "", 0, errors.New("backup checksum or version invalid")
	}
	return filepath.Join(directory, "relay.db"), metadata.Version, nil
}

func validateRestoredDatabase(location Location, expected int) error {
	store, err := openLocation(location, true)
	if err != nil {
		return err
	}
	var version int
	if err = store.DB.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || version != expected {
		store.Close()
		return errors.New("backup schema mismatch")
	}
	return store.Close()
}
