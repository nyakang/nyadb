package influxdb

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

// Query languages are captured by a session, never inferred from editor text.
const (
	InfluxQL = "influxql"
	Flux     = "flux"
)

// Session owns original endpoint, API prefix, authentication and captured TLS.
// Query language and native database/bucket identity remain distinct; publication is external.
type Session struct {
	mu                sync.Mutex
	profileID         int64
	config            connections.InfluxDBConfig
	secret            string
	language, binding string
	tlsConfig         *tls.Config

	ctx                     context.Context
	cancel                  context.CancelFunc
	closed                  bool
	closeDone               chan struct{}
	work                    sync.WaitGroup
	leases                  map[*queryLease]bool
	documents               map[*dataLease]bool
	databaseCreateDocuments map[string]*databaseCreateDocument
}

// OpenScopedSession binds a validated native target to its original profile.
func OpenScopedSession(ctx context.Context, profileID int64, cfg connections.InfluxDBConfig, secret, language string) (*Session, error) {
	if ctx == nil || profileID <= 0 || language != InfluxQL && language != Flux || cfg.Version == 1 && language != InfluxQL {
		return nil, ErrInvalid
	}
	cfg, err := connections.NormalizeInfluxDBConfig(cfg)
	if err != nil {
		return nil, err
	}
	if err = connections.ValidateInfluxDBCredential(cfg, secret); err != nil {
		return nil, err
	}
	tlsConfig, security, err := loadTLSBound(cfg)
	if err != nil {
		return nil, err
	}
	client, _, err := openCaptured(ctx, cfg, secret, tlsConfig)
	if err != nil {
		return nil, err
	}

	client.Close()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(struct {
		Config                     connections.InfluxDBConfig
		Language, Secret, Security string
	}{cfg, language, secret, security})
	binding := sha256.Sum256(raw)
	root, cancel := context.WithCancel(context.Background())
	return &Session{profileID: profileID, config: cfg, secret: secret, language: language, binding: hex.EncodeToString(binding[:]), tlsConfig: tlsConfig, ctx: root, cancel: cancel, closeDone: make(chan struct{}), leases: make(map[*queryLease]bool)}, nil
}
func (s *Session) ProfileID() int64   { return s.profileID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Capabilities() contract.Capabilities {
	caps := s.DataDocumentCapabilities()
	caps.Query, caps.Metadata, caps.Objects = true, true, true
	return caps
}
func (s *Session) Alive() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }

func (s *Session) Namespace(database string) contract.NamespaceRef {
	if database == "" {
		database = s.config.Database
	}
	if database != "" && !validIdentity(database) {
		return contract.NamespaceRef{}
	}
	return contract.NamespaceRef{ProfileID: s.profileID, Catalog: database, Schema: ""}
}
func (s *Session) checkNamespace(n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n.ProfileID != s.profileID || n.Schema != "" || n.Catalog != "" && !validIdentity(n.Catalog) {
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
	client, _, err := openCaptured(ctx, cfg, secret, tlsConfig)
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
	creates := make([]*databaseCreateDocument, 0, len(s.databaseCreateDocuments))
	for _, document := range s.databaseCreateDocuments {
		creates = append(creates, document)
	}
	s.mu.Unlock()
	for _, document := range creates {
		document.Close()
	}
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
