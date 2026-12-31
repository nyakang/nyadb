// Package ignite3sql adapts the Ignite 3 binary client to database/sql.
// The upstream SQL adapter loses the sign of compressed numbers and cannot
// distinguish an empty string from a NULL tuple element.
package ignite3sql

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	wire "github.com/yo000/ignite3-go-client/binary/v1"
)

var errProtocol = errors.New("invalid Ignite 3 SQL response")
var errUnsupported = errors.New("unsupported Ignite 3 operation or type")

type connector struct{ info wire.ConnInfo }

func Open(host string, port int, user, password, mode string) (*sql.DB, error) {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	info := wire.ConnInfo{Network: "tcp", Host: host, Port: port, Major: 3, Username: user, Password: password, Dialer: net.Dialer{Timeout: 10 * time.Second}}
	switch mode {
	case "disable":
	case "require", "verify-full":
		info.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: mode == "require"}
	default:
		return nil, errUnsupported
	}
	return sql.OpenDB(connector{info}), nil
}

func (c connector) Driver() driver.Driver            { return connector{} }
func (c connector) Open(string) (driver.Conn, error) { return nil, errUnsupported }
func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		c.info.Dialer.Deadline = deadline
	}
	client, err := wire.Connect(c.info)
	if err != nil {
		return nil, err
	}
	return &conn{client: client}, nil
}

type conn struct {
	client   wire.Client
	sequence int64
	invalid  bool
	schema   string
}

func (c *conn) IsValid() bool                       { return !c.invalid && c.client.Connected() }
func (c *conn) Close() error                        { return c.client.Close() }
func (c *conn) Begin() (driver.Tx, error)           { return nil, errUnsupported }
func (c *conn) Prepare(string) (driver.Stmt, error) { return nil, errUnsupported }
func (c *conn) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := c.QueryContext(ctx, "SELECT 1", nil)
	if err != nil {
		return err
	}
	defer r.Close()
	var dest [1]driver.Value
	if err := r.Next(dest[:]); err != nil {
		return err
	}
	if dest[0] != int64(1) {
		return errProtocol
	}
	return nil
}
func (c *conn) ResetSession(context.Context) error { c.schema = ""; return nil }
func (c *conn) SetSchema(schema string)            { c.schema = schema }

func (c *conn) call(op int16, data []byte) (*wire.ResponseOperation, error) {
	if !c.IsValid() {
		return nil, driver.ErrBadConn
	}
	c.sequence++
	req := wire.NewRequestOperation(op, c.sequence, data)
	resp := wire.NewResponseOperation(c.sequence)
	if err := c.client.Do(req, resp); err != nil {
		c.invalid = true
		return nil, err
	}
	return resp, resp.CheckStatus()
}

const pageSize = 256

func (c *conn) execute(ctx context.Context, sqlText string, args []driver.NamedValue) (*wire.ResponseOperation, wire.QuerySQLResult, error) {
	var header wire.QuerySQLResult
	if err := ctx.Err(); err != nil {
		return nil, header, err
	}
	schema := c.schema
	if schema == "" {
		schema = "PUBLIC"
	}
	timeout := int64(10000)
	if deadline, ok := ctx.Deadline(); ok {
		timeout = max(1, min(timeout, time.Until(deadline).Milliseconds()))
	}
	// The SQL_EXEC request uses an implicit transaction, default time zone
	// and an empty property tuple. bytes.Buffer writes cannot fail.
	var b bytes.Buffer
	wire.WritePackedNull(&b)
	wire.WritePackedString(&b, schema)
	wire.WritePackedInt64(&b, pageSize)
	wire.WritePackedInt64(&b, timeout)
	wire.WritePackedNull(&b)
	wire.WritePackedNull(&b)
	wire.WritePackedInt64(&b, 0)
	wire.WritePackedBytes(&b, []byte{0})
	wire.WritePackedString(&b, sqlText)
	if len(args) == 0 {
		wire.WritePackedNull(&b)
	} else {
		payload, err := parameters(args)
		if err != nil {
			return nil, header, err
		}
		wire.WritePackedInt64(&b, int64(len(args)))
		wire.WritePackedBytes(&b, payload)
	}
	wire.WritePackedTimestamp(&b, time.Now())
	resp, err := c.call(wire.OpSqlExecute, b.Bytes())
	if err != nil {
		return nil, header, err
	}
	header, err = wire.ReadQuerySQLResponseHeader(header, resp)
	if err != nil {
		c.invalid = true
	}
	return resp, header, err
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	_, h, err := c.execute(ctx, query, args)
	if err != nil {
		return nil, err
	}
	if h.HasRowSet {
		if h.HasMore {
			if err := c.closeCursor(h.ResourceId); err != nil {
				return nil, err
			}
		}
		return driver.ResultNoRows, nil
	}
	if h.AffectedRows < 0 {
		return driver.ResultNoRows, nil
	}
	return driver.RowsAffected(h.AffectedRows), nil
}

func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	resp, h, err := c.execute(ctx, query, args)
	if err != nil {
		return nil, err
	}
	if !h.HasRowSet {
		return nil, errUnsupported
	}
	r := &rows{c: c, ctx: ctx, id: h.ResourceId, more: h.HasMore, reader: resp.GetMessage()}
	r.meta, err = wire.NewResultSetMetadataFromReader(r.reader)
	if err == nil {
		err = r.readSize()
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}
func (c *conn) closeCursor(id int64) error {
	var b bytes.Buffer
	wire.WritePackedInt64(&b, id)
	_, err := c.call(wire.OpSqlCursorClose, b.Bytes())
	if err != nil {
		c.invalid = true
	}
	return err
}

type rows struct {
	c              *conn
	ctx            context.Context
	meta           *wire.ResultSetMetadata
	reader         io.Reader
	id, left       int64
	more, followup bool
}

func (r *rows) Columns() []string {
	names := make([]string, len(r.meta.Columns))
	for i, col := range r.meta.Columns {
		names[i] = col.Name
	}
	return names
}
func (r *rows) ColumnTypeDatabaseTypeName(i int) string { return r.meta.Columns[i].Type.SQLTypeName }
func (r *rows) Close() error {
	if !r.more {
		return nil
	}
	r.more = false
	return r.c.closeCursor(r.id)
}
func (r *rows) readSize() error {
	n, err := wire.ReadPackedInt64(r.reader)
	if err != nil || n < 0 || n > pageSize {
		return errProtocol
	}
	r.left = n
	return nil
}
func (r *rows) Next(dest []driver.Value) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.left == 0 {
		if !r.more {
			return io.EOF
		}
		var b bytes.Buffer
		wire.WritePackedInt64(&b, r.id)
		resp, err := r.c.call(wire.OpSqlCursorNextPage, b.Bytes())
		if err != nil {
			return err
		}
		r.reader = resp.GetMessage()
		if err := r.readSize(); err != nil {
			return err
		}
		if r.left == 0 {
			return errProtocol
		}
	}
	raw, err := wire.ReadPackedBytes(r.reader)
	if err != nil {
		return err
	}
	r.left--
	if r.left == 0 && r.more {
		// The initial page carries HasMore in the header. Subsequent pages
		// carry the flag after the last tuple.
		if r.followup {
			r.more, err = wire.ReadPackedBool(r.reader)
			if err != nil {
				return err
			}
		}
		r.followup = true
	}
	return decodeRow(raw, r.meta.Columns, dest)
}
