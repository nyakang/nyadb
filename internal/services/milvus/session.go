package milvus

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

// Session captures one original profile, endpoint, authentication and TLS policy.
// It is internal until provider and complete workbench workflows are accepted.
type Session struct {
	mu                        sync.Mutex
	profileID                 int64
	config                    connections.MilvusConfig
	secret, binding, security string
	managementBinding         string
	tlsConfig                 *tls.Config
	ctx                       context.Context
	cancel                    context.CancelFunc
	closed                    bool
	closeDone                 chan struct{}
	work                      sync.WaitGroup
	leases                    map[*queryLease]bool
	documents                 map[*dataLease]bool
	management                map[*objectManagementLease]bool
}

func OpenScopedSession(ctx context.Context, profileID int64, cfg connections.MilvusConfig, secret string) (*Session, error) {
	if ctx == nil || profileID <= 0 {
		return nil, ErrInvalid
	}
	cfg, err := connections.NormalizeMilvusConfig(cfg)
	if err != nil {
		return nil, err
	}
	if err = connections.ValidateMilvusCredential(cfg, secret); err != nil {
		return nil, err
	}
	policy, security, err := loadTLS(cfg)
	if err != nil {
		return nil, err
	}
	c, err := openCaptured(ctx, cfg, secret, policy, security)
	if err != nil {
		return nil, err
	}
	c.Close()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(struct {
		Config           connections.MilvusConfig
		Secret, Security string
	}{cfg, secret, security})
	digest := sha256.Sum256(raw)
	// Management targets carry an explicit dbName. A user may explicitly change
	// the connection's default database after deleting it, without changing the
	// original endpoint, principal, secret or captured TLS policy of verification.
	managementConfig := cfg
	managementConfig.Database = ""
	managementRaw, _ := json.Marshal(struct {
		Config           connections.MilvusConfig
		Secret, Security string
	}{managementConfig, secret, security})
	managementDigest := sha256.Sum256(managementRaw)
	root, cancel := context.WithCancel(context.Background())
	return &Session{profileID: profileID, config: cfg, secret: secret, security: security, binding: hex.EncodeToString(digest[:]), managementBinding: hex.EncodeToString(managementDigest[:]), tlsConfig: policy, ctx: root, cancel: cancel, closeDone: make(chan struct{}), leases: make(map[*queryLease]bool)}, nil
}
func (s *Session) ProfileID() int64 { return s.profileID }

// Generation is contextual; public generations belong to dbruntime.
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Capabilities() contract.Capabilities {
	c := dataCapabilities()
	c.Query, c.Objects = true, true
	return c
}
func (s *Session) Alive() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }
func (s *Session) Namespace(database string) contract.NamespaceRef {
	if database == "" {
		database = s.config.Database
	}
	if !validName(database) {
		return contract.NamespaceRef{}
	}
	return contract.NamespaceRef{ProfileID: s.profileID, Catalog: database}
}
func (s *Session) checkNamespace(n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n.ProfileID != s.profileID || n.Schema != "" || !validName(n.Catalog) {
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
	cfg, secret, closed, policy, security := s.config, s.secret, s.closed, s.tlsConfig, s.security
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	c, e := openCaptured(ctx, cfg, secret, policy, security)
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
	s.cancel()
	leases := make([]*queryLease, 0, len(s.leases))
	for l := range s.leases {
		leases = append(leases, l)
	}
	documents := make([]*dataLease, 0, len(s.documents))
	for l := range s.documents {
		documents = append(documents, l)
	}
	management := make([]*objectManagementLease, 0, len(s.management))
	for l := range s.management {
		management = append(management, l)
	}
	s.mu.Unlock()
	for _, l := range management {
		_ = l.Close()
	}
	for _, l := range documents {
		_ = l.Close()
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
