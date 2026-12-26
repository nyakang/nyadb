package dynamodb

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Session captures the original region, endpoint, principal and TLS policy.
// Public generations belong to dbruntime; this internal adapter never publishes.
type Session struct {
	mu                               sync.Mutex
	profileID                        int64
	config                           connections.DynamoDBConfig
	secret, token, binding, security string
	tlsConfig                        *tls.Config
	ctx                              context.Context
	cancel                           context.CancelFunc
	closed                           bool
	closeDone                        chan struct{}
	work                             sync.WaitGroup
	leases                           map[*queryLease]bool
	documents                        map[*dataLease]bool
}

func OpenScopedSession(ctx context.Context, profileID int64, cfg connections.DynamoDBConfig, secret, token string) (*Session, error) {
	if ctx == nil || profileID <= 0 {
		return nil, ErrInvalid
	}
	cfg, e := connections.NormalizeDynamoDBConfig(cfg)
	if e != nil {
		return nil, e
	}
	if e = connections.ValidateDynamoDBSecrets(secret, token); e != nil {
		return nil, e
	}
	policy, security, e := loadTLS(cfg)
	if e != nil {
		return nil, e
	}
	c, e := openCaptured(ctx, cfg, secret, token, policy, security)
	if e != nil {
		return nil, e
	}
	c.Close()
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	raw, _ := json.Marshal(struct {
		Config                  connections.DynamoDBConfig
		Secret, Token, Security string
	}{cfg, secret, token, security})
	digest := sha256.Sum256(raw)
	root, cancel := context.WithCancel(context.Background())
	return &Session{profileID: profileID, config: cfg, secret: secret, token: token, binding: hex.EncodeToString(digest[:]), security: security, tlsConfig: policy, ctx: root, cancel: cancel, closeDone: make(chan struct{}), leases: make(map[*queryLease]bool)}, nil
}
func (s *Session) ProfileID() int64   { return s.profileID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Capabilities() contract.Capabilities {
	return contract.Capabilities{Query: true, Objects: true, Documents: true, Metadata: true, Count: true, FieldChunks: true, EditableTables: true}
}
func (s *Session) Alive() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }
func (s *Session) Namespace(region string) contract.NamespaceRef {
	if region != "" && region != s.config.Region {
		return contract.NamespaceRef{}
	}
	return contract.NamespaceRef{ProfileID: s.profileID, Catalog: s.config.Region}
}
func (s *Session) checkNamespace(n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n != s.Namespace("") {
		return ErrInvalid
	}
	return nil
}
func (s *Session) request(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, contract.ErrRevoked
	}
	if e := ctx.Err(); e != nil {
		return nil, nil, e
	}
	s.work.Add(1)
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	return child, func() { stop(); cancel(); s.work.Done() }, nil
}
func (s *Session) open(ctx context.Context) (*Client, error) {
	s.mu.Lock()
	cfg, secret, token, closed, policy, security := s.config, s.secret, s.token, s.closed, s.tlsConfig, s.security
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	c, e := openCaptured(ctx, cfg, secret, token, policy, security)
	if e != nil {
		return nil, e
	}
	if !s.Alive() || ctx.Err() != nil {
		c.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, contract.ErrRevoked
	}
	return c, nil
}
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		<-s.closeDone
		return nil
	}
	s.closed = true
	s.secret = ""
	s.token = ""
	s.cancel()
	leases := make([]*queryLease, 0, len(s.leases))
	for l := range s.leases {
		leases = append(leases, l)
	}
	documents := make([]*dataLease, 0, len(s.documents))
	for l := range s.documents {
		documents = append(documents, l)
	}
	s.mu.Unlock()
	for _, l := range documents {
		l.Close()
	}
	for _, l := range leases {
		l.Release()
	}
	s.work.Wait()
	s.mu.Lock()
	s.tlsConfig = nil
	s.mu.Unlock()
	close(s.closeDone)
	return nil
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)
var _ contract.MetadataProvider = (*Session)(nil)
