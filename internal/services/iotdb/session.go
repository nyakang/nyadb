// Package iotdb implements the first native Apache IoTDB feature set.
// It deliberately keeps SQL text intact and exposes only read-oriented data
// operations. The provider never reconnects a lost query lease implicitly.
package iotdb

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	iotclient "github.com/apache/iotdb-client-go/v2/client"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type Session struct {
	mu                      sync.Mutex
	profile                 connections.Profile
	password                string
	ctx                     context.Context
	cancel                  context.CancelFunc
	closed                  bool
	leases                  map[*queryLease]bool
	metadataSlots, sqlSlots chan struct{}
	active                  sync.WaitGroup
	closeOnce               sync.Once
	closedDone              chan struct{}
}

// nativeConnection keeps tree and relational IoTDB sessions behind the same
// cancellation-aware query surface. The upstream client exposes the table
// session as a separate interface, so the adapter closes the physical session
// when a context is canceled instead of allowing a query to outlive its lease.
type nativeConnection interface {
	ExecuteStatementWithContext(context.Context, string) (*iotclient.SessionDataSet, error)
	Close() error
}

type treeConnection struct{ session *iotclient.Session }

func (c treeConnection) ExecuteStatementWithContext(ctx context.Context, sql string) (*iotclient.SessionDataSet, error) {
	return c.session.ExecuteStatementWithContext(ctx, sql)
}
func (c treeConnection) Close() error { return c.session.Close() }

type tableConnection struct{ session iotclient.ITableSession }

func (c *tableConnection) ExecuteStatementWithContext(ctx context.Context, sql string) (*iotclient.SessionDataSet, error) {
	if !readonly(sql) {
		result := make(chan error, 1)
		go func() { result <- c.session.ExecuteNonQueryStatement(sql) }()
		select {
		case err := <-result:
			return nil, err
		case <-ctx.Done():
			_ = c.session.Close()
			return nil, ctx.Err()
		}
	}
	deadline, ok := ctx.Deadline()
	var timeout int64
	if ok {
		timeout = time.Until(deadline).Milliseconds()
		if timeout < 1 {
			return nil, ctx.Err()
		}
	}
	result := make(chan struct {
		set *iotclient.SessionDataSet
		err error
	}, 1)
	go func() {
		set, err := c.session.ExecuteQueryStatement(sql, &timeout)
		result <- struct {
			set *iotclient.SessionDataSet
			err error
		}{set, err}
	}()
	select {
	case value := <-result:
		return value.set, value.err
	case <-ctx.Done():
		_ = c.session.Close()
		return nil, ctx.Err()
	}
}
func (c *tableConnection) Close() error { return c.session.Close() }

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil {
		return nil, connections.ErrInvalid
	}
	var err error
	p, err = connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.IoTDB || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	root, cancel := context.WithCancel(context.Background())
	s := &Session{profile: p, password: password, ctx: root, cancel: cancel, leases: map[*queryLease]bool{}, metadataSlots: make(chan struct{}, p.IoTDBOptions.MaxConnections), sqlSlots: make(chan struct{}, p.IoTDBOptions.SQLMaxConnections), closedDone: make(chan struct{})}
	err = s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		// The Go client's Open establishes the transport before the server
		// authenticates the user. A harmless authenticated statement makes
		// wrong credentials fail during profile connect instead of on first
		// query. IoTDB 1.x and 2.x both expose SHOW CURRENT_USER.
		ds, e := c.ExecuteStatementWithContext(child, "SHOW CURRENT_USER")
		if ds != nil {
			_ = ds.Close()
		}
		return e
	})
	if err != nil || ctx.Err() != nil {
		_ = s.Close()
		if err == nil {
			err = ctx.Err()
		}
		return nil, safeError(err, password)
	}
	return s, nil
}

