// Package ids makes and checks Pharos IDs: a prefix, an underscore and a ULID.
// The format is defined in docs/contracts.md section 2.
package ids

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	alphabet  = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // Crockford base 32: no I, L, O or U
	maxUnixMS = 1<<48 - 1

	// LocalTenant and LocalUser are the fixed IDs of standalone mode.
	LocalTenant = "ten_local"
	LocalUser   = "usr_local"
)

var (
	prefixes = []string{"ten", "usr", "dev", "ses", "act", "ver", "evt", "fnd", "apr", "inc", "evd"}
	// \z is the very end of the text. The first character is at most 7,
	// because 26 characters could otherwise hold more than 128 bits.
	pattern = regexp.MustCompile(`\A(` + strings.Join(prefixes, "|") + `)_[0-7][0-9A-HJKMNP-TV-Z]{25}\z`)
)

// New makes a new ID from the current time and the system's random source.
func New(prefix string) (string, error) {
	var random [10]byte
	// crypto/rand.Read never returns an error. It stops the program if the
	// system has no randomness, which is safer than a predictable ID.
	_, _ = rand.Read(random[:])
	return build(prefix, time.Now().UnixMilli(), random)
}

// Valid reports whether id is a well-formed Pharos ID.
func Valid(id string) bool {
	return id == LocalTenant || id == LocalUser || pattern.MatchString(id)
}

func build(prefix string, unixMS int64, random [10]byte) (string, error) {
	if !slices.Contains(prefixes, prefix) {
		return "", fmt.Errorf("unknown ID prefix %q", prefix)
	}
	if unixMS < 0 || unixMS > maxUnixMS {
		return "", fmt.Errorf("time %d does not fit in an ID", unixMS)
	}
	value := new(big.Int).Lsh(big.NewInt(unixMS), 80)
	value.Or(value, new(big.Int).SetBytes(random[:]))

	var out [26]byte
	base, digit := big.NewInt(32), new(big.Int)
	for i := len(out) - 1; i >= 0; i-- {
		value.DivMod(value, base, digit)
		out[i] = alphabet[digit.Int64()]
	}
	return prefix + "_" + string(out[:]), nil
}
