// Package local reads and makes the files that Pharos keeps on this machine.
// Its errors name a file, never its content and never the full path, because
// that path holds the name of the user.
package local

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

// DefaultPort is where the local API listens when the settings name no port.
const DefaultPort = 47600

const (
	keySize = 32
	// keysHeader is the first line of the key file, so that its format can
	// change later. It also names the protection, because a file from another
	// kind of system cannot be read here.
	keysHeader = "pharos-edge keys v1 " + protection + "\n"
)

var (
	tokenPattern = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
	errRelative  = errors.New("the Pharos folder needs an absolute path")
)

// Files is everything the edge needs from its own folder.
type Files struct {
	Folder         string // absolute
	Settings       contracts.Settings
	Port           int
	Language       string // of the texts for the person. ReadForCaller does not check it
	Policies       []contracts.Policy
	Token          string
	DeviceID       string
	BufferKey      []byte  // 32 bytes, encrypts waiting events
	FingerprintKey []byte  // 32 bytes, for the keyed hash in events
	KeysProtected  string  // "dpapi" or "file"
	Server         *Server // nil in standalone mode
	BundleVersion  int64   // 0 without a bundle
}

// parts are the single files in the folder: how each one is made and read.
var parts = []struct {
	name  string
	limit int64
	make  func(path string) error
	parse func(files *Files, data []byte) error
}{
	{"settings.json", maxSettingsSize, makeSettings, parseSettings},
	{"token", maxFileSize, makeToken, parseToken},
	{"device", maxFileSize, makeDevice, parseDevice},
	{"keys", maxFileSize, makeKeys, parseKeys},
}

// HomeFromEnvironment is only for tests, which need a pretend home folder.
var HomeFromEnvironment = false

// Folder returns the folder of the current user, ~/.pharos. It asks the system
// for the home folder, because an agent can change the environment of a hook and
// lead it to another folder with a false edge.
func Folder() (string, error) {
	home, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pharos"), nil
}

// Home returns the home folder of the current user, as the system knows it.
func Home() (string, error) {
	if HomeFromEnvironment {
		return os.UserHomeDir()
	}
	return systemHome()
}

// Open makes what is missing and reads everything. A file that exists is never
// replaced, also when it is damaged.
func Open(folder string) (*Files, error) {
	if !filepath.IsAbs(folder) {
		return nil, errRelative
	}
	folder = filepath.Clean(folder)
	if err := makeFolder(folder); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, named(folder, err)
	}
	err := checkPrivate(folder, fs.ModeDir)
	if errors.Is(err, errShared) {
		err = makePrivate(folder)
	}
	if err != nil {
		return nil, named(folder, err)
	}
	for _, part := range parts {
		if err := create(filepath.Join(folder, part.name), part.make); err != nil {
			return nil, err
		}
	}
	if err := create(filepath.Join(folder, "policies"), makePolicies); err != nil {
		return nil, err
	}
	if err := addPolicies(folder); err != nil {
		return nil, err
	}
	return Read(folder)
}

// Read reads everything and never makes or changes a file.
func Read(folder string) (*Files, error) {
	files, err := readParts(folder, "")
	if err != nil {
		return nil, err
	}
	if err := words.Check(files.Language); err != nil {
		return nil, named("settings.json", err)
	}
	policies := filepath.Join(files.Folder, "policies")
	if err := checkPrivate(policies, fs.ModeDir); err != nil {
		return nil, named(policies, err)
	}
	files.Policies, err = readPolicies(policies, maxPolicies, readPrivate)
	if err != nil {
		return nil, err
	}
	if err := files.useServer(true); err != nil {
		return nil, err
	}
	return files, nil
}

// ReadForCaller reads what a program needs to call the edge: the settings, the
// token and the device. It leaves the keys alone.
func ReadForCaller(folder string) (*Files, error) { return readParts(folder, "keys") }

func readParts(folder, except string) (*Files, error) {
	if !filepath.IsAbs(folder) {
		return nil, errRelative
	}
	files := &Files{Folder: filepath.Clean(folder), KeysProtected: protection}
	if err := checkPrivate(files.Folder, fs.ModeDir); err != nil {
		return nil, named(files.Folder, err)
	}
	for _, part := range parts {
		if part.name == except {
			continue
		}
		path := filepath.Join(files.Folder, part.name)
		data, err := readPrivate(path, part.limit)
		if err == nil {
			err = part.parse(files, data)
		}
		if err != nil {
			return nil, named(path, err)
		}
	}
	return files, nil
}

func makeToken(path string) error {
	var random [32]byte
	// crypto/rand.Read never returns an error. It stops the program instead.
	_, _ = rand.Read(random[:])
	return writeNew(path, []byte(hex.EncodeToString(random[:])))
}

func parseToken(files *Files, data []byte) error {
	if !tokenPattern.Match(data) {
		return errors.New("damaged: it is not 64 hexadecimal characters")
	}
	files.Token = string(data)
	return nil
}

func makeDevice(path string) error {
	id, err := ids.New("dev")
	if err != nil {
		return err
	}
	return writeNew(path, []byte(id))
}

func parseDevice(files *Files, data []byte) error {
	id := string(data)
	if !strings.HasPrefix(id, "dev_") || !ids.Valid(id) {
		return errors.New("damaged: it is not a device ID")
	}
	files.DeviceID = id
	return nil
}

