package local

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	serverNote     = "server"
	serverKeysNote = "server-keys"
	bundleNote     = "bundle"
	// A bundle has at most 16 MiB. The envelope around it is a third larger.
	maxEnvelope = 24 << 20
)

// Server is what an enrolled device knows about its server.
type Server struct {
	Address     string   `json:"address"`
	TenantID    string   `json:"tenant_id"`
	UserID      string   `json:"user_id"`
	DeviceID    string   `json:"device_id"`
	Groups      []string `json:"groups"`
	SigningKeys []string `json:"signing_keys"` // for bundles

	// FormerDevices are the IDs that this device had before for the same person. Its
	// last orders can name one of them.
	FormerDevices []string `json:"former_devices,omitzero"`

	Key ed25519.PrivateKey `json:"-"` // of the device
}

const maxFormer = 10 // IDs of a device

// Bundle is an accepted bundle.
type Bundle struct {
	contracts.Bundle
	envelope []byte
}

// Actor names the person and the device in every event.
func (f *Files) Actor() contracts.Actor {
	if f.Server == nil {
		return contracts.Actor{UserID: ids.LocalUser, DeviceID: f.DeviceID, Groups: []string{}, IdentitySource: "os_user"}
	}
	return contracts.Actor{UserID: f.Server.UserID, DeviceID: f.Server.DeviceID, Groups: f.Server.Groups, IdentitySource: "enrolled"}
}

// TenantID is the company of this device.
func (f *Files) TenantID() string {
	if f.Server == nil {
		return ids.LocalTenant
	}
	return f.Server.TenantID
}

// LevelsNote is the file that remembers the last known levels of the connectors.
const LevelsNote = "levels"

// Enroll keeps what the server answered. The keys go first, so that a device
// never counts as enrolled without them.
func Enroll(folder string, server Server, fingerprintKey []byte) error {
	if len(server.Key) != ed25519.PrivateKeySize || len(fingerprintKey) != keySize {
		return errors.New("the keys for the server have the wrong length")
	}
	if err := server.check(); err != nil {
		return err
	}
	sealed, err := protect(slices.Concat(server.Key.Seed(), fingerprintKey))
	if err != nil {
		return err
	}
	data, err := json.Marshal(base64.StdEncoding.EncodeToString(sealed))
	if err != nil {
		return err
	}
	if err := SaveNote(folder, serverKeysNote, data); err != nil {
		return err
	}
	// The server does not know the connectors of this device yet, so the next start
	// reports them again.
	if err := RemoveNote(folder, LevelsNote); err != nil {
		return err
	}
	// Policies that the new keys do not open would stop the next start. The server
	// sends its newest ones again.
	if data, err := readNote(folder, bundleNote, maxEnvelope); err != nil || data != nil {
		if err == nil {
			_, err = server.CheckBundle(data, 0)
		}
		if err != nil {
			if err := RemoveNote(folder, bundleNote); err != nil {
				return err
			}
		}
	}
	// Stops of another person are not about this one. For the same person they stay
	// until the server sends new ones, so that nobody gets rid of a stop this way.
	server.FormerDevices = nil
	if before, _, err := ReadServer(folder, false); err == nil && before != nil {
		if before.TenantID != server.TenantID || before.UserID != server.UserID {
			if err := RemoveNote(folder, ordersNote); err != nil {
				return err
			}
		} else {
			former := append(slices.Clone(before.FormerDevices), before.DeviceID)
			former = slices.DeleteFunc(former, func(id string) bool { return id == server.DeviceID })
			server.FormerDevices = former[max(0, len(former)-maxFormer):]
		}
	}
	return SaveServer(folder, server)
}

// SaveServer keeps a change, such as other groups or signing keys.
func SaveServer(folder string, server Server) error {
	data, err := json.Marshal(server)
	if err != nil {
		return err
	}
	return SaveNote(folder, serverNote, data)
}

func (s Server) check() error {
	keys, err := envelope.Keys(s.SigningKeys)
	if err != nil || len(keys) == 0 || !strings.HasPrefix(s.TenantID, "ten_") || !strings.HasPrefix(s.UserID, "usr_") ||
		!strings.HasPrefix(s.DeviceID, "dev_") || !ids.Valid(s.TenantID) || !ids.Valid(s.UserID) || !ids.Valid(s.DeviceID) ||
		slices.ContainsFunc(s.FormerDevices, func(id string) bool { return !isID(id, "dev_") }) || len(s.FormerDevices) > maxFormer ||
		s.TenantID == ids.LocalTenant || s.UserID == ids.LocalUser || s.Address == "" || s.Groups == nil {
		return errors.New("this is not the answer of a Pharos server")
	}
	return nil
}

