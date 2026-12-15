package relay

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/argon2"
)

// errIncorrectEncryptionKey marks the existing key-seal failure so callers can
// classify it without parsing error text. Its message stays user-visible.
var errIncorrectEncryptionKey = errors.New("incorrect encryption key")

type Store struct {
	DB            *sql.DB
	Key           []byte
	Schema        int
	locks         []*os.File
	clock         func() time.Time
	clockMu       sync.RWMutex
	effectiveTime time.Time
	clockWarned   bool
}

func (store *Store) now() time.Time {
	if store.Schema >= 3 {
		store.clockMu.RLock()
		defer store.clockMu.RUnlock()
		return store.effectiveTime
	}
	return store.wallTime()
}

func (store *Store) wallTime() time.Time {
	if store.clock != nil {
		return store.clock().UTC()
	}
	return time.Now().UTC()
}

func lockDirectory(directory string) (*os.File, error) {
	return lockFile(filepath.Join(directory, ".lock"))
}

func lockFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, errors.New("installation is in use")
	}
	return file, nil
}

// installationLocks holds every lock guarding one installation. The boolean
// per path records whether this operation created the lock file, so failed
// initialization can restore an empty data directory without touching locks
// owned by another running instance.
type installationLocks struct {
	files   []*os.File
	created []string
}

func acquireInstallationLocks(location Location) (*installationLocks, error) {
	locks := &installationLocks{}
	var paths []string
	if location.Custom {
		paths = []string{location.Database + ".lock"}
	} else {
		paths = []string{filepath.Join(location.DataDir, ".lock"), location.Database + ".lock"}
	}
	for _, path := range paths {
		_, statErr := os.Stat(path)
		existed := statErr == nil
		file, err := lockFile(path)
		if err != nil {
			locks.close()
			locks.removeCreated()
			return nil, err
		}
		locks.files = append(locks.files, file)
		if !existed {
			locks.created = append(locks.created, path)
		}
	}
	return locks, nil
}

func (locks *installationLocks) close() {
	for _, file := range locks.files {
		file.Close()
	}
	locks.files = nil
}

func (locks *installationLocks) removeCreated() {
	for _, path := range locks.created {
		os.Remove(path)
	}
	locks.created = nil
}

// tightenInstallation enforces private permissions on an opened installation.
// New files are created 0600/0700, but an installation may predate that rule or
// inherit wider permissions from its filesystem; widening is never continued.
func tightenInstallation(location Location) error {
	paths := []string{location.Database, location.KeyFile, location.Database + "-wal", location.Database + "-shm", location.Database + ".lock"}
	if !location.Custom {
		paths = append(paths, filepath.Join(location.DataDir, ".lock"))
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return errors.New("installation permissions cannot be inspected")
		}
		if info.Mode().Perm()&0077 == 0 {
			continue
		}
		if err := os.Chmod(path, 0600); err != nil {
			return errors.New("installation permissions cannot be tightened")
		}
	}
	if location.Custom {
		return nil
	}
	if info, err := os.Stat(location.DataDir); err == nil && info.IsDir() && info.Mode().Perm()&0077 != 0 {
		if err := os.Chmod(location.DataDir, 0700); err != nil {
			return errors.New("installation permissions cannot be tightened")
		}
	}
	return nil
}

func database(directory string) (*sql.DB, error) {
	filename, err := filepath.Abs(filepath.Join(directory, "relay.db"))
	if err != nil {
		return nil, err
	}
	return openDatabase(filename, "WAL")
}

