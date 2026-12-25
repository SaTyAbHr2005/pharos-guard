// Package store keeps session labels and the events that wait on this machine.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the driver named "sqlite"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	schemaVersion    = 5
	sealVersion      = 1 // of the encrypted events. It stays, so that old ones can be read
	keySize          = 32
	defaultMaxEvents = 100_000
	defaultMaxBytes  = 256 << 20
	keyCheck         = "pharos edge store"
)

// Labels and links in sessions are not encrypted. Events are, except for the
// columns that are needed to count, find and drop them.
const schema = `
CREATE TABLE state (
	tenant_id     TEXT    NOT NULL PRIMARY KEY,
	device_id     TEXT    NOT NULL,
	key_check     BLOB    NOT NULL,
	last_sequence INTEGER NOT NULL DEFAULT 0,
	waiting       INTEGER NOT NULL DEFAULT 0,
	waiting_bytes INTEGER NOT NULL DEFAULT 0,
	dropped       INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE sessions (
	tenant_id         TEXT    NOT NULL REFERENCES state (tenant_id),
	session_id        TEXT    NOT NULL,
	parent_session_id TEXT,
	labels            INTEGER NOT NULL CHECK (labels BETWEEN 0 AND 15),
	PRIMARY KEY (tenant_id, session_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX sessions_by_parent ON sessions (tenant_id, parent_session_id);
CREATE TABLE events (
	tenant_id       TEXT    NOT NULL REFERENCES state (tenant_id),
	device_sequence INTEGER NOT NULL,
	event_id        TEXT    NOT NULL,
	droppable       INTEGER NOT NULL,
	size            INTEGER NOT NULL,
	ciphertext      BLOB    NOT NULL,
	PRIMARY KEY (tenant_id, device_sequence),
	UNIQUE (tenant_id, event_id)
) STRICT;
CREATE INDEX events_to_drop ON events (tenant_id, droppable, device_sequence, size);
PRAGMA user_version = 1;`

// second came with version 2. The path of a mark is encrypted, because the name
// of a private file can be private too. The name of its row is a keyed hash.
const second = `
CREATE TABLE marks (
	tenant_id TEXT    NOT NULL REFERENCES state (tenant_id),
	name      BLOB    NOT NULL,
	path      BLOB    NOT NULL,
	labels    INTEGER NOT NULL CHECK (labels BETWEEN 1 AND 15),
	until     INTEGER NOT NULL,
	PRIMARY KEY (tenant_id, name)
) STRICT, WITHOUT ROWID;
CREATE TABLE effects (
	tenant_id  TEXT    NOT NULL REFERENCES state (tenant_id),
	session_id TEXT    NOT NULL,
	at         INTEGER NOT NULL,
	type       TEXT    NOT NULL,
	count      INTEGER NOT NULL
) STRICT;
CREATE INDEX effects_by_session ON effects (tenant_id, session_id, at);
CREATE INDEX effects_by_time ON effects (tenant_id, at);
PRAGMA user_version = 2;`

// third came with version 3. It holds the labels that a session has only because
// something was not checked. They have the same bits as the others.
const third = `
ALTER TABLE sessions ADD COLUMN unchecked INTEGER NOT NULL DEFAULT 0 CHECK (unchecked BETWEEN 0 AND 15);
PRAGMA user_version = 3;`

// fourth came with version 4. It says that a text in the session seemed to give
// orders to the agent.
const fourth = `
ALTER TABLE sessions ADD COLUMN orders INTEGER NOT NULL DEFAULT 0 CHECK (orders IN (0, 1));
PRAGMA user_version = 4;`

// fifth came with version 5: evidence for incidents, when the newest orders of the
// server were made, and the parents that a session had before it named another one.
const fifth = `
ALTER TABLE state ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE state ADD COLUMN orders_at TEXT NOT NULL DEFAULT '';
ALTER TABLE state ADD COLUMN evidence_bytes INTEGER NOT NULL DEFAULT 0;
CREATE TABLE evidence (
	number    INTEGER NOT NULL PRIMARY KEY,
	tenant_id TEXT    NOT NULL REFERENCES state (tenant_id),
	event_id  TEXT    NOT NULL,
	made      INTEGER NOT NULL,
	until     INTEGER NOT NULL,
	size      INTEGER NOT NULL,
	content   BLOB    NOT NULL,
	UNIQUE (tenant_id, event_id)
) STRICT;
CREATE INDEX evidence_by_time ON evidence (tenant_id, until, made, size);
CREATE TABLE former_parents (
	tenant_id         TEXT NOT NULL REFERENCES state (tenant_id),
	session_id        TEXT NOT NULL,
	parent_session_id TEXT NOT NULL,
	PRIMARY KEY (tenant_id, session_id, parent_session_id)
) STRICT, WITHOUT ROWID;
PRAGMA user_version = 5;`

