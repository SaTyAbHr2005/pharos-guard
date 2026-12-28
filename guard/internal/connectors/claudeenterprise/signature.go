package claudeenterprise

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxAge       = 5 * time.Minute
	minSecret    = 16
	maxSignature = 4096 // characters of the header
)

// None of these errors repeats a header or a secret.
var (
	ErrSecret    = errors.New("a signing secret has to be whsec_ and at least 16 bytes in standard base64")
	ErrHeaders   = errors.New("a header of the signature is missing or malformed")
	ErrTime      = errors.New("the time of the request is more than 5 minutes off")
	ErrSignature = errors.New("no signature fits")
)

// Headers are the three headers of a signed request (Standard Webhooks).
type Headers struct{ ID, Timestamp, Signature string }

// ParseSecret reads a signing secret the way the vendor shows it.
func ParseSecret(text string) ([]byte, error) {
	encoded, found := strings.CutPrefix(text, "whsec_")
	secret, ok := decodeBase64(encoded)
	if !found || !ok || len(secret) < minSecret {
		return nil, ErrSecret
	}
	return secret, nil
}

// decodeBase64 is strict. The decoder of Go skips line breaks by itself.
func decodeBase64(text string) ([]byte, bool) {
	data, err := base64.StdEncoding.Strict().DecodeString(text)
	return data, err == nil && !strings.ContainsAny(text, "\r\n")
}

var (
	requestID = regexp.MustCompile(`\A[!-~]{1,256}\z`)
	seconds   = regexp.MustCompile(`\A[1-9][0-9]{0,11}\z`)
)

// Check looks at the form of the headers and at the time. It needs no body, so
// it comes before the body is read.
func (h Headers) Check(now time.Time) error {
	if _, err := h.signatures(); err != nil {
		return err
	}
	unix, err := strconv.ParseInt(h.Timestamp, 10, 64)
	if err != nil {
		return ErrHeaders
	}
	if off := now.Sub(time.Unix(unix, 0)); off > maxAge || off < -maxAge {
		return ErrTime
	}
	return nil
}

// signatures returns the signatures that this version of the format knows.
func (h Headers) signatures() ([][]byte, error) {
	if !requestID.MatchString(h.ID) || !seconds.MatchString(h.Timestamp) || len(h.Signature) > maxSignature {
		return nil, ErrHeaders
	}
	var found [][]byte
	for one := range strings.SplitSeq(h.Signature, " ") {
		encoded, known := strings.CutPrefix(one, "v1,")
		if signature, ok := decodeBase64(encoded); known && ok && len(signature) == sha256.Size {
			found = append(found, signature)
		}
	}
	if len(found) == 0 {
		return nil, ErrHeaders
	}
	return found, nil
}

// Verify checks the signature over the raw body. One right signature with one of
// the secrets is enough. It does not look at the time, so Check has to come first.
func (h Headers) Verify(secrets [][]byte, body []byte) error {
	signatures, err := h.signatures()
	if err != nil {
		return err
	}
	if len(secrets) == 0 {
		return ErrSecret
	}
	fits := false
	for _, secret := range secrets {
		if len(secret) < minSecret {
			return ErrSecret
		}
		sum := hmac.New(sha256.New, secret)
		sum.Write([]byte(h.ID + "." + h.Timestamp + "."))
		sum.Write(body)
		want := sum.Sum(nil)
		// No early end, so the time does not say which one was right.
		for _, signature := range signatures {
			fits = hmac.Equal(want, signature) || fits
		}
	}
	if !fits {
		return ErrSignature
	}
	return nil
}