func makeKeys(path string) error {
	var keys [2 * keySize]byte
	_, _ = rand.Read(keys[:])
	sealed, err := protect(keys[:])
	if err != nil {
		return fmt.Errorf("the keys cannot be protected: %w", err)
	}
	return writeNew(path, append([]byte(keysHeader), sealed...))
}

func parseKeys(files *Files, data []byte) error {
	sealed, found := bytes.CutPrefix(data, []byte(keysHeader))
	if !found {
		return errors.New("damaged, or made by another version or system")
	}
	keys, err := unprotect(sealed)
	if err != nil {
		return fmt.Errorf("the keys cannot be decrypted: %w", err)
	}
	if len(keys) != 2*keySize {
		return errors.New("damaged: the keys have the wrong length")
	}
	// The third index stops an append to the first key from changing the second.
	files.BufferKey, files.FingerprintKey = keys[:keySize:keySize], keys[keySize:]
	return nil
}

// SaveNote keeps a small file in the folder, such as how a connector was
// installed. It replaces an older one in one step, so nobody finds it missing.
func SaveNote(folder, name string, data []byte) error {
	path := notePath(folder, name)
	temporary := path + ".tmp-" + rand.Text()
	err := writeNew(temporary, data)
	if err == nil {
		err = retry(func() error { return os.Rename(temporary, path) })
	}
	if err = errors.Join(err, os.RemoveAll(temporary)); err != nil {
		return named(path, err)
	}
	return nil
}

// KeepNote is like SaveNote, but an older note stays as it is.
func KeepNote(folder, name string, data []byte) error {
	return create(notePath(folder, name), func(temporary string) error { return writeNew(temporary, data) })
}

// Protect encrypts a login like the keys of Pharos, and Unprotect opens it.
func Protect(data []byte) ([]byte, error) { return protect(data) }

// Unprotect opens what Protect made for the same person on the same machine.
func Unprotect(data []byte) ([]byte, error) { return unprotect(data) }

// Describe says where the JSON of a settings file is wrong, without a value.
func Describe(data []byte, err error) error { return describe(data, err) }

// ReadNote returns what SaveNote kept, or nothing.
func ReadNote(folder, name string) ([]byte, error) { return readNote(folder, name, maxFileSize) }

func readNote(folder, name string, limit int64) ([]byte, error) {
	path := notePath(folder, name)
	var data []byte
	err := retry(func() (err error) {
		data, err = readPrivate(path, limit)
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, named(path, err)
	}
	return data, nil
}

// RemoveNote forgets it.
func RemoveNote(folder, name string) error {
	path := notePath(folder, name)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return named(path, err)
	}
	return nil
}

func notePath(folder, name string) string { return filepath.Join(folder, name+".json") }

// AddMissed remembers that a session did something while the edge did not
// answer. It makes the folder when Pharos never ran here.
func AddMissed(folder, session string) error {
	if !filepath.IsAbs(folder) || !ids.Valid(session) {
		return errors.New("the session cannot be remembered")
	}
	below := filepath.Join(folder, "missed")
	for _, place := range []string{folder, below} {
		if err := makeFolder(place); err != nil && !errors.Is(err, fs.ErrExist) {
			return named(place, err)
		}
	}
	file, err := os.OpenFile(filepath.Join(below, session), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return named(session, err)
	}
	return file.Close()
}

const agentsKept = 30 * 24 * time.Hour

var plainID = regexp.MustCompile(`\A[A-Za-z0-9-]{8,64}\z`)

// KeepMain remembers the main session of a sub-agent, for a vendor that says it only
// when the sub-agent starts. The first answer counts. Both IDs are the vendor's.
func KeepMain(folder, agent, session string) error {
	if !filepath.IsAbs(folder) || !plainID.MatchString(agent) || !plainID.MatchString(session) {
		return errors.New("the sub-agent cannot be remembered")
	}
	below := filepath.Join(folder, "agents")
	for _, place := range []string{folder, below} {
		if err := makeFolder(place); err != nil && !errors.Is(err, fs.ErrExist) {
			return named(place, err)
		}
	}
	old, err := os.ReadDir(below)
	if err != nil {
		return named(below, err)
	}
	for _, one := range old {
		if info, err := one.Info(); err == nil && time.Since(info.ModTime()) > agentsKept {
			_ = os.Remove(filepath.Join(below, one.Name())) // the next sub-agent tries again
		}
	}
	return create(filepath.Join(below, agent), func(temporary string) error { return writeNew(temporary, []byte(session)) })
}

// MainOf returns what KeepMain has kept, or nothing.
func MainOf(folder, agent string) string {
	if !plainID.MatchString(agent) {
		return ""
	}
	data, err := readPrivate(filepath.Join(folder, "agents", agent), 64)
	if err != nil || !plainID.Match(data) {
		return ""
	}
	return string(data)
}

// WasMissed says whether AddMissed was called for this session. When that
// cannot be found out, it was.
func WasMissed(folder, session string) bool {
	_, err := os.Lstat(filepath.Join(folder, "missed", session))
	return !errors.Is(err, fs.ErrNotExist)
}

// ForgetMissed is for after the labels of the session were stored.
func ForgetMissed(folder, session string) error {
	path := filepath.Join(folder, "missed", session)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return named(path, err)
	}
	return nil
}
