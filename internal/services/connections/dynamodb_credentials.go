package connections

import (
	"encoding/base64"
	"strings"
)

// A vault entry represents one complete signing identity. Keeping both secrets
// in one entry prevents a failed token update from mixing credential versions.
// Encoding only frames the values. The result itself must be treated as secret.
const dynamoCredentialPrefix = "dynamodb:v1:"

func EncodeDynamoDBCredentials(secret, token string) (string, error) {
	secret, token = strings.TrimSpace(secret), strings.TrimSpace(token)
	if err := ValidateDynamoDBSecrets(secret, token); err != nil {
		return "", err
	}
	// Control characters, including the delimiter, are invalid in either value.
	return dynamoCredentialPrefix + base64.RawURLEncoding.EncodeToString([]byte(secret+"\x00"+token)), nil
}

// DecodeDynamoDBCredentials treats an absent vault entry as an empty draft.
// Reject malformed entries without passing decoder errors or secrets to the UI.
func DecodeDynamoDBCredentials(encoded string) (secret, token string, err error) {
	if encoded == "" {
		return "", "", nil
	}
	raw, ok := strings.CutPrefix(encoded, dynamoCredentialPrefix)
	if !ok || len(raw) > base64.RawURLEncoding.EncodedLen(4096+1+16384) || strings.ContainsAny(raw, "\r\n") {
		return "", "", ErrInvalid
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil {
		return "", "", ErrInvalid
	}
	secret, token, ok = strings.Cut(string(b), "\x00")
	if !ok || strings.TrimSpace(secret) != secret || strings.TrimSpace(token) != token || ValidateDynamoDBSecrets(secret, token) != nil {
		return "", "", ErrInvalid
	}
	return secret, token, nil
}
