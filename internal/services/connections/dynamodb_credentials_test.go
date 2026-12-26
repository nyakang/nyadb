package connections_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDynamoDBCredentialPairIsAtomicAndStrict(t *testing.T) {
	for _, token := range []string{"", "temporary+/=:", strings.Repeat("x", 16384)} {
		v, err := connections.EncodeDynamoDBCredentials("  key+/=  ", token)
		if err != nil {
			t.Fatal(err)
		}
		key, got, err := connections.DecodeDynamoDBCredentials(v)
		if err != nil || key != "key+/=" || got != token {
			t.Fatal("credential pair changed")
		}
	}
	if k, v, e := connections.DecodeDynamoDBCredentials(""); e != nil || k != "" || v != "" {
		t.Fatal("absent credential")
	}
	for _, pair := range [][2]string{{" ", "token"}, {"k\x00x", ""}, {"key", "token\nother"}} {
		if _, e := connections.EncodeDynamoDBCredentials(pair[0], pair[1]); !errors.Is(e, connections.ErrInvalid) {
			t.Fatal("invalid credential pair accepted")
		}
	}
	pack := func(raw string) string { return "dynamodb:v1:" + base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	for _, v := range []string{"plain", "dynamodb:v2:invalid", pack("key"), pack("\x00token"), pack("key\x00a\x00b"), pack("key\x00") + "\n", pack("key\x00" + strings.Repeat("x", 16385))} {
		if k, s, e := connections.DecodeDynamoDBCredentials(v); e != connections.ErrInvalid || k != "" || s != "" {
			t.Fatal("malformed credential exposed")
		}
	}
}
