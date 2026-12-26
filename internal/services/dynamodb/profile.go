package dynamodb

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// OpenSession adapts the public profile and its vault payload to the native
// DynamoDB session. The vault payload contains the secret access key and the
// optional STS session token. Neither value is part of connections.Profile.
func OpenSession(ctx context.Context, p connections.Profile, encoded string) (contract.Session, error) {
	p, err := connections.NormalizeProfile(p)
	if err != nil {
		return nil, err
	}
	if p.Kind != connections.DynamoDB || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	cfg, err := connections.DynamoDBProfileConfig(p)
	if err != nil {
		return nil, err
	}
	secret, token, err := connections.DecodeDynamoDBCredentials(encoded)
	if err != nil {
		return nil, err
	}
	session, err := OpenScopedSession(ctx, p.ID, cfg, secret, token)
	if err != nil {
		return nil, err
	}
	return session, nil
}
