package relay

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Location is the resolved, absolute placement of an installation's database
// and encryption key. Custom is true when SQLITE_PATH selected the database
// file explicitly; the default layout derives everything from --data-dir.
type Location struct {
	Database string
	KeyFile  string
	DataDir  string
	Custom   bool
}

// ResolveLocation validates and normalizes the installation paths. The
// command layer reads SQLITE_PATH from the environment and passes it here;
// this function never inspects the environment so tests stay hermetic. An
// empty sqlitePath means the variable was not set; a variable that is present
// but blank is rejected by ResolveConfiguredLocation.
func ResolveLocation(dataDir, keyFile, sqlitePath string, dataDirExplicit bool) (Location, error) {
	var configured *string
	if sqlitePath != "" {
		configured = &sqlitePath
	}
	return resolveLocation(dataDir, keyFile, configured, dataDirExplicit)
}

// ResolveConfiguredLocation distinguishes an unset SQLITE_PATH (nil) from one
// that is set to an empty or blank value (present, and an error).
func ResolveConfiguredLocation(dataDir, keyFile string, sqlitePath *string, dataDirExplicit bool) (Location, error) {
	return resolveLocation(dataDir, keyFile, sqlitePath, dataDirExplicit)
}

func resolveLocation(dataDir, keyFile string, sqlitePath *string, dataDirExplicit bool) (Location, error) {
	if sqlitePath != nil && dataDirExplicit {
		return Location{}, errors.New("--data-dir cannot be combined with SQLITE_PATH")
	}
	absoluteKey, err := filepath.Abs(keyFile)
	if err != nil {
		return Location{}, errors.New("invalid key file path")
	}
	if sqlitePath == nil {
		absoluteDir, err := filepath.Abs(dataDir)
		if err != nil {
			return Location{}, errors.New("invalid data directory")
		}
		database := filepath.Join(absoluteDir, "relay.db")
		if err := validateSeparate(absoluteKey, database); err != nil {
			return Location{}, err
		}
		return Location{Database: database, KeyFile: absoluteKey, DataDir: absoluteDir}, nil
	}
	if strings.TrimSpace(*sqlitePath) == "" {
		return Location{}, errors.New("SQLITE_PATH must not be blank")
	}
	if strings.ContainsAny(*sqlitePath, "\x00\r\n") {
		return Location{}, errors.New("invalid SQLITE_PATH")
	}
	absoluteDatabase, err := filepath.Abs(*sqlitePath)
	if err != nil {
		return Location{}, errors.New("invalid SQLITE_PATH")
	}
	parent := filepath.Dir(absoluteDatabase)
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() {
		return Location{}, errors.New("SQLITE_PATH parent directory must exist")
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return Location{}, errors.New("SQLITE_PATH parent directory must exist")
	}
	absoluteDatabase = filepath.Join(resolvedParent, filepath.Base(absoluteDatabase))
	if link, err := os.Lstat(absoluteDatabase); err == nil {
		if link.Mode()&os.ModeSymlink != 0 || !link.Mode().IsRegular() {
			return Location{}, errors.New("SQLITE_PATH must be a regular file path")
		}
	} else if !os.IsNotExist(err) {
		return Location{}, errors.New("SQLITE_PATH must be a regular file path")
	}
	if filepath.Base(absoluteDatabase) == "." || filepath.Base(absoluteDatabase) == ".." {
		return Location{}, errors.New("SQLITE_PATH must be a regular file path")
	}
	if err := validateSeparate(absoluteKey, absoluteDatabase); err != nil {
		return Location{}, err
	}
	return Location{Database: absoluteDatabase, KeyFile: absoluteKey, DataDir: filepath.Dir(absoluteDatabase), Custom: true}, nil
}

func validateSeparate(keyFile, database string) error {
	key := canonicalPath(keyFile)
	if key == canonicalPath(database) {
		return errors.New("key must be separate")
	}
	for _, suffix := range []string{"-wal", "-shm", ".lock"} {
		if key == canonicalPath(database+suffix) {
			return errors.New("key must be separate")
		}
	}
	// Two different names can still be one file (a hard link); the material
	// and the database must never share storage.
	if keyInfo, err := os.Stat(keyFile); err == nil {
		if databaseInfo, err := os.Stat(database); err == nil && os.SameFile(keyInfo, databaseInfo) {
			return errors.New("key must be separate")
		}
	}
	return nil
}

// canonicalPath resolves the parent directory's symbolic links so aliases of
// the same file are recognized as one path.
func canonicalPath(path string) string {
	directory, base := filepath.Split(filepath.Clean(path))
	if resolved, err := filepath.EvalSymlinks(directory); err == nil && resolved != "" {
		return filepath.Join(resolved, base)
	}
	return filepath.Clean(path)
}