// ReadServer returns nothing on a device that is not enrolled. Without the keys
// it is enough to read the bundle.
func ReadServer(folder string, withKeys bool) (server *Server, fingerprintKey []byte, err error) {
	data, err := ReadNote(folder, serverNote)
	if err != nil || data == nil {
		return nil, nil, err
	}
	server = &Server{}
	if err := json.Unmarshal(data, server, json.RejectUnknownMembers(true)); err != nil {
		return nil, nil, errors.New(serverNote + ".json: damaged")
	}
	if err := server.check(); err != nil {
		return nil, nil, errors.New(serverNote + ".json: damaged")
	}
	if !withKeys {
		return server, nil, nil
	}
	data, err = ReadNote(folder, serverKeysNote)
	if err != nil {
		return nil, nil, err
	}
	var text string
	damaged := errors.New(serverKeysNote + ".json: damaged, or made on another machine")
	if json.Unmarshal(data, &text) != nil {
		return nil, nil, damaged
	}
	sealed, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, nil, damaged
	}
	keys, err := unprotect(sealed)
	if err != nil || len(keys) != ed25519.SeedSize+keySize {
		return nil, nil, damaged
	}
	server.Key = ed25519.NewKeyFromSeed(keys[:ed25519.SeedSize])
	return server, keys[ed25519.SeedSize:], nil
}

// CheckBundle says whether this device may use a bundle. newerThan is the number
// of the one that it has.
func (s Server) CheckBundle(data []byte, newerThan int64) (*Bundle, error) {
	trusted, err := envelope.Keys(s.SigningKeys)
	if err != nil {
		return nil, err
	}
	payload, err := envelope.Open(envelope.Bundle, data, trusted)
	if err != nil {
		return nil, err
	}
	found, err := contracts.Decode[contracts.Bundle](payload)
	if err != nil {
		return nil, err
	}
	if found.TenantID != s.TenantID {
		return nil, errors.New("the bundle belongs to another company")
	}
	if found.BundleVersion <= newerThan {
		return nil, errors.New("the bundle is not newer")
	}
	// After it was accepted, only the keys that it names count. Without a
	// signature of one of them, this device could not open it again.
	named, err := envelope.Keys(found.SigningKeys)
	if err != nil {
		return nil, err
	}
	if _, err := envelope.Open(envelope.Bundle, data, named); err != nil {
		return nil, errors.New("the bundle is not signed by a key that it names")
	}
	if err := CheckSettings(found.Settings); err != nil {
		return nil, err
	}
	return &Bundle{found, data}, nil
}

// SaveBundle keeps an accepted bundle for the next start.
func SaveBundle(folder string, server *Server, bundle *Bundle) error {
	if err := SaveNote(folder, bundleNote, bundle.envelope); err != nil {
		return err
	}
	server.SigningKeys = bundle.SigningKeys
	return SaveServer(folder, *server)
}

// useServer replaces what the server decides on an enrolled device. Before the
// first bundle has arrived, the files of the person stay in use.
func (f *Files) useServer(withKeys bool) error {
	server, fingerprintKey, err := ReadServer(f.Folder, withKeys)
	if err != nil || server == nil {
		return err
	}
	f.Server = server
	if withKeys {
		f.DeviceID, f.FingerprintKey = server.DeviceID, fingerprintKey
	}
	data, err := readNote(f.Folder, bundleNote, maxEnvelope)
	if err != nil || data == nil {
		return err
	}
	bundle, err := server.CheckBundle(data, 0)
	if err != nil {
		return errors.New(bundleNote + ".json: " + err.Error())
	}
	f.Settings, f.Policies, f.BundleVersion = bundle.Settings, bundle.Policies, bundle.BundleVersion
	return nil
}

// ForCaller returns the files with the settings of the server, for a caller that
// has to decide by itself. When they cannot be read, nothing is known.
func (f Files) ForCaller() Files {
	if f.useServer(false) != nil {
		f.Settings = contracts.Settings{}
	}
	return f
}