func (s *Session) request(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, connections.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	s.active.Add(1)
	s.mu.Unlock()
	child, cancel := context.WithTimeout(ctx, time.Duration(s.profile.IoTDBOptions.QueryTimeoutSeconds)*time.Second)
	stop := context.AfterFunc(s.ctx, cancel)
	return child, func() { stop(); cancel(); s.active.Done() }, nil
}

func (s *Session) connect(ctx context.Context) (nativeConnection, error) {
	s.mu.Lock()
	closed, password := s.closed, s.password
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Tree SQL qualifies paths explicitly. IoTDB 2.x rejects a database
	// context in the native session handshake for this dialect, so retain the
	// profile database only as a workbench label and leave the RPC field empty.
	database := ""
	if s.profile.IoTDBOptions.Dialect == "table" {
		database = s.profile.Database
	}
	compression := s.profile.IoTDBOptions.EnableCompression
	tlsConfig, err := s.tlsConfig()
	if err != nil {
		return nil, safeError(err, password)
	}
	if len(s.profile.IoTDBOptions.NodeURLs) > 0 {
		cluster := &iotclient.ClusterConfig{NodeUrls: append([]string(nil), s.profile.IoTDBOptions.NodeURLs...), UserName: s.profile.Username, Password: password, FetchSize: int32(s.profile.IoTDBOptions.FetchSize), TimeZone: s.profile.IoTDBOptions.TimeZone, ConnectRetryMax: s.profile.IoTDBOptions.ConnectRetryMax, Database: database, TLSConfig: tlsConfig}
		if s.profile.IoTDBOptions.Dialect == "table" {
			c, err := iotclient.NewClusterTableSession(cluster, compression)
			if err != nil {
				return nil, safeError(err, password)
			}
			return &tableConnection{session: c}, nil
		}
		c, err := iotclient.NewClusterSession(cluster)
		if err != nil {
			return nil, safeError(err, password)
		}
		if err := c.OpenCluster(compression); err != nil {
			return nil, safeError(err, password)
		}
		return treeConnection{session: &c}, nil
	}
	cfg := &iotclient.Config{Host: s.profile.Host, Port: strconv.Itoa(int(s.profile.Port)), UserName: s.profile.Username, Password: password, FetchSize: int32(s.profile.IoTDBOptions.FetchSize), TimeZone: s.profile.IoTDBOptions.TimeZone, ConnectRetryMax: s.profile.IoTDBOptions.ConnectRetryMax, Database: database, TLSConfig: tlsConfig}
	if s.profile.IoTDBOptions.Dialect == "table" {
		c, err := iotclient.NewTableSession(cfg, compression, s.profile.IoTDBOptions.ConnectTimeoutSeconds*1000)
		if err != nil {
			return nil, safeError(err, password)
		}
		return &tableConnection{session: c}, nil
	}
	c := iotclient.NewSession(cfg)
	if err := c.Open(compression, s.profile.IoTDBOptions.ConnectTimeoutSeconds*1000); err != nil {
		return nil, safeError(err, password)
	}
	return treeConnection{session: &c}, nil
}

func (s *Session) tlsConfig() (*iotclient.TLSConfig, error) {
	o := s.profile.IoTDBOptions
	if s.profile.TLSMode == "disable" {
		return nil, nil
	}
	serverName := o.ServerName
	if serverName == "" {
		serverName = s.profile.Host
	}
	base := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	// "require" follows the DBX meaning of encrypted transport without
	// mandatory certificate verification when no CA was supplied. Supplying a
	// CA upgrades it to normal chain verification while retaining the mode.
	if s.profile.TLSMode == "require" && o.CAFile == "" {
		base.InsecureSkipVerify = true
	}
	if o.InsecureSkipVerify {
		base.InsecureSkipVerify = true
	}
	return &iotclient.TLSConfig{Config: base, CAFile: o.CAFile, CertFile: o.ClientCertFile, KeyFile: o.ClientKeyFile}, nil
}

func closeConnection(c nativeConnection) {
	if c != nil {
		_ = c.Close()
	}
}

