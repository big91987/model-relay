package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveLocationDefault(t *testing.T) {
	location, err := ResolveLocation("data", "relay.key", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if location.Custom || filepath.Base(location.Database) != "relay.db" || location.DataDir != filepath.Dir(location.Database) {
		t.Fatalf("default location invalid: %+v", location)
	}
	if !filepath.IsAbs(location.KeyFile) || !filepath.IsAbs(location.Database) {
		t.Fatal("paths must be absolute")
	}
}

func TestResolveLocationCustomRules(t *testing.T) {
	root := t.TempDir()
	custom := filepath.Join(root, "relay.db")
	location, err := ResolveLocation("data", filepath.Join(root, "relay.key"), custom, false)
	if err != nil {
		t.Fatal(err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if !location.Custom || location.Database != filepath.Join(resolvedRoot, "relay.db") || location.DataDir != resolvedRoot {
		t.Fatalf("custom location invalid: %+v", location)
	}
	if _, err = ResolveLocation("data", "relay.key", "   ", false); err == nil || !strings.Contains(err.Error(), "must not be blank") {
		t.Fatal("blank SQLITE_PATH must fail")
	}
	empty := ""
	if _, err = ResolveConfiguredLocation("data", "relay.key", &empty, false); err == nil || !strings.Contains(err.Error(), "must not be blank") {
		t.Fatal("present but empty SQLITE_PATH must fail instead of using the default layout")
	}
	if _, err = ResolveConfiguredLocation("data", "relay.key", nil, false); err != nil {
		t.Fatal("unset SQLITE_PATH must select the default layout")
	}
	if _, err = ResolveLocation("data", "relay.key", custom, true); err == nil || !strings.Contains(err.Error(), "--data-dir cannot be combined") {
		t.Fatal("explicit data-dir must conflict with SQLITE_PATH")
	}
	if _, err = ResolveLocation("data", "relay.key", filepath.Join(root, "missing", "relay.db"), false); err == nil || !strings.Contains(err.Error(), "parent directory must exist") {
		t.Fatal("missing parent must fail")
	}
	if _, err = ResolveLocation("data", "relay.key", root, false); err == nil || !strings.Contains(err.Error(), "regular file path") {
		t.Fatal("directory target must fail")
	}
	link := filepath.Join(root, "link")
	if err = os.Symlink(custom, link); err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveLocation("data", "relay.key", link, false); err == nil || !strings.Contains(err.Error(), "regular file path") {
		t.Fatal("symlink target must fail")
	}
	if _, err = ResolveLocation("data", custom, custom, false); err == nil || !strings.Contains(err.Error(), "key must be separate") {
		t.Fatal("key equal to database must fail")
	}
	if _, err = ResolveLocation("data", custom+"-wal", custom, false); err == nil || !strings.Contains(err.Error(), "key must be separate") {
		t.Fatal("key equal to database sidecar must fail")
	}
	hardLinkKey := filepath.Join(root, "hard-link.key")
	if err = os.WriteFile(custom, []byte("database"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(custom, hardLinkKey); err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveLocation("data", hardLinkKey, custom, false); err == nil || !strings.Contains(err.Error(), "key must be separate") {
		t.Fatal("hard-linked key must fail")
	}
}

func TestCustomInitIsExclusiveAndPreservesSiblings(t *testing.T) {
	root := t.TempDir()
	sibling := filepath.Join(root, "unrelated.txt")
	if err := os.WriteFile(sibling, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := ResolveLocation("data", keyFile, database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = InitConsoleAt(location); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(database)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("database must exist with 0600 permissions")
	}
	keyInfo, err := os.Stat(keyFile)
	if err != nil || keyInfo.Mode().Perm() != 0600 {
		t.Fatal("key must exist with 0600 permissions")
	}
	if data, err := os.ReadFile(sibling); err != nil || string(data) != "keep" {
		t.Fatal("custom init must not touch unrelated files")
	}
	before := digestFile(t, database)
	if _, err = InitConsoleAt(location); err == nil || !strings.Contains(err.Error(), "target must not exist") {
		t.Fatal("repeated init must not overwrite an installation")
	}
	if after := digestFile(t, database); after != before {
		t.Fatal("failed init changed the existing database")
	}
	if data, err := os.ReadFile(sibling); err != nil || string(data) != "keep" {
		t.Fatal("failed init removed an unrelated file")
	}
	store, err := OpenAt(location)
	if err != nil {
		t.Fatal(err)
	}
	if store.Schema != currentSchema {
		t.Fatal("custom installation must be schema 5")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenTightensExistingPermissions(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := ResolveLocation("data", keyFile, database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = InitConsoleAt(location); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{database, keyFile} {
		if err = os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
	}
	store, err := OpenAt(location)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{database, keyFile, database + ".lock"} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%s missing after open: %v", filepath.Base(path), err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s must be tightened to 0600, got %v", filepath.Base(path), info.Mode().Perm())
		}
	}
}

func TestCustomInitFailureCleansThisRunOnly(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	if err := os.WriteFile(keyFile, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	location, err := ResolveLocation("data", keyFile, database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = InitConsoleAt(location); err == nil || !strings.Contains(err.Error(), "key file must be new") {
		t.Fatal("existing key must be preserved and rejected")
	}
	if data, err := os.ReadFile(keyFile); err != nil || string(data) != "existing" {
		t.Fatal("existing key was modified")
	}
	if _, err = os.Stat(database); !os.IsNotExist(err) {
		t.Fatal("failed init must not publish a database")
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Fatalf("failed init must clean its own lock files, found %d entries", len(entries))
	}
}

func TestDefaultInitFailureRestoresEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "data")
	keyFile := filepath.Join(root, "existing.key")
	if err := os.WriteFile(keyFile, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := InitConsole(directory, keyFile); err == nil {
		t.Fatal("existing key must be rejected")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed default init must leave an empty data directory, found %d entries", len(entries))
	}
}

func TestLockIsBoundToTheDatabaseFile(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := ResolveLocation("data", keyFile, database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = InitConsoleAt(location); err != nil {
		t.Fatal(err)
	}
	first, err := OpenAt(location)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = OpenAt(location); err == nil || !strings.Contains(err.Error(), "installation is in use") {
		t.Fatal("same database must reject a second instance")
	}
	otherRoot := t.TempDir()
	otherLocation, err := ResolveLocation("data", filepath.Join(otherRoot, "relay.key"), filepath.Join(otherRoot, "relay.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = InitConsoleAt(otherLocation); err != nil {
		t.Fatal(err)
	}
	second, err := OpenAt(otherLocation)
	if err != nil {
		t.Fatal("different databases must be able to run concurrently")
	}
	second.Close()
	first.Close()
	if _, err = os.Stat(database + ".lock"); err != nil {
		t.Fatal("lock file remains as a harmless marker")
	}
}

func TestBackupRefusesProtectedDestinations(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := ResolveLocation("data", keyFile, database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = InitConsoleAt(location); err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{database, keyFile, database + "-wal", database + "-shm", database + ".lock"} {
		if err = BackupAt(location, output); err == nil || !strings.Contains(err.Error(), "backup destination must be new") {
			t.Fatalf("backup must refuse %s: %v", filepath.Base(output), err)
		}
	}
}

func TestSQLitePathLifecycle(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := ResolveLocation("data", keyFile, database, false)
	if err != nil {
		t.Fatal(err)
	}
	password, err := InitConsoleAt(location)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "backup.tar")
	if err = BackupAt(location, archive); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(archive); err != nil {
		t.Fatal("backup archive missing")
	}
	restoredDatabase := filepath.Join(root, "restored.db")
	restored, err := ResolveLocation("data", keyFile, restoredDatabase, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = RestoreAt(restored, archive); err != nil {
		t.Fatal(err)
	}
	store, err := OpenAt(restored)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Password(password) {
		t.Fatal("restored installation lost its administrator")
	}
	store.Close()
	if err = RestoreAt(restored, archive); err == nil || !strings.Contains(err.Error(), "restore target must not exist") {
		t.Fatal("restore must not overwrite an existing target")
	}
	result, err := UpgradeConsoleAt(restored, filepath.Join(root, "unused.tar"))
	if err != nil || result.Result != "already_current" {
		t.Fatal("upgrade must report already_current")
	}
	if err = ResetAdminPasswordAt(restored, "a-new-password"); err != nil {
		t.Fatal(err)
	}
	store, err = OpenAt(restored)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Password("a-new-password") {
		t.Fatal("password reset not visible")
	}
	store.Close()
	otherArchive := filepath.Join(root, "backup2.tar")
	if err = BackupAt(restored, otherArchive); err != nil {
		t.Fatal("backup after restore failed")
	}
}

func digestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