var (
	errNew         = errors.New("store: the database holds nothing for this company yet. Start Pharos again first")
	errOtherDevice = errors.New("store: the database belongs to another device. If it was enrolled just now, start Pharos again first")
)

var errReadOnly = errors.New("store: opened for reading only")

// Options says how to open a store.
type Options struct {
	Path      string // the database file
	TenantID  string
	DeviceID  string
	Key       []byte // 32 bytes, encrypts the events
	MaxEvents int    // 0 means the default
	ReadOnly  bool
	// UserID is the person in the events that the store makes itself. Empty means
	// standalone mode.
	UserID string
	// From is a tenant whose session labels this one takes over when it is new.
	From string
}

// Store is one open database. It is safe for use by several goroutines.
type Store struct {
	writer    *sql.DB // one connection. Nil when the store is only read
	reader    *sql.DB
	sealer    cipher.AEAD
	tenant    string
	device    string
	from      string
	actor     contracts.Actor
	maxEvents int64
	maxBytes  int64
	// Shorter in tests.
	maxEvidence int64

	markKey []byte
	marks   marks
}

// Health is what the status command shows.
type Health struct {
	Waiting      int64
	Dropped      int64
	LastSequence int64
}

// Open opens the database and makes it when it does not exist.
func Open(ctx context.Context, options Options) (*Store, error) {
	if len(options.Key) != keySize {
		return nil, fmt.Errorf("store: the key must have %d bytes", keySize)
	}
	if !validID(options.TenantID, "ten_") || !validID(options.DeviceID, "dev_") {
		return nil, errors.New("store: the tenant or device ID is not valid")
	}
	if options.MaxEvents < 0 {
		return nil, errors.New("store: the event limit is negative")
	}
	// SQLite would stop reading the name at a zero byte and open another file.
	if options.Path == "" || strings.ContainsRune(options.Path, 0) {
		return nil, errors.New("store: the file name is not valid")
	}
	path, err := filepath.Abs(options.Path)
	if err != nil {
		return nil, errors.New("store: the file name cannot be resolved")
	}
	block, err := aes.NewCipher(options.Key)
	if err != nil {
		return nil, errors.New("store: the key cannot be used")
	}
	sealer, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}

	markKey := hmac.New(sha256.New, options.Key)
	markKey.Write([]byte("pharos marks"))
	s := &Store{
		markKey: markKey.Sum(nil),
		sealer:  sealer, tenant: options.TenantID, device: options.DeviceID,
		maxEvents: int64(options.MaxEvents), maxBytes: defaultMaxBytes, maxEvidence: maxEvidenceTotal, from: options.From,
		actor: contracts.Actor{UserID: ids.LocalUser, DeviceID: options.DeviceID, Groups: []string{}, IdentitySource: "os_user"},
	}
	if options.UserID != "" {
		s.actor.UserID, s.actor.IdentitySource = options.UserID, "enrolled"
	}
	if s.maxEvents == 0 {
		s.maxEvents = defaultMaxEvents
	}
	if !options.ReadOnly {
		if err := protect(path); err != nil {
			return nil, err
		}
		if s.writer, err = connect(path, "rw", 1); err != nil {
			return nil, err
		}
		if err := s.prepare(ctx); err != nil {
			return nil, errors.Join(err, s.Close())
		}
	}
	if s.reader, err = connect(path, "ro", 4); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	if err := s.verify(ctx); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	if err := s.loadMarks(ctx); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// protect makes the file and lets only this user read it. SQLite gives its
// -wal and -shm files the same rights as the database. On Windows the access
// list of the folder does this. A file that exists is not opened here: closing
// it would end the locks that this process holds on it through SQLite.
func protect(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		err = file.Close()
	} else if info, missing := os.Lstat(path); missing == nil {
		// It exists. Systems report a folder in this place in different ways.
		if !info.Mode().IsRegular() {
			return errors.New("store: the database is not a normal file")
		}
		err = nil
	}
	if err != nil {
		return withoutPath("the database file cannot be made", err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Chmod(path+suffix, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return withoutPath("the database file cannot be protected", err)
		}
	}
	return nil
}