func (s *Session) withConnection(ctx context.Context, work func(context.Context, nativeConnection) error) error {
	child, done, err := s.request(ctx)
	if err != nil {
		return err
	}
	defer done()
	select {
	case s.metadataSlots <- struct{}{}:
	case <-child.Done():
		return child.Err()
	}
	defer func() { <-s.metadataSlots }()
	c, err := s.connect(child)
	if err != nil {
		return err
	}
	defer closeConnection(c)
	return safeError(work(child, c), s.secret())
}

func (s *Session) secret() string        { s.mu.Lock(); defer s.mu.Unlock(); return s.password }
func (s *Session) profileSecret() string { return s.secret() }
func (s *Session) ProfileID() int64      { return s.profile.ID }
func (s *Session) Generation() uint64    { return 1 }
func (s *Session) Catalog() string       { return s.profile.Database }
func (s *Session) Alive() bool           { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }
func (s *Session) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(connections.IoTDB)
	d.Capabilities.EditableTables = false
	if s.tableDialect() && !s.profile.IoTDBOptions.ReadOnly {
		d.Capabilities.EditableTables = true
	}
	return d.Capabilities
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.cancel()
		leases := make([]*queryLease, 0, len(s.leases))
		for l := range s.leases {
			leases = append(leases, l)
		}
		s.mu.Unlock()
		for _, l := range leases {
			l.Release()
		}
		s.active.Wait()
		s.mu.Lock()
		s.password = ""
		s.mu.Unlock()
		close(s.closedDone)
	})
	<-s.closedDone
	return nil
}

func safeError(err error, password string) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{contract.ErrRevoked, contract.ErrUnsupported, contract.ErrSQLSessionLost, connections.ErrInvalid, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	msg := err.Error()
	if password != "" {
		msg = strings.ReplaceAll(msg, password, "[redacted]")
	}
	if len(msg) > 512 {
		msg = msg[:512]
	}
	return fmt.Errorf("IoTDB connection or operation failed: %s", msg)
}

type queryLease struct {
	s                    *Session
	doc                  uint64
	mu, ops              sync.Mutex
	ctx                  context.Context
	cancel               context.CancelFunc
	conn                 nativeConnection
	released, lost, slot bool
	releasedDone         chan struct{}
}

func (s *Session) ReserveQuery(doc uint64) (contract.QueryLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, contract.ErrRevoked
	}
	if doc == 0 {
		return nil, connections.ErrInvalid
	}
	ctx, cancel := context.WithCancel(s.ctx)
	l := &queryLease{s: s, doc: doc, ctx: ctx, cancel: cancel, releasedDone: make(chan struct{})}
	s.leases[l] = true
	return l, nil
}
func (l *queryLease) CheckQueryLease() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || !l.s.Alive() {
		return contract.ErrRevoked
	}
	if l.lost {
		return contract.ErrSQLSessionLost
	}
	return nil
}
func (l *queryLease) Release() {
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		<-l.releasedDone
		return
	}
	l.released = true
	l.cancel()
	l.mu.Unlock()
	l.ops.Lock()
	closeConnection(l.conn)
	l.conn = nil
	if l.slot {
		<-l.s.sqlSlots
		l.slot = false
	}
	l.ops.Unlock()
	l.s.mu.Lock()
	delete(l.s.leases, l)
	l.s.mu.Unlock()
	close(l.releasedDone)
}
func (l *queryLease) Replace() (contract.QueryLease, error) {
	l.Release()
	return l.s.ReserveQuery(l.doc)
}
func (l *queryLease) request(ctx context.Context) (context.Context, func(), error) {
	if err := l.CheckQueryLease(); err != nil {
		return nil, nil, err
	}
	child, done, err := l.s.request(ctx)
	if err != nil {
		return nil, nil, err
	}
	leaseChild, cancel := context.WithCancel(child)
	stop := context.AfterFunc(l.ctx, cancel)
	return leaseChild, func() { stop(); cancel(); done() }, nil
}
func (l *queryLease) connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.conn != nil {
		return nil
	}
	select {
	case l.s.sqlSlots <- struct{}{}:
		l.slot = true
	case <-ctx.Done():
		return ctx.Err()
	}
	c, err := l.s.connect(ctx)
	if err != nil {
		<-l.s.sqlSlots
		l.slot = false
		return err
	}
	l.conn = c
	return nil
}
func (l *queryLease) Preconnect(ctx context.Context) error {
	l.ops.Lock()
	defer l.ops.Unlock()
	child, done, err := l.request(ctx)
	if err != nil {
		return err
	}
	defer done()
	return l.connect(child)
}

