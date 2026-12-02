package victoriametrics

import (
	"context"
	"crypto/tls"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Session owns original endpoint, API prefix, authentication and captured TLS.
// Metric names are observations, not immutable identities. Publication is external.
type Session struct {
	mu        sync.Mutex
	profileID int64
	config    connections.VictoriaMetricsConfig
	secret    string
	tlsConfig *tls.Config

	ctx       context.Context
	cancel    context.CancelFunc
	closed    bool
	closeDone chan struct{}
	work      sync.WaitGroup
	leases    map[*queryLease]bool
	documents map[*dataLease]bool
}

// OpenScopedSession binds a validated native target to its original profile.
func OpenScopedSession(ctx context.Context, profileID int64, cfg connections.VictoriaMetricsConfig, secret string) (*Session, error) {
	if ctx == nil || profileID <= 0 {
		return nil, ErrInvalid
	}
	cfg, err := connections.NormalizeVictoriaMetricsConfig(cfg)
	if err != nil {
		return nil, err
	}
	if err = connections.ValidateVictoriaMetricsCredential(cfg, secret); err != nil {
		return nil, err
	}
	tlsConfig, err := loadTLS(cfg)
	if err != nil {
		return nil, err
	}
	client, err := openCaptured(ctx, cfg, secret, tlsConfig)
	if err != nil {
		return nil, err
	}

	client.Close()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	root, cancel := context.WithCancel(context.Background())
	return &Session{profileID: profileID, config: cfg, secret: secret, tlsConfig: tlsConfig, ctx: root, cancel: cancel, closeDone: make(chan struct{}), leases: make(map[*queryLease]bool)}, nil
}
func (s *Session) ProfileID() int64   { return s.profileID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Capabilities() contract.Capabilities {
	c := dataCapabilities()
	c.Query = true
	c.Objects = true
	return c
}
func (s *Session) Alive() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }

// The metrics label is presentation only. Original API path stays in the session.
func (s *Session) namespace() contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.profileID}
}
func (s *Session) Namespace(database string) contract.NamespaceRef {
	if database != "" && database != "metrics" {
		return contract.NamespaceRef{}
	}
	return s.namespace()
}
func (s *Session) checkNamespace(n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n != s.namespace() {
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
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.work.Add(1)
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	return child, func() { stop(); cancel(); s.work.Done() }, nil
}
func (s *Session) open(ctx context.Context) (*Client, error) {
	s.mu.Lock()
	cfg, secret, closed := s.config, s.secret, s.closed
	tlsConfig := s.tlsConfig
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	client, err := openCaptured(ctx, cfg, secret, tlsConfig)
	if err != nil {
		return nil, err
	}
	if !s.Alive() || ctx.Err() != nil {
		client.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, contract.ErrRevoked
	}
	return client, nil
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
	for lease := range s.leases {
		leases = append(leases, lease)
	}
	documents := make([]*dataLease, 0, len(s.documents))
	for document := range s.documents {
		documents = append(documents, document)
	}
	s.mu.Unlock()
	for _, document := range documents {
		document.Close()
	}
	for _, lease := range leases {
		lease.Release()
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
