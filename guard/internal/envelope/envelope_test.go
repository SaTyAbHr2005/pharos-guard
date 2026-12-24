package envelope

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"os"
	"reflect"
	"strings"
	"testing"
)

type shared struct {
	Seed           []byte         `json:"seed"`
	PublicKey      string         `json:"public_key"`
	OtherPublicKey string         `json:"other_public_key"`
	PayloadType    string         `json:"payload_type"`
	Payload        string         `json:"payload"`
	KeyID          string         `json:"keyid"`
	Envelope       map[string]any `json:"envelope"`
}

func read(t *testing.T) (shared, ed25519.PrivateKey, []ed25519.PublicKey) {
	t.Helper()
	data, err := os.ReadFile("../../../contracts/testvalues/envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	var found shared
	if err := json.Unmarshal(data, &found); err != nil {
		t.Fatal(err)
	}
	keys, err := Keys([]string{found.PublicKey})
	if err != nil {
		t.Fatal(err)
	}
	return found, ed25519.NewKeyFromSeed(found.Seed), keys
}

func TestExampleOfTheSpecification(t *testing.T) {
	const want = "DSSEv1 29 http://example.com/HelloWorld 11 hello world"
	if got := string(toSign("http://example.com/HelloWorld", []byte("hello world"))); got != want {
		t.Errorf("got %q", got)
	}
}

func TestBothLanguagesMakeTheSameEnvelope(t *testing.T) {
	found, key, keys := read(t)
	made, err := Seal(found.PayloadType, found.KeyID, []byte(found.Payload), key)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(made, &got); err != nil || !reflect.DeepEqual(got, found.Envelope) {
		t.Errorf("got %s", made)
	}
	if payload, err := Open(found.PayloadType, made, keys); err != nil || string(payload) != found.Payload {
		t.Errorf("got %s, %v", payload, err)
	}
	// The other form of base64, a wrong signature before the right one, and a new field
	text := strings.Replace(string(made), `"signatures":[`, `"more":1,"signatures":[{"sig":"`+base64.StdEncoding.EncodeToString(make([]byte, 64))+`"},`, 1)
	text = strings.NewReplacer("+/", "-_", "+", "-").Replace(strings.Replace(text, "+json", "PLUSjson", 1))
	if _, err := Open(found.PayloadType, []byte(strings.Replace(text, "PLUSjson", "+json", 1)), keys); err != nil {
		t.Error(err)
	}
}

func TestRefused(t *testing.T) {
	found, key, keys := read(t)
	good, _ := Seal(found.PayloadType, "", []byte(found.Payload), key)
	other, _ := Keys([]string{found.OtherPublicKey})
	swap := func(from, to string) []byte { return []byte(strings.Replace(string(good), from, to, 1)) }
	for name, test := range map[string]struct {
		kind string
		data []byte
		keys []ed25519.PublicKey
	}{
		"another key":       {found.PayloadType, good, other},
		"no key":            {found.PayloadType, good, nil},
		"an empty key":      {found.PayloadType, good, []ed25519.PublicKey{{}}},
		"another kind":      {EventBatch, good, keys},
		"a changed kind":    {EventBatch, swap("bundle", "event-batch"), keys},
		"a changed text":    {found.PayloadType, swap(`"payload":"e`, `"payload":"f`), keys},
		"no signature":      {found.PayloadType, []byte(`{"payload":"","payloadType":"` + found.PayloadType + `","signatures":[]}`), keys},
		"the payload twice": {found.PayloadType, swap(`{"payload"`, `{"payload":"e30=","payload"`), keys},
		"not JSON":          {found.PayloadType, []byte("x"), keys},
		"not base64":        {found.PayloadType, swap(`"payload":"`, `"payload":"!`), keys},
	} {
		if payload, err := Open(test.kind, test.data, test.keys); err == nil || payload != nil {
			t.Errorf("%s: got %s", name, payload)
		}
	}
	if _, err := Keys([]string{"AAAA"}); err == nil {
		t.Error("a short key was accepted")
	}
}