func (l *queryLease) Execute(ctx context.Context, database, source string) (contract.SQLResult, error) {
	return l.ExecuteStream(ctx, database, source, nil)
}
func (l *queryLease) ExecuteFile(ctx context.Context, database string, r io.Reader) (contract.SQLResult, error) {
	if r == nil {
		return contract.SQLResult{}, connections.ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(r, (8<<20)+1))
	if err != nil {
		return contract.SQLResult{}, err
	}
	if len(b) > 8<<20 {
		return contract.SQLResult{}, contract.ErrUnsupported
	}
	return l.Execute(ctx, database, string(b))
}
func (l *queryLease) ExecuteStream(ctx context.Context, database, source string, sink func(int, []contract.Column, []contract.Cell) error) (result contract.SQLResult, err error) {
	l.ops.Lock()
	defer l.ops.Unlock()
	child, done, err := l.request(ctx)
	if err != nil {
		return result, err
	}
	defer done()
	// IoTDB tree SQL embeds the path in the statement and has no portable USE
	// command. The workbench database label is therefore presentation-only.
	if strings.TrimSpace(source) == "" || len(source) > 8<<20 {
		return result, connections.ErrInvalid
	}
	if l.s.profile.IoTDBOptions.ReadOnly && !readonly(source) {
		return result, contract.ErrUnsupported
	}
	if err = l.connect(child); err != nil {
		return result, err
	}
	start := time.Now()
	set, e := readSet(child, l.conn, source, sink, 0)
	result.Duration = time.Since(start)
	result.Sets = append(result.Sets, set)
	result.Steps = []contract.StatementOutcome{{SQL: source, State: "completed"}}
	if e != nil {
		if isTransportFailure(e) {
			l.markLost()
			result.Steps[0].State = "uncertain"
			e = errors.Join(contract.ErrSQLSessionLost, safeError(e, l.s.secret()))
		} else {
			result.Steps[0].State = "failed"
			e = safeError(e, l.s.secret())
		}
		result.Steps[0].Error = e.Error()
		return result, e
	}
	result.SetLegacyView()
	return result, nil
}

func isTransportFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"connection reset", "broken pipe", "transport", "eof", "session has timed out"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func (l *queryLease) markLost() {
	closeConnection(l.conn)
	l.conn = nil
	if l.slot {
		<-l.s.sqlSlots
		l.slot = false
	}
	l.mu.Lock()
	l.lost = true
	l.mu.Unlock()
}

func readonly(source string) bool {
	tokens, err := sqltext.ClickHouseTokens(source)
	if err != nil {
		return false
	}
	first := ""
	for _, token := range tokens {
		if token.Quoted || token.Comment {
			continue
		}
		word := strings.ToUpper(token.Text)
		if first == "" {
			first = word
		}
		switch word {
		case "INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "TRUNCATE", "SET", "GRANT", "REVOKE", "FLUSH", "KILL":
			return false
		}
	}
	return first == "SELECT" || first == "SHOW" || first == "DESCRIBE" || first == "DESC" || first == "EXPLAIN" || first == "WITH"
}

var _ contract.MetadataProvider = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)
var _ contract.DataProvider = (*Session)(nil)
var _ contract.DataDocumentsProvider = (*Session)(nil)