func openDatabase(filename, journalMode string) (*sql.DB, error) {
	destination := url.URL{Scheme: "file", Path: filepath.ToSlash(filename), RawQuery: "_busy_timeout=2000&_foreign_keys=on&_journal_mode=" + journalMode + "&_synchronous=FULL"}
	db, err := sql.Open("sqlite3", destination.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

const legacySchema = `CREATE TABLE meta(version INTEGER NOT NULL, sentinel BLOB NOT NULL);
CREATE TABLE admin(salt BLOB NOT NULL, hash BLOB NOT NULL);
CREATE TABLE upstream(id INTEGER PRIMARY KEY CHECK(id=1), url TEXT NOT NULL, token BLOB NOT NULL, enabled INTEGER NOT NULL, revision INTEGER NOT NULL);
CREATE TABLE models(alias TEXT PRIMARY KEY, model TEXT NOT NULL, enabled INTEGER NOT NULL);
CREATE TABLE app_keys(id TEXT PRIMARY KEY, name TEXT NOT NULL, digest BLOB UNIQUE NOT NULL, hint TEXT NOT NULL, enabled INTEGER NOT NULL, created TEXT NOT NULL);
CREATE TABLE requests(id TEXT PRIMARY KEY, time TEXT NOT NULL, key_id TEXT, alias TEXT, model TEXT, stream INTEGER NOT NULL, revision INTEGER, state TEXT NOT NULL, error_code TEXT NOT NULL, upstream_status INTEGER, duration_ms INTEGER, prompt_tokens INTEGER, completion_tokens INTEGER, total_tokens INTEGER);`

const configurationSchema = `CREATE TABLE upstream(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE NOT NULL, url TEXT NOT NULL, token BLOB NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), revision INTEGER NOT NULL, execution_revision INTEGER NOT NULL);
CREATE TABLE models(alias TEXT PRIMARY KEY, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), revision INTEGER NOT NULL, legacy_remote_model TEXT);
CREATE TABLE route_candidates(alias TEXT NOT NULL REFERENCES models(alias), upstream_id INTEGER NOT NULL REFERENCES upstream(id), remote_model TEXT NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), priority INTEGER NOT NULL CHECK(priority BETWEEN 0 AND 100), weight INTEGER NOT NULL CHECK(weight BETWEEN 1 AND 100), execution_revision INTEGER NOT NULL, PRIMARY KEY(alias,upstream_id));`

// modelsKindUpgrade introduces the schema 5 endpoint-capability column. It is
// the single source of the ALTER so fresh installations and every explicit
// upgrade path produce the identical column definition. configurationSchema
// itself stays untouched: the schema 1→2 conversion inserts into models
// positionally.
const modelsKindUpgrade = "ALTER TABLE models ADD COLUMN kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings'));"

const evidenceSchema = `CREATE TABLE upstream_checks(id INTEGER PRIMARY KEY AUTOINCREMENT, upstream_id INTEGER NOT NULL REFERENCES upstream(id), execution_revision INTEGER NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT, duration_ms INTEGER, error_code TEXT NOT NULL, upstream_status INTEGER);
CREATE TABLE request_attempts(request_id TEXT NOT NULL REFERENCES requests(id), ordinal INTEGER NOT NULL CHECK(ordinal BETWEEN 1 AND 3), upstream_id INTEGER NOT NULL, upstream_name TEXT NOT NULL, remote_model TEXT NOT NULL, upstream_revision INTEGER NOT NULL, upstream_execution_revision INTEGER NOT NULL, candidate_execution_revision INTEGER NOT NULL, started_at TEXT NOT NULL, finished_at TEXT, duration_ms INTEGER, state TEXT NOT NULL, error_code TEXT NOT NULL, upstream_status INTEGER, prompt_tokens INTEGER, completion_tokens INTEGER, total_tokens INTEGER, PRIMARY KEY(request_id,ordinal));
CREATE TABLE request_route_decisions(request_id TEXT NOT NULL REFERENCES requests(id), selection_round INTEGER NOT NULL, upstream_id INTEGER NOT NULL, snapshot_enabled INTEGER NOT NULL, snapshot_priority INTEGER NOT NULL, snapshot_weight INTEGER NOT NULL, reason TEXT NOT NULL, observed_at TEXT NOT NULL, cooldown_until TEXT, PRIMARY KEY(request_id,selection_round,upstream_id));
CREATE INDEX attempts_upstream ON request_attempts(upstream_id,started_at);
CREATE INDEX checks_upstream ON upstream_checks(upstream_id,id);`

const requestUpgrade = `ALTER TABLE requests ADD COLUMN evidence_version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE requests ADD COLUMN config_revision INTEGER;
ALTER TABLE requests ADD COLUMN model_revision INTEGER;
ALTER TABLE requests ADD COLUMN committed_at TEXT;
ALTER TABLE requests ADD COLUMN successful_upstream_id INTEGER;
ALTER TABLE requests ADD COLUMN attempts_complete INTEGER NOT NULL DEFAULT 0;`

const schema = `CREATE TABLE meta(version INTEGER NOT NULL, sentinel BLOB NOT NULL, config_revision INTEGER NOT NULL DEFAULT 1);
CREATE TABLE admin(salt BLOB NOT NULL, hash BLOB NOT NULL);
CREATE TABLE app_keys(id TEXT PRIMARY KEY, name TEXT NOT NULL, digest BLOB UNIQUE NOT NULL, hint TEXT NOT NULL, enabled INTEGER NOT NULL, created TEXT NOT NULL);
CREATE TABLE requests(id TEXT PRIMARY KEY, time TEXT NOT NULL, key_id TEXT, alias TEXT, model TEXT, stream INTEGER NOT NULL, revision INTEGER, state TEXT NOT NULL, error_code TEXT NOT NULL, upstream_status INTEGER, duration_ms INTEGER, prompt_tokens INTEGER, completion_tokens INTEGER, total_tokens INTEGER);` + configurationSchema + requestUpgrade + evidenceSchema

// currentSchema is the newest storage version this binary creates or upgrades
// to. It advances with the newest migration and is independent of any single
// capability's milestone (the video levels are declared in video_schema.go).
// CurrentSchema is the newest storage version this binary creates or upgrades
// to; the command contract and the serve gate read it instead of a literal.
const CurrentSchema = 13

const currentSchema = CurrentSchema

func Init(directory, keyFile string) (string, error) {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return "", err
	}
	return initSchemaAt(location, 2)
}

func InitConsole(directory, keyFile string) (string, error) {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return "", err
	}
	return initSchemaAt(location, currentSchema)
}

