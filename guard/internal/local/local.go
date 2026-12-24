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

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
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
	Policies       []contracts.Policy
	Token          string
	DeviceID       string
	BufferKey      []byte // 32 bytes, encrypts waiting events
	FingerprintKey []byte // 32 bytes, for the keyed hash in events
	KeysProtected  string // "dpapi" or "file"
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

// Folder returns the folder of the current user, ~/.pharos.
func Folder() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pharos"), nil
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
	return Read(folder)
}

// Read reads everything and never makes or changes a file.
func Read(folder string) (*Files, error) {
	files, err := readParts(folder, "")
	if err != nil {
		return nil, err
	}
	policies := filepath.Join(files.Folder, "policies")
	if err := checkPrivate(policies, fs.ModeDir); err != nil {
		return nil, named(policies, err)
	}
	files.Policies, err = readPolicies(policies, maxPolicies, readPrivate)
	if err != nil {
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

// SaveRecord keeps how a connector was installed, so that it can be undone.
func SaveRecord(folder, connector string, data []byte) error {
	if err := RemoveRecord(folder, connector); err != nil {
		return err
	}
	return create(recordPath(folder, connector), func(temporary string) error { return writeNew(temporary, data) })
}

// ReadRecord returns what SaveRecord kept, or nothing.
func ReadRecord(folder, connector string) ([]byte, error) {
	path := recordPath(folder, connector)
	data, err := readPrivate(path, maxFileSize)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, named(path, err)
	}
	return data, nil
}

// RemoveRecord forgets it.
func RemoveRecord(folder, connector string) error {
	path := recordPath(folder, connector)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return named(path, err)
	}
	return nil
}

func recordPath(folder, connector string) string {
	return filepath.Join(folder, "install-"+connector+".json")
}