// withoutPath keeps the reason of a file error and leaves out the file name.
func withoutPath(what string, err error) error {
	var pathError *fs.PathError
	if errors.As(err, &pathError) {
		err = pathError.Err
	}
	return fmt.Errorf("store: %s: %w", what, err)
}

// connect sets every connection up in the same way, also one that database/sql
// opens later. fullfsync matters only on macOS, where a normal sync can leave
// data in the disk's own memory.
func connect(path, mode string, connections int) (*sql.DB, error) {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // file:///C:/folder/edge.db
	}
	name := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{
		"mode":    {mode},
		"_txlock": {"immediate"},
		"_pragma": {
			"busy_timeout(2000)", "foreign_keys(ON)", "secure_delete(ON)",
			"trusted_schema(OFF)", "synchronous(FULL)", "fullfsync(ON)",
		},
	}.Encode()}
	db, err := sql.Open("sqlite", name.String())
	if err != nil {
		return nil, errors.New("store: the database cannot be opened")
	}
	db.SetMaxOpenConns(connections)
	db.SetMaxIdleConns(connections)
	return db, nil
}

// prepare makes the tables of a new database and this tenant's row.
func (s *Store) prepare(ctx context.Context) error {
	if _, err := readVersion(ctx, s.writer); err != nil {
		return err
	}
	var damage string
	if err := s.writer.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&damage); err != nil {
		return fmt.Errorf("store: the database cannot be checked: %w", err)
	}
	if damage != "ok" {
		return errors.New("store: the database is damaged")
	}
	var mode string
	if err := s.writer.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&mode); err != nil {
		return fmt.Errorf("store: the write-ahead log cannot be used: %w", err)
	}
	if mode != "wal" {
		return errors.New("store: the write-ahead log cannot be used here")
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit

	// Another process may have made the tables since the first look.
	version, err := readVersion(ctx, tx)
	if err != nil {
		return err
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, schema); err != nil {
			return fmt.Errorf("store: the tables cannot be made: %w", err)
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, second); err != nil {
			return fmt.Errorf("store: the tables cannot be brought up to date: %w", err)
		}
	}
	if version < 3 {
		if _, err := tx.ExecContext(ctx, third); err != nil {
			return fmt.Errorf("store: the tables cannot be brought up to date: %w", err)
		}
	}
	if version < 4 {
		if _, err := tx.ExecContext(ctx, fourth); err != nil {
			return fmt.Errorf("store: the tables cannot be brought up to date: %w", err)
		}
	}
	if version < 5 {
		if _, err := tx.ExecContext(ctx, fifth); err != nil {
			return fmt.Errorf("store: the tables cannot be brought up to date: %w", err)
		}
	}
	added, err := tx.ExecContext(ctx,
		"INSERT INTO state (tenant_id, device_id, key_check) VALUES (?, ?, ?) ON CONFLICT (tenant_id) DO NOTHING",
		s.tenant, s.device, s.seal([]byte(keyCheck), 0, "key_check"))
	if err != nil {
		return fmt.Errorf("store: the key check cannot be stored: %w", err)
	}
	if rows, err := added.RowsAffected(); err != nil || rows > 0 && s.from != "" {
		// Sessions that are open while a device enrols must not forget what they read.
		_, copyErr := tx.ExecContext(ctx, `INSERT INTO sessions (tenant_id, session_id, parent_session_id, labels, unchecked, orders)
SELECT ?, session_id, parent_session_id, labels, unchecked, orders FROM sessions WHERE tenant_id = ?`, s.tenant, s.from)
		_, marksErr := tx.ExecContext(ctx, `INSERT INTO marks (tenant_id, name, path, labels, until)
SELECT ?, name, path, labels, until FROM marks WHERE tenant_id = ?`, s.tenant, s.from)
		_, parentsErr := tx.ExecContext(ctx, `INSERT INTO former_parents (tenant_id, session_id, parent_session_id)
SELECT ?, session_id, parent_session_id FROM former_parents WHERE tenant_id = ?`, s.tenant, s.from)
		if err = errors.Join(err, copyErr, marksErr, parentsErr); err != nil {
			return fmt.Errorf("store: the sessions cannot be taken over: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM marks WHERE tenant_id = ? AND until <= ?", s.tenant, time.Now().Unix()); err != nil {
		return fmt.Errorf("store: old marks cannot be deleted: %w", err)
	}
	if err := s.changePerson(ctx, tx); err != nil {
		return err
	}
	if s.from != "" {
		if err := s.changeDevice(ctx, tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// changeDevice is for a device that enrolled again under a new ID. Nobody takes
// the events of the old one any more, so they are lost, and that is recorded.
func (s *Store) changeDevice(ctx context.Context, tx *sql.Tx) error {
	var device string
	var b buffer
	err := tx.QueryRowContext(ctx, "SELECT device_id, waiting, dropped FROM state WHERE tenant_id = ?", s.tenant).
		Scan(&device, &b.waiting, &b.dropped)
	if err != nil {
		return fmt.Errorf("store: the device cannot be read: %w", err)
	}
	if device == s.device {
		return nil
	}
	lost := b.waiting
	b = buffer{dropped: b.dropped + lost}
	if _, err := tx.ExecContext(ctx, "DELETE FROM events WHERE tenant_id = ?", s.tenant); err != nil {
		return fmt.Errorf("store: the old events cannot be deleted: %w", err)
	}
	if lost > 0 {
		if err := s.insertBufferFull(ctx, tx, contracts.Version, lost, &b); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE state SET device_id = ?, key_check = ?, dropped = ?,
	waiting = ?, waiting_bytes = ?, last_sequence = ? WHERE tenant_id = ?`,
		s.device, s.seal([]byte(keyCheck), 0, "key_check"), b.dropped, b.waiting, b.bytes, b.last, s.tenant)
	if err != nil {
		return fmt.Errorf("store: the new device cannot be stored: %w", err)
	}
	return nil
}

// verify refuses a database that this program, device or key does not fit.
func (s *Store) verify(ctx context.Context) error {
	version, err := readVersion(ctx, s.reader)
	if err != nil {
		return err
	}
	switch version {
	case 0:
		return errors.New("store: the database is empty")
	case 1: // only when it is opened for reading
		return errors.New("store: the database is from an older version. Start Pharos again first")
	}
	var device string
	var check []byte
	err = s.reader.QueryRowContext(ctx, "SELECT device_id, key_check FROM state WHERE tenant_id = ?", s.tenant).
		Scan(&device, &check)
	if errors.Is(err, sql.ErrNoRows) {
		return errNew
	}
	if err != nil {
		return fmt.Errorf("store: the key check cannot be read: %w", err)
	}
	if device != s.device {
		return errOtherDevice
	}
	if text, err := s.unseal(check, 0, "key_check"); err != nil || string(text) != keyCheck {
		return errors.New("store: the key does not fit this database")
	}
	return nil
}

// querier is a connection pool or a transaction.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readVersion returns 0 for a new database, and an error for one that this
// program did not make or that a newer program changed.
func readVersion(ctx context.Context, from querier) (int64, error) {
	var version, objects int64
	err := from.QueryRowContext(ctx, "SELECT user_version, (SELECT count(*) FROM sqlite_schema) FROM pragma_user_version").
		Scan(&version, &objects)
	if err != nil {
		return 0, fmt.Errorf("store: the database cannot be read: %w", err)
	}
	if (version < 1 || version > schemaVersion) && (version != 0 || objects != 0) {
		return 0, fmt.Errorf("store: the database has version %d, this program needs %d", version, schemaVersion)
	}
	return version, nil
}

func validID(id, prefix string) bool { return strings.HasPrefix(id, prefix) && ids.Valid(id) }

// Close closes the database.
func (s *Store) Close() error {
	var failed []error
	// The writer closes last. It then moves its log into the database.
	for _, db := range []*sql.DB{s.reader, s.writer} {
		if db != nil {
			failed = append(failed, db.Close())
		}
	}
	return errors.Join(failed...)
}

// Health counts what is waiting and what was dropped.
func (s *Store) Health(ctx context.Context) (Health, error) {
	var health Health
	err := s.reader.QueryRowContext(ctx, "SELECT waiting, dropped, last_sequence FROM state WHERE tenant_id = ?", s.tenant).
		Scan(&health.Waiting, &health.Dropped, &health.LastSequence)
	if err != nil {
		return Health{}, fmt.Errorf("store: the events cannot be counted: %w", err)
	}
	return health, nil
}
