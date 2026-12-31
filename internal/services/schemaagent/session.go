// Package schemaagent binds schema-aware products to their DBX agents.
package schemaagent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

const YashanMainClass = "com.dbx.agent.yashandb.YashandbAgent"

func Product(kind connections.Kind) (driverstore.Product, error) {
	switch kind {
	case connections.Xugu, connections.Vastbase:
		return driverstore.Product{Key: string(kind), Runtime: "native"}, nil
	case connections.Cache:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.cache.CacheAgent"}, nil
	case connections.UXDB:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.uxdb.UxdbAgent"}, nil
	case connections.Vertica:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.vertica.VerticaAgent"}, nil
	case connections.HighGo:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.highgo.HighgoAgent"}, nil
	case connections.GBase8a:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.gbase8a.Gbase8aAgent"}, nil
	case connections.GBase8s:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.gbase8s.Gbase8sAgent"}, nil
	case connections.GBase8c:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.gbase8c.Gbase8cAgent"}, nil
	case connections.Oscar:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: "com.dbx.agent.oscar.OscarAgent"}, nil
	case connections.YashanDB:
		return driverstore.Product{Key: string(kind), Runtime: "java", MainClass: YashanMainClass}, nil
	}
	return driverstore.Product{}, connections.ErrInvalid
}

type Provider struct{ Store *driverstore.Store }

type Session struct {
	owner          string
	catalogSQL     string
	mode           string
	connectTimeout time.Duration
	editMu         sync.Mutex
	editParams     map[string]any
	desc           connections.Descriptor
	id             int64
	catalog        string
	timeout        int
	runtime        *driverstore.Runtime
	metadata       *agentbridge.Session
	queries        *agentbridge.QueryPool
	closed         atomic.Bool
	once           sync.Once
	closeErr       error
}

