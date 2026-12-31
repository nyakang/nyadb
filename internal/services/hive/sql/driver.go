// Package hivesql adapts HiveServer2's native Thrift cursor to database/sql.
// It deliberately keeps connection credentials in the DSN only inside the
// process and exposes no Hive client through the workbench packages.
package hivesql

import (
	"context"
	"crypto/tls"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/beltran/gohive"
)

var errClosed = errors.New("hive connection is closed")

type driverImpl struct{}
type connector struct{ dsn string }
type conn struct {
	mu     sync.Mutex
	client *gohive.Connection
	closed bool
	cfg    dsnConfig
}
type stmt struct {
	c     *conn
	query string
}
type rows struct {
	columns []string
	types   []string
	values  [][]driver.Value
	index   int
}

type dsnConfig struct {
	host, database, user, password, auth string
	port                                 int
	connectTimeout                       time.Duration
	fetchSize                            int64
	impala                               bool
	tlsEnabled, tlsSkipVerify            bool
}

func init() { sql.Register("hive", driverImpl{}) }

func (driverImpl) Open(name string) (driver.Conn, error) {
	cfg, err := parseDSN(name)
	if err != nil {
		return nil, err
	}
	return open(cfg)
}
func (driverImpl) OpenConnector(name string) (driver.Connector, error) {
	if _, err := parseDSN(name); err != nil {
		return nil, err
	}
	return connector{dsn: name}, nil
}
func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	cfg, err := parseDSN(c.dsn)
	if err != nil {
		return nil, err
	}
	return openContext(ctx, cfg)
}
func (c connector) Driver() driver.Driver { return driverImpl{} }

func parseDSN(raw string) (dsnConfig, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return dsnConfig{}, errors.New("invalid Hive connection URL")
	}
	port := 10000
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return dsnConfig{}, errors.New("invalid Hive port")
		}
	}
	q := u.Query()
	cfg := dsnConfig{impala: u.Scheme == "impala", host: u.Hostname(), port: port, database: strings.Trim(u.Path, "/"), user: q.Get("user"), password: q.Get("password"), auth: q.Get("auth"), connectTimeout: 15 * time.Second, fetchSize: 1000}
	if cfg.database == "" {
		cfg.database = "default"
	}
	if cfg.auth == "" {
		cfg.auth = "NONE"
	}
	cfg.tlsEnabled = strings.EqualFold(q.Get("tls"), "yes") || strings.EqualFold(q.Get("tls"), "true")
	cfg.tlsSkipVerify = strings.EqualFold(q.Get("tls_insecure_skip_verify"), "yes") || strings.EqualFold(q.Get("tls_insecure_skip_verify"), "true")
	if v := q.Get("connect_timeout"); v != "" {
		seconds, e := strconv.Atoi(v)
		if e != nil || seconds < 1 || seconds > 300 {
			return dsnConfig{}, errors.New("invalid Hive connect_timeout")
		}
		cfg.connectTimeout = time.Duration(seconds) * time.Second
	}
	if v := q.Get("fetch_size"); v != "" {
		n, e := strconv.ParseInt(v, 10, 64)
		if e != nil || n < 1 || n > 100000 {
			return dsnConfig{}, errors.New("invalid Hive fetch_size")
		}
		cfg.fetchSize = n
	}
	return cfg, nil
}

func open(cfg dsnConfig) (driver.Conn, error) { return openContext(context.Background(), cfg) }
func openContext(ctx context.Context, cfg dsnConfig) (driver.Conn, error) {
	child, cancel := context.WithTimeout(ctx, cfg.connectTimeout)
	defer cancel()
	conf := gohive.NewConnectConfiguration()
	conf.Username, conf.Password, conf.Database = cfg.user, cfg.password, cfg.database
	conf.FetchSize = cfg.fetchSize
	conf.ConnectTimeout = cfg.connectTimeout
	if cfg.tlsEnabled {
		conf.TLSConfig = &tls.Config{ServerName: cfg.host, InsecureSkipVerify: cfg.tlsSkipVerify} // #nosec G402 -- explicit profile mode controls this choice.
	}
	client, err := gohive.Connect(cfg.host, cfg.port, cfg.auth, conf)
	if err != nil {
		return nil, err
	}
	if err := child.Err(); err != nil {
		client.Close()
		return nil, err
	}
	return &conn{client: client, cfg: cfg}, nil
}

func (c *conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	client := c.client
	c.mu.Unlock()
	if client != nil {
		client.Close()
	}
	return nil
}
func (c *conn) check() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errClosed
	}
	return nil
}

// A successful Begin would promise rollback for writes which the Thrift
// cursor sends directly to the server. No transaction handle is available.
func (c *conn) Begin() (driver.Tx, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return nil, errors.New("HiveServer2 driver does not support transactions")
}
func (c *conn) BeginTx(ctx context.Context, _ driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.Begin()
}
func (c *conn) Prepare(query string) (driver.Stmt, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return stmt{c: c, query: query}, nil
}
func (s stmt) Close() error  { return nil }
func (s stmt) NumInput() int { return strings.Count(s.query, "?") }
func (s stmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.c.exec(context.Background(), s.c.cfg.substitute(s.query, args))
}
func (s stmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.c.query(context.Background(), s.c.cfg.substitute(s.query, args))
}
func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.exec(ctx, c.cfg.substituteNamed(query, args))
}
func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.query(ctx, c.cfg.substituteNamed(query, args))
}
func (c *conn) Ping(ctx context.Context) error { _, err := c.query(ctx, "SELECT 1"); return err }