// InitConsoleAt initializes an installation at an already resolved location.
// Custom locations must point at a database file that does not exist yet.
func InitConsoleAt(location Location) (string, error) {
	return initSchemaAt(location, currentSchema)
}

func initSchemaAt(location Location, version int) (string, error) {
	if err := validateSeparate(location.KeyFile, location.Database); err != nil {
		return "", err
	}
	if location.Custom {
		if _, err := os.Lstat(location.Database); err == nil {
			return "", errors.New("SQLITE_PATH target must not exist")
		} else if !os.IsNotExist(err) {
			return "", errors.New("SQLITE_PATH target must not exist")
		}
	} else {
		if err := os.MkdirAll(location.DataDir, 0700); err != nil {
			return "", err
		}
		entries, err := os.ReadDir(location.DataDir)
		if err != nil || len(entries) != 0 {
			return "", errors.New("data directory must be empty")
		}
		if err = os.Chmod(location.DataDir, 0700); err != nil {
			return "", err
		}
	}
	locks, err := acquireInstallationLocks(location)
	if err != nil {
		return "", err
	}
	defer locks.close()
	temporary := ""
	createdKey := false
	linked := false
	cleanup := func() {
		if linked {
			os.Remove(location.Database)
			linked = false
		}
		if temporary != "" {
			os.Remove(temporary)
		}
		if createdKey {
			os.Remove(location.KeyFile)
			createdKey = false
		}
		locks.close()
		locks.removeCreated()
	}
	key := make([]byte, 32)
	secret := randomSecret(32)
	copy(key, digest(secret))
	keyHandle, err := os.OpenFile(location.KeyFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		cleanup()
		return "", errors.New("key file must be new")
	}
	createdKey = true
	if _, err = keyHandle.Write(key); err != nil {
		keyHandle.Close()
		cleanup()
		return "", err
	}
	if err = keyHandle.Sync(); err != nil {
		keyHandle.Close()
		cleanup()
		return "", err
	}
	if err = keyHandle.Close(); err != nil {
		cleanup()
		return "", err
	}
	temporary = location.Database + ".init-" + randomSecret(9) + ".tmp"
	db, err := openDatabase(temporary, "DELETE")
	if err != nil {
		cleanup()
		return "", err
	}
	// Schema 6 rebuilds the models table; the rename inside the rebuild must
	// not rewrite child REFERENCES clauses, so connection-level foreign keys
	// stay off for the whole initialization transaction. The database is empty
	// during creation, and foreign_key_check runs after the commit below.
	if version >= videoKindSchemaLevel {
		if _, err = db.Exec("PRAGMA foreign_keys=OFF"); err != nil {
			db.Close()
			cleanup()
			return "", err
		}
	}
	transaction, err := db.Begin()
	if err != nil {
		db.Close()
		cleanup()
		return "", err
	}
	if _, err = transaction.Exec(schema); err != nil {
		transaction.Rollback()
		db.Close()
		cleanup()
		return "", err
	}
	sentinel, err := seal(key, "model-relay-v1", "installation")
	if err != nil {
		transaction.Rollback()
		db.Close()
		cleanup()
		return "", err
	}
	password := randomSecret(32)
	salt := digest(randomSecret(16))[:16]
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	if _, err = transaction.Exec("INSERT INTO meta(version,sentinel) VALUES(?,?); INSERT INTO admin VALUES(?,?)", version, sentinel, salt, hash); err != nil {
		transaction.Rollback()
		db.Close()
		cleanup()
		return "", err
	}
	if version >= 3 {
		if err = createConsole(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
		if _, err := transaction.Exec("DELETE FROM resource_limits WHERE owner_type='tenant' AND owner_id='legacy'; DELETE FROM memberships WHERE tenant_id='legacy'; DELETE FROM tenants WHERE id='legacy'"); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= 4 {
		if err = createFavorites(transaction); err != nil {
			return "", err
		}
	}
	if version >= 5 {
		if _, err = transaction.Exec(modelsKindUpgrade); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= videoKindSchemaLevel {
		if err = rebuildModelsForVideo(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
		if err = createVideoSchema(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= 7 {
		if err = upgradeModelIdentity(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= 8 {
		// Schema 8 orchestration only: the shared kind rebuild, DDL and probes
		// are owned by speech_schema.go; this path just calls the one step.
		if err = applySpeechSchema(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= videoProviderSchemaLevel {
		// Schema 9 is the same ALTER set the explicit upgrade executes; one
		// source keeps fresh installs and migrated installs identical.
		if err = applyVideoProviderSchema(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= speechAsyncSchemaLevel {
		// Schema 10 is one pure CREATE TABLE/INDEX step; the same function runs
		// on the explicit upgrade path.
		if err = applySpeechAsyncSchema(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= speechCloneSchemaLevel {
		// Schema 11 is one pure CREATE TABLE/INDEX step; the same function runs
		// on the explicit upgrade path.
		if err = applySpeechCloneSchema(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= speechDesignSchemaLevel {
		// Schema 12 is one pure CREATE TABLE/INDEX step; the same function runs
		// on the explicit upgrade path.
		if err = applySpeechDesignSchema(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if version >= performanceSchemaLevel {
		// Schema 13 is a pure CREATE INDEX step over tables created above; the
		// same function runs on the explicit upgrade path.
		if err = applyPerformanceIndexes(transaction); err != nil {
			transaction.Rollback()
			db.Close()
			cleanup()
			return "", err
		}
	}
	if err = routingExtension(transaction, true); err != nil {
		transaction.Rollback()
		db.Close()
		cleanup()
		return "", err
	}
	if err = transaction.Commit(); err != nil {
		db.Close()
		cleanup()
		return "", err
	}
	if version >= videoKindSchemaLevel {
		// Restore the connection contract and prove the rebuild kept the
		// foreign-key graph consistent before the database is published.
		if _, err = db.Exec("PRAGMA foreign_keys=ON"); err != nil {
			db.Close()
			cleanup()
			return "", err
		}
		rows, err := db.Query("PRAGMA foreign_key_check")
		if err != nil {
			db.Close()
			cleanup()
			return "", errors.New("database foreign key check failed")
		}
		violated := rows.Next()
		err = rows.Err()
		rows.Close()
		if violated || err != nil {
			db.Close()
			cleanup()
			return "", errors.New("database foreign key check failed")
		}
	}
	var integrityResult string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&integrityResult); err != nil || integrityResult != "ok" {
		db.Close()
		cleanup()
		return "", errors.New("database integrity check failed")
	}
	if err = db.Close(); err != nil {
		cleanup()
		return "", err
	}
	if err = os.Chmod(temporary, 0600); err != nil {
		cleanup()
		return "", err
	}
	if err = os.Link(temporary, location.Database); err != nil {
		cleanup()
		if os.IsExist(err) {
			if location.Custom {
				return "", errors.New("SQLITE_PATH target must not exist")
			}
			return "", errors.New("data directory must be empty")
		}
		if unsupportedPublish(errorCause(err)) {
			return "", errors.New("filesystem does not support atomic exclusive publish")
		}
		return "", err
	}
	linked = true
	os.Remove(temporary)
	temporary = ""
	syncDirectory(filepath.Dir(location.Database))
	linked = false
	return password, nil
}

func errorCause(err error) error {
	if cause, ok := err.(*os.LinkError); ok && cause.Err != nil {
		return cause.Err
	}
	return err
}

func unsupportedPublish(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EXDEV)
}

func syncDirectory(directory string) {
	handle, err := os.Open(directory)
	if err != nil {
		return
	}
	_ = handle.Sync()
	handle.Close()
}

func Open(directory, keyFile string) (*Store, error) {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return nil, err
	}
	return openLocation(location, false)
}

// OpenAt opens an installation at an already resolved location.
func OpenAt(location Location) (*Store, error) {
	return openLocation(location, false)
}

func openInstallation(directory, keyFile string, allowLegacy bool) (*Store, error) {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return nil, err
	}
	return openLocation(location, allowLegacy)
}

func openLocation(location Location, allowLegacy bool) (*Store, error) {
	if err := validateSeparate(location.KeyFile, location.Database); err != nil {
		return nil, err
	}
	info, err := os.Lstat(location.Database)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("installation missing")
	}
	key, err := os.ReadFile(location.KeyFile)
	if err != nil || len(key) != 32 {
		return nil, errors.New("key file invalid")
	}
	locks, err := acquireInstallationLocks(location)
	if err != nil {
		return nil, err
	}
	db, err := openDatabase(location.Database, "WAL")
	if err != nil {
		locks.close()
		return nil, err
	}
	store := &Store{DB: db, Key: key, locks: locks.files}
	if err = tightenInstallation(location); err != nil {
		store.Close()
		return nil, err
	}
	var version int
	var sentinel []byte
	if err = db.QueryRow("SELECT version,sentinel FROM meta").Scan(&version, &sentinel); err != nil || (version < 1 || version > currentSchema) {
		store.Close()
		return nil, errors.New("unsupported or invalid database version")
	}
	store.Schema = version
	if version == 1 && !allowLegacy {
		store.Close()
		return nil, errors.New("storage schema 1 requires explicit upgrade --data-dir --key-file --output before serve")
	}
	plain, err := unseal(key, sentinel, "installation")
	if err != nil || plain != "model-relay-v1" {
		store.Close()
		return nil, errIncorrectEncryptionKey
	}
	if err = validateMaterial(db, key, version); err != nil {
		store.Close()
		return nil, err
	}
	if err = validateStorage(db, version); err != nil {
		store.Close()
		return nil, err
	}
	if err = store.ensureRouting(); err != nil {
		store.Close()
		return nil, err
	}
	if allowLegacy {
		return store, nil
	}
	if _, err = db.Exec("UPDATE requests SET state='process_interrupted',error_code='process_interrupted',duration_ms=NULL,attempts_complete=0 WHERE state='started'; UPDATE request_attempts SET state='process_interrupted',error_code='process_interrupted' WHERE finished_at IS NULL; UPDATE upstream_checks SET state='unknown',error_code='process_interrupted' WHERE finished_at IS NULL"); err != nil {
		store.Close()
		return nil, err
	}
	if version >= 3 {
		if err = store.recoverConsole(); err != nil {
			store.Close()
			return nil, err
		}
	}
	if version >= videoKindSchemaLevel {
		if err = store.recoverVideoTasks(); err != nil {
			store.Close()
			return nil, err
		}
	}
	if version >= speechAsyncSchemaLevel {
		if err = store.recoverSpeechAsyncTasks(); err != nil {
			store.Close()
			return nil, err
		}
	}
	if version >= speechCloneSchemaLevel {
		if err = store.recoverSpeechClones(); err != nil {
			store.Close()
			return nil, err
		}
	}
	if version >= speechDesignSchemaLevel {
		if err = store.recoverSpeechDesigns(); err != nil {
			store.Close()
			return nil, err
		}
	}
	return store, nil
}
func (store *Store) Close() error {
	err := store.DB.Close()
	for _, lock := range store.locks {
		if lockErr := lock.Close(); lockErr != nil && err == nil {
			err = lockErr
		}
	}
	store.locks = nil
	return err
}

// ResetAdminPassword requires the stopped installation's exclusive lock and
// encryption key. Restarting the service also discards existing login sessions.
func ResetAdminPassword(directory, keyFile, password string) error {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return err
	}
	return ResetAdminPasswordAt(location, password)
}

// ResetAdminPasswordAt resets the administrator password at an already
// resolved installation location.
func ResetAdminPasswordAt(location Location, password string) error {
	if len(password) > 1024 || strings.TrimSpace(password) == "" || strings.ContainsAny(password, "\r\n\x00") || !utf8.ValidString(password) {
		return errors.New("password must be one nonempty UTF-8 line of at most 1024 bytes")
	}
	store, err := openLocation(location, false)
	if err != nil {
		return err
	}
	defer store.Close()
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	salt := digest(randomSecret(16))[:16]
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	result, err := transaction.Exec("UPDATE admin SET salt=?,hash=?", salt, hash)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errors.New("installation must contain exactly one administrator")
	}
	if store.Schema >= 3 {
		if _, err := transaction.Exec("UPDATE users SET salt=?,hash=? WHERE id='platform-admin'", salt, hash); err != nil {
			return err
		}
	}
	return transaction.Commit()
}

func (store *Store) Password(value string) bool {
	var salt, hash []byte
	if store.DB.QueryRow("SELECT salt,hash FROM admin").Scan(&salt, &hash) != nil {
		return false
	}
	actual := argon2.IDKey([]byte(value), salt, 3, 64*1024, 1, 32)
	return subtle.ConstantTimeCompare(hash, actual) == 1
}

type Usage struct {
	Prompt     *int64 `json:"prompt_tokens"`
	Completion *int64 `json:"completion_tokens"`
	Total      *int64 `json:"total_tokens"`
}
type Record struct {
	ID       string `json:"id"`
	Time     string `json:"time"`
	KeyID    string `json:"key_id"`
	Alias    string `json:"alias"`
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Revision int64  `json:"revision"`
	State    string `json:"state"`
	Code     string `json:"error_code"`
	Status   *int   `json:"upstream_status"`
	Duration *int64 `json:"duration_ms"`
	Usage
	ConfigRevision     int64                  `json:"config_revision"`
	ModelRevision      int64                  `json:"model_revision"`
	SuccessfulUpstream *int64                 `json:"successful_upstream_id"`
	CommittedAt        *string                `json:"committed_at"`
	AttemptsComplete   bool                   `json:"attempts_complete"`
	EvidenceVersion    int                    `json:"evidence_version"`
	Attempts           []Attempt              `json:"attempts"`
	Decisions          []RouteDecision        `json:"selection_decisions"`
	UsageSummary       map[string]UsagePart   `json:"usage_summary"`
	RoutingEvidence    []SelectionObservation `json:"routing_decisions"`
	LatencyEvidence    []LatencyResult        `json:"latency_observations"`
}

// requestStartWriter is the write seam shared by the live database and the
// schema 7 request-start transaction.
type requestStartWriter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// requestStartColumns is the request row prefix shared by every schema.
const requestStartColumns = "id,time,key_id,alias,model,stream,revision,state,error_code,evidence_version,config_revision,model_revision"

// insertRequestStart writes the pure request-start INSERT. It owns persistence
// only: the stable identity snapshot already resolved by the identity module is
// passed as parameters, so this statement never reads configuration state and a
// change to the models schema cannot reach the request write boundary.
func (store *Store) insertRequestStart(ctx context.Context, writer requestStartWriter, record Record, modelID, displayName string) error {
	arguments := []any{record.ID, record.Time, record.KeyID, record.Alias, record.Model, record.Stream, record.Revision, record.ConfigRevision, record.ModelRevision}
	query := "INSERT INTO requests(" + requestStartColumns + ") VALUES(?,?,?,?,?,?,?,'started','',2,?,?)"
	if store.Schema >= 7 {
		query = "INSERT INTO requests(" + requestStartColumns + ",model_id,model_display_name) VALUES(?,?,?,?,?,?,?,'started','',2,?,?,?,?)"
		arguments = append(arguments, nullableText(modelID), nullableText(displayName))
	}
	_, err := writer.ExecContext(ctx, query, arguments...)
	return err
}

// nullableText stores an unresolved identity as NULL, the published "could not
// be determined" history, instead of an empty string that would look resolved.
func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// storageAttemptTimeout bounds one attempt at a request-path write. A wait
// that reaches it rolled the transaction back, so retryStorageWait can repeat
// the operation with a fresh deadline instead of failing the request.
const storageAttemptTimeout = 2 * time.Second

// storageAttempts bounds how long a request-path write waits out a busy single
// writer. Every attempt repeats a transaction that rolled back completely, so
// the exact clock value, the admission record and the settlement contract are
// unchanged; the retry only avoids turning a transient fsync or checkpoint
// stall into a failed request and a permanently degraded process.
const storageAttempts = 3

// transientStorageWait classifies a write error as the driver-neutral "rolled
// back while waiting" outcome rather than a storage fault. It lives beside the
// driver selection and the transaction budget in the storage layer, so the
// request-path policy only ever reasons about this one classification and never
// about the concrete driver's error type.
func transientStorageWait(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var sqliteError sqlite3.Error
	if errors.As(err, &sqliteError) {
		return sqliteError.Code == sqlite3.ErrBusy || sqliteError.Code == sqlite3.ErrLocked
	}
	return false
}

// retryStorageWait repeats one fully rolled-back write while the single writer
// is still busy at the deadline. Every operation it guards is idempotent:
// Start is a plain primary-key INSERT, Finish re-derives settlement from
// request_attempts and charge_entries, finishAttempt only updates a row whose
// finished_at is still NULL, and the clock UPDATE writes the same exact value.
// The retry is logged with its operation and underlying error class so the
// first host-side wait can be attributed even when it eventually succeeds.
func retryStorageWait(operation string, attempts int, action func() error) error {
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		err = action()
		if err == nil || !transientStorageWait(err) {
			return err
		}
		if attempt < attempts {
			log.Printf("storage_wait_retry operation=%s attempt=%d error=%s", operation, attempt, storageErrorText(err))
		}
	}
	return err
}

func (store *Store) Start(record Record) error {
	// The request-start seam in the identity module resolves the snapshot and
	// delegates the pure INSERT here, so request attribution, migration backfill
	// and reporting classification cannot diverge.
	return retryStorageWait("start", storageAttempts, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), storageAttemptTimeout)
		defer cancel()
		return store.startRequest(ctx, record)
	})
}
func (store *Store) Finish(record Record) error {
	return retryStorageWait("finish", storageAttempts, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), storageAttemptTimeout)
		defer cancel()
		return store.finishRequest(ctx, record)
	})
}
func (store *Store) finishRequest(ctx context.Context, record Record) error {
	transaction, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	usage, complete, err := aggregateUsage(transaction, record.ID)
	if err != nil {
		return err
	}
	query := "UPDATE requests SET state=?,error_code=?,model=?,revision=?,upstream_status=?,duration_ms=?,prompt_tokens=?,completion_tokens=?,total_tokens=?,successful_upstream_id=?,committed_at=?,attempts_complete=? WHERE id=?"
	if store.Schema >= 3 {
		query += " AND state='started'"
	}
	_, err = transaction.ExecContext(ctx, query, record.State, record.Code, record.Model, record.Revision, record.Status, record.Duration, usage.Prompt, usage.Completion, usage.Total, record.SuccessfulUpstream, record.CommittedAt, complete, record.ID)
	if err != nil {
		return err
	}
	if store.Schema >= 3 {
		if err := settleAdmission(transaction, record.ID); err != nil {
			return err
		}
	}
	return transaction.Commit()
}