var errVastbaseClientPair = errors.New("cannot load matching Vastbase client certificate and private key")

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	c, err := connections.NormalizeProfile(profile)
	a := c.SchemaAgentOptions
	if err != nil || ctx == nil || c.ID <= 0 || a.DriverVersion == "" || password == "" || !connections.ValidSchemaAgentPassword(c.Kind, password) {
		return nil, connections.ErrInvalid
	}
	if c.Kind == connections.Vastbase && a.ClientCertFile != "" {
		// The native driver can ignore missing files or emit a non-protocol
		// diagnostic for a mismatched pair. Reject both before connecting.
		if _, err := tls.LoadX509KeyPair(a.ClientCertFile, a.ClientKeyFile); err != nil {
			return nil, errVastbaseClientPair
		}
	}
	product, err := Product(c.Kind)
	if err != nil {
		return nil, err
	}
	if p.Store == nil {
		if a.DriverDirectory != "" {
			p.Store, err = driverstore.New(a.DriverDirectory)
		} else {
			p.Store, err = driverstore.Default()
		}
		if err != nil {
			return nil, err
		}
	}
	open, cancel := context.WithTimeout(ctx, time.Duration(a.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	lease, err := p.Store.Acquire(open, string(c.Kind), a.DriverVersion, a.DriverSHA256)
	if err != nil {
		return nil, err
	}
	m := lease.Manifest()
	if m.Runtime != product.Runtime || m.MainClass != product.MainClass {
		_ = lease.Close()
		return nil, driverstore.ErrPackage
	}
	var opts agentbridge.Options
	catalogSQL := "SELECT CURRENT_DATABASE"
	if c.Kind == connections.YashanDB {
		opts.ErrorCodes = agentbridge.YashanDBCodes
		// list_databases returns the configured URL path even if it was ignored.
		catalogSQL = "SELECT SYS_CONTEXT('USERENV','DB_NAME') FROM DUAL"
	}
	split := sqltext.SplitPortable
	if c.Kind == connections.GBase8a {
		split = splitGBase8a
		catalogSQL = "SELECT CASE WHEN @@version_comment LIKE 'GBase%' AND FIND_IN_SET('ANSI_QUOTES',@@sql_mode)>0 AND FIND_IN_SET('NO_BACKSLASH_ESCAPES',@@sql_mode)=0 AND @@character_set_connection='utf8' THEN DATABASE() END"
	}
	if c.Kind == connections.Vastbase || c.Kind == connections.GBase8c {
		// Only allow modes whose quoting and grid semantics were verified. Each
		// physical session must validate its own settings before any user SQL.
		// Vastbase reports a generic PostgreSQL version from version().
		productMode := "pg_catalog.vb_version() LIKE '%Vastbase%' AND pg_catalog.current_setting('sql_compatibility') IN ('PG','A','B','MSSQL')"
		if c.Kind == connections.GBase8c {
			productMode = "pg_catalog.version() LIKE '%GBase8c%' AND pg_catalog.current_setting('sql_compatibility') IN ('A','B','C','PG')"
		}
		catalogSQL = "SELECT CASE WHEN " + productMode + " AND pg_catalog.current_setting('standard_conforming_strings')='on' THEN pg_catalog.current_database()::text END, pg_catalog.current_setting('sql_compatibility')"
		split = sqltext.SplitOpenGauss
	}
	if c.Kind == connections.GBase8s {
		catalogSQL = `SELECT CASE WHEN TRIM(DBINFO('version','full')) LIKE 'GBase Server Version %' AND @@sql_mode='mysql' AND LENGTH('a\\b')=4 THEN TRIM(DBINFO('dbname')) END, TRIM(DBINFO('version','full')) FROM systables WHERE tabid=1`
	}
	if c.Kind == connections.UXDB {
		catalogSQL = `SELECT CASE WHEN ux_catalog.version() LIKE 'UXsinoDB %' AND ux_catalog.current_setting('standard_conforming_strings')='on' THEN ux_catalog.current_database()::text END`
	}
	if c.Kind == connections.Cache {
		catalogSQL = cacheSessionSQL(c.Username)
	}
	if c.Kind == connections.Vertica {
		// Vertica has SHOW STANDARD_CONFORMING_STRINGS but no current_setting.
		// Verify literal semantics on the actual session, including the writer.
		catalogSQL = `SELECT CASE WHEN VERSION() LIKE 'Vertica Analytic Database %' AND LENGTH('a\\b')=4 THEN CURRENT_DATABASE() END, VERSION()`
	}
	if c.Kind == connections.HighGo {
		// version() reports upstream PostgreSQL. Check the actual kernel on
		// each physical connection and bind the writer to the same release.
		catalogSQL = "SELECT CASE WHEN pg_catalog.kernel_version() LIKE 'HighGo Database %' AND pg_catalog.current_setting('standard_conforming_strings')='on' THEN pg_catalog.current_database()::text END, pg_catalog.kernel_version()::text"
	}
	var runtime *driverstore.Runtime
	if product.Runtime == "java" {
		// The default Java pool retries failed authentication until the timeout.
		// Use one direct login per session to avoid locking out the account.
		runtime, err = lease.StartJDBCObserved(open, product.Key, driverstore.JDBCSettings{Direct: true}, opts, nil)
	} else {
		runtime, err = lease.Start(open, product.Key, opts)
	}
	if err != nil {
		_ = lease.Close()
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = runtime.Close()
		}
	}()
	host := c.Host
	if product.Runtime == "java" && strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	params := map[string]any{"host": host, "port": c.Port, "database": c.Database, "username": c.Username, "password": password}
	if c.Kind == connections.Vastbase {
		params["url_params"] = "sslmode=" + c.TLSMode
		if a.CAFile != "" {
			params["ca_cert_path"] = a.CAFile
		}
		if a.ClientCertFile != "" {
			params["client_cert_path"] = a.ClientCertFile
			params["client_key_path"] = a.ClientKeyFile
		}
	} else if c.Kind == connections.HighGo || c.Kind == connections.GBase8c {
		// JdbcAgentProfile appends these properties to the driver URL.
		opts := url.Values{"sslmode": {c.TLSMode}}
		if a.CAFile != "" {
			opts.Set("sslrootcert", a.CAFile)
		}
		params["url_params"] = opts.Encode()
	} else if c.Kind == connections.GBase8s {
		params["gbase_server"] = "gbase8s"
	}
	metadata, _, err := runtime.Client.OpenSession(open, params)
	if err != nil {
		return nil, err
	}
	s := &Session{id: c.ID, catalog: c.Database, timeout: a.QueryTimeoutSeconds, runtime: runtime, metadata: metadata}
	s.desc, _ = connections.Describe(c.Kind)
	s.owner, s.catalogSQL, s.editParams = metadata.ID(), catalogSQL, params
	s.connectTimeout = time.Duration(a.ConnectTimeoutSeconds) * time.Second
	set, err := s.dataQuery(open, catalogSQL, 1)
	if err != nil {
		return nil, err
	}
	if c.Kind == connections.Vastbase || c.Kind == connections.GBase8c || c.Kind == connections.HighGo || c.Kind == connections.Cache || c.Kind == connections.Vertica || c.Kind == connections.GBase8s {
		if len(set.Columns) != 2 || len(set.Rows) != 1 || set.Rows[0][1].Kind != contract.Text || set.Rows[0][1].Text == "" || set.Rows[0][1].Truncated {
			return nil, agentbridge.ErrProtocol
		}
		s.mode = set.Rows[0][1].Text
	}
	if err = s.validateCatalog(contract.SQLResult{Sets: []contract.ResultSet{set}}); err != nil {
		return nil, err
	}
	if _, err = s.Namespaces(open); err != nil {
		return nil, err
	}
	s.queries, err = agentbridge.NewQueryPool(runtime.Client, params, agentbridge.QueryConfig{
		Decoder:       s.decodeValue,
		InitializeSQL: catalogSQL, ValidateInitialization: s.validateCatalog, MaxLeases: 3, MaxRows: 10000, TimeoutSeconds: s.timeout, Split: split, RetainUnsentSteps: true, SQLFiles: true,
	})
	if err != nil {
		return nil, err
	}
	success = true
	return s, nil
}