func (c *conn) exec(ctx context.Context, query string) (driver.Result, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	cursor := c.client.Cursor()
	cursor.Exec(ctx, query)
	if err := cursor.Error(); err != nil {
		cursor.Close()
		return nil, err
	}
	cursor.Close()
	return driver.RowsAffected(0), nil
}
func (c *conn) query(ctx context.Context, query string) (driver.Rows, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	cursor := c.client.Cursor()
	cursor.Exec(ctx, query)
	if err := cursor.Error(); err != nil {
		cursor.Close()
		return nil, err
	}
	desc, err := cursorDescription(cursor)
	if err != nil {
		cursor.Close()
		return nil, err
	}
	columns, types := make([]string, len(desc)), make([]string, len(desc))
	for i, d := range desc {
		if len(d) > 0 {
			columns[i] = d[0]
		}
		if len(d) > 1 {
			types[i] = d[1]
		}
	}
	out := &rows{columns: columns, types: types}
	// FetchOne only consults the Thrift null bitmap for typed nullable
	// destinations. Keep these positional so duplicate aliases stay distinct.
	vals := make([]any, len(types))
	for i, typ := range types {
		vals[i] = nullableDestination(typ)
	}
	for cursor.HasMore(ctx) {
		if err := cursor.Error(); err != nil {
			cursor.Close()
			return nil, err
		}
		cursor.FetchOne(ctx, vals...)
		if err := cursor.Error(); err != nil {
			cursor.Close()
			return nil, err
		}
		row := make([]driver.Value, len(vals))
		for i, v := range vals {
			if b, ok := v.(*[]byte); ok && *b == nil {
				continue
			}
			value, err := driver.DefaultParameterConverter.ConvertValue(v)
			if err != nil {
				cursor.Close()
				return nil, err
			}
			row[i] = value
		}
		out.values = append(out.values, row)
	}
	if err := cursor.Error(); err != nil {
		cursor.Close()
		return nil, err
	}
	cursor.Close()
	return out, nil
}

// Impala can acknowledge an operation without a schema (for example USE).
// Its status omits HasResultSet even for SELECT. gohive v1.8.1 dereferences
// the optional schema unconditionally. Contain that failure at this call
// boundary and let the caller close the cursor without resending the SQL.
func cursorDescription(cursor *gohive.Cursor) (desc [][]string, err error) {
	defer func() {
		if recover() != nil {
			desc = nil
			err = errors.New("HiveServer2 returned missing or unsupported result metadata")
		}
	}()
	desc = cursor.Description()
	return desc, cursor.Error()
}

func nullableDestination(typ string) any {
	switch typ {
	case "BOOLEAN_TYPE":
		return new(*bool)
	case "TINYINT_TYPE":
		return new(*int8)
	case "SMALLINT_TYPE":
		return new(*int16)
	case "INT_TYPE":
		return new(*int32)
	case "BIGINT_TYPE":
		return new(*int64)
	case "FLOAT_TYPE", "DOUBLE_TYPE":
		return new(*float64)
	case "BINARY_TYPE":
		return new([]byte)
	default:
		return new(*string)
	}
}
func (r *rows) Columns() []string { return append([]string(nil), r.columns...) }
func (r *rows) Close() error      { return nil }
func (r *rows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
	return nil
}
func (r *rows) ColumnTypeDatabaseTypeName(i int) string {
	if i >= 0 && i < len(r.types) {
		return r.types[i]
	}
	return ""
}

func (cfg dsnConfig) substitute(query string, args []driver.Value) string {
	named := make([]driver.NamedValue, len(args))
	for i, a := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return cfg.substituteNamed(query, named)
}
func (cfg dsnConfig) substituteNamed(query string, args []driver.NamedValue) string {
	var b strings.Builder
	i := 0
	inName := false
	for _, r := range query {
		if r == '`' {
			inName = !inName
		}
		if !inName && r == '?' && i < len(args) {
			b.WriteString(cfg.literal(args[i].Value))
			i++
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
func (cfg dsnConfig) literal(v driver.Value) string {
	if v == nil {
		return "NULL"
	}
	switch x := v.(type) {
	case string:
		if cfg.impala {
			return fmt.Sprintf("unhex('%X')", []byte(x))
		}
		// Hive and Spark both accept backslash escapes in SQL literals.
		// Encode values separately from identifier and SQL syntax.
		return fmt.Sprintf("decode(unhex('%X'),'UTF-8')", []byte(x))
	case []byte:
		if cfg.impala {
			return fmt.Sprintf("CAST(unhex('%X') AS BINARY)", x)
		}
		return "X'" + fmt.Sprintf("%X", x) + "'"
	case bool:
		if x {
			return "TRUE"
		}
		return "FALSE"
	default:
		return fmt.Sprint(x)
	}
}

var _ driver.Driver = driverImpl{}
var _ driver.Connector = connector{}
var _ driver.Conn = (*conn)(nil)
var _ driver.ConnBeginTx = (*conn)(nil)
var _ driver.ExecerContext = (*conn)(nil)
var _ driver.QueryerContext = (*conn)(nil)
var _ driver.Pinger = (*conn)(nil)
var _ driver.RowsColumnTypeDatabaseTypeName = (*rows)(nil)
