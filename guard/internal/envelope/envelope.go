// Package envelope signs and checks messages between a device and the server
// (DSSE with Ed25519, docs/contracts.md section 14).
package envelope

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The kinds of messages.
const (
	Bundle     = "application/vnd.pharos.bundle+json"
	Enrollment = "application/vnd.pharos.enrollment+json"
	EventBatch = "application/vnd.pharos.event-batch+json"
)

const maxSignatures = 10

var errForm = errors.New("this is not a signed envelope")

type signed struct {
	Payload     string      `json:"payload"`
	PayloadType string      `json:"payloadType"`
	Signatures  []signature `json:"signatures"`
}

type signature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"`
}

// Seal signs a payload with one key. name helps the reader to find that key.
func Seal(kind, name string, payload []byte, key ed25519.PrivateKey) ([]byte, error) {
	return json.Marshal(signed{
		Payload: base64.StdEncoding.EncodeToString(payload), PayloadType: kind,
		Signatures: []signature{{name, base64.StdEncoding.EncodeToString(ed25519.Sign(key, toSign(kind, payload)))}},
	})
}

// Open returns the exact bytes that one of the keys has signed.
func Open(kind string, data []byte, keys []ed25519.PublicKey) ([]byte, error) {
	var found signed
	if err := json.Unmarshal(data, &found); err != nil || len(found.Signatures) == 0 || len(found.Signatures) > maxSignatures {
		return nil, errForm
	}
	payload, err := decode(found.Payload)
	if err != nil {
		return nil, err
	}
	if found.PayloadType != kind {
		return nil, errors.New("the envelope holds something else")
	}
	message := toSign(kind, payload)
	for _, one := range found.Signatures {
		sig, err := decode(one.Sig)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(keys, func(key ed25519.PublicKey) bool {
			return len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message, sig)
		}) {
			return payload, nil
		}
	}
	return nil, errors.New("no signature is from a key that this device trusts")
}

// Keys reads public keys. All of them have to be right.
func Keys(texts []string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, text := range texts {
		key, err := decode(text)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, errors.New("this is not a public key")
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func toSign(kind string, payload []byte) []byte {
	return append(fmt.Appendf(nil, "DSSEv1 %d %s %d ", len(kind), kind, len(payload)), payload...)
}

// decode takes the standard and the URL-safe form, as the specification asks.
func decode(text string) ([]byte, error) {
	data, err := base64.StdEncoding.Strict().DecodeString(strings.NewReplacer("-", "+", "_", "/").Replace(text))
	if err != nil {
		return nil, errForm
	}
	return data, nil
}