func (s *Session) validateCatalog(r contract.SQLResult) error {
	if r.Truncated || len(r.Sets) != 1 {
		return agentbridge.ErrProtocol
	}
	set := r.Sets[0]
	width := 1
	if s.mode != "" {
		width = 2
	}
	if len(set.Columns) != width || len(set.Rows) != 1 || len(set.Rows[0]) != width {
		return agentbridge.ErrProtocol
	}
	if s.mode != "" && (set.Rows[0][1].Kind != contract.Text || set.Rows[0][1].Truncated || set.Rows[0][1].Text != s.mode) {
		return connections.ErrInvalid
	}
	if set.Rows[0][0].Kind != contract.Text || set.Rows[0][0].Truncated || set.Rows[0][0].Text != s.catalog {
		return connections.ErrInvalid
	}
	return nil
}

func (s *Session) ProfileID() int64   { return s.id }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Catalog() string    { return s.catalog }
func (s *Session) Alive() bool        { return !s.closed.Load() && s.metadata.Alive() }
func (s *Session) Capabilities() contract.Capabilities {
	return s.desc.Capabilities
}
func (s *Session) Namespace(schema string) contract.NamespaceRef {
	if s.desc.Kind == connections.GBase8a {
		return contract.NamespaceRef{ProfileID: s.id, Catalog: schema}
	}
	return contract.NamespaceRef{ProfileID: s.id, Catalog: s.catalog, Schema: schema}
}
func (s *Session) ReserveQuery(id uint64) (contract.QueryLease, error) {
	if !s.Alive() {
		return nil, contract.ErrRevoked
	}
	return s.queries.ReserveQuery(id)
}
func (s *Session) Close() error {
	s.once.Do(func() {
		s.closed.Store(true)
		s.editMu.Lock()
		s.editParams = nil
		s.editMu.Unlock()
		s.queries.Close()
		_, err := s.metadata.Close()
		s.closeErr = errors.Join(err, s.runtime.Close())
	})
	return s.closeErr
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)

func (s *Session) read(ctx context.Context, method string, params any, target any) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	r, err := s.metadata.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if !r.ExecutorAcknowledged || len(r.Result) > 8<<20 || string(r.Result) == "null" || json.Unmarshal(r.Result, target) != nil {
		return agentbridge.ErrProtocol
	}
	return nil
}

// The Xugu native agent labels SQL SMALLINT values as SHORT, including
// integer literals. Preserve the native type in the column and receipt.
func (s *Session) decodeValue(typ string, raw json.RawMessage) (contract.Cell, error) {
	if s.desc.Kind == connections.Xugu && strings.EqualFold(typ, "SHORT") {
		typ = "SMALLINT"
	}
	// These drivers report the NAME type for CURRENT_DATABASE and CURRENT_SCHEMA.
	if (s.desc.Kind == connections.Oscar || s.desc.Kind == connections.GBase8c || s.desc.Kind == connections.Vastbase || s.desc.Kind == connections.HighGo) && strings.EqualFold(typ, "name") {
		typ = "VARCHAR"
	}
	if s.desc.Kind == connections.UXDB {
		switch strings.ToUpper(typ) {
		case "NAME":
			typ = "VARCHAR"
		case "OID":
			typ = "BIGINT"
		}
	}
	if s.desc.Kind == connections.GBase8s {
		switch strings.ToUpper(typ) {
		case "SERIAL":
			typ = "INTEGER"
		case "LVARCHAR":
			typ = "VARCHAR"
		}
	}
	return agentbridge.DecodeStandardValue(typ, raw)
}
