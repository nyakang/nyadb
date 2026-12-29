// Package hbase implements the DBX HBase REST surface over neutral NyaDB
// metadata and data-document contracts.
package hbase

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

const defaultNamespace = "default"

type Session struct {
	mu      sync.Mutex
	profile connections.Profile
	secret  string
	client  *http.Client
	base    string
	ctx     context.Context
	cancel  context.CancelFunc
	closed  bool
	active  sync.WaitGroup
}

type namespaceResponse struct {
	Namespaces []string `json:"Namespace"`
}
type tableListResponse struct {
	Tables []struct {
		Name string `json:"name"`
	} `json:"table"`
}
type schemaResponse struct {
	Name     string           `json:"name"`
	Families []familyResponse `json:"ColumnSchema"`
}
type familyResponse struct {
	Name       string         `json:"name"`
	Properties map[string]any `json:"-"`
}
type scanResponse struct {
	Rows []restRow `json:"Row"`
}
type restRow struct {
	Key   string     `json:"key"`
	Cells []restCell `json:"Cell"`
}
type restCell struct {
	Column    string `json:"column"`
	Value     string `json:"$"`
	Timestamp uint64 `json:"timestamp,omitempty"`
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.HBase || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	scheme := "http"
	if p.TLSMode != "disable" {
		scheme = "https"
	}
	root, cancel := context.WithCancel(context.Background())
	dialer := &net.Dialer{Timeout: time.Duration(p.HBaseOptions.ConnectTimeoutSeconds) * time.Second}
	tlsConfig, err := hbaseTLSConfig(p)
	if err != nil {
		cancel()
		return nil, safeError(err)
	}
	transport := &http.Transport{TLSClientConfig: tlsConfig, DialContext: dialer.DialContext}
	s := &Session{profile: p, secret: password, base: scheme + "://" + net.JoinHostPort(p.Host, fmt.Sprint(p.Port)), client: &http.Client{Transport: transport}, ctx: root, cancel: cancel}
	var version string
	err = s.withRequest(ctx, http.MethodGet, "/version", nil, "text/plain", func(body []byte, _ http.Header) error { version = string(body); return nil })
	if err == nil && !strings.Contains(strings.ToLower(version), "rest") {
		err = contract.ErrUnsupported
	}
	if err != nil || ctx.Err() != nil {
		_ = s.Close()
		if err == nil {
			err = ctx.Err()
		}
		return nil, safeError(err)
	}
	return s, nil
}

func hbaseTLSConfig(p connections.Profile) (*tls.Config, error) {
	if p.TLSMode == "disable" {
		return nil, nil
	}
	o := p.HBaseOptions
	serverName := o.ServerName
	if serverName == "" {
		serverName = p.Host
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName}
	if p.TLSMode == "require" && o.CAFile == "" {
		cfg.InsecureSkipVerify = true
	}
	if o.InsecureSkipVerify {
		cfg.InsecureSkipVerify = true
	}
	if o.CAFile != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read HBase TLS CA file: %w", err)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("HBase TLS CA file contains no certificates")
		}
		cfg.RootCAs = pool
	}
	if o.ClientCertFile != "" {
		cert, err := tls.LoadX509KeyPair(o.ClientCertFile, o.ClientKeyFile)
		if err != nil {
			return nil, fmt.Errorf("load HBase TLS client certificate/key: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func (s *Session) ProfileID() int64   { return s.profile.ID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Catalog() string    { return defaultNamespace }
func (s *Session) Namespace(name string) contract.NamespaceRef {
	return namespaceRef(s, name)
}
func (s *Session) Alive() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }
func (s *Session) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(connections.HBase)
	return d.Capabilities
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.active.Wait()
	s.mu.Lock()
	s.secret = ""
	s.mu.Unlock()
	if t, ok := s.client.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	return nil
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
	child, cancel := context.WithTimeout(ctx, time.Duration(s.profile.HBaseOptions.QueryTimeoutSeconds)*time.Second)
	stop := context.AfterFunc(s.ctx, cancel)
	return child, func() { stop(); cancel(); s.active.Done() }, nil
}

func (s *Session) withRequest(ctx context.Context, method, path string, body io.Reader, accept string, consume func([]byte, http.Header) error) error {
	child, done, err := s.request(ctx)
	if err != nil {
		return err
	}
	defer done()
	req, err := http.NewRequestWithContext(child, method, s.base+path, body)
	if err != nil {
		return err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.profile.Username != "" {
		req.SetBasicAuth(s.profile.Username, s.password())
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return safeError(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HBase REST request failed (%s): %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	if consume != nil {
		return consume(raw, resp.Header)
	}
	return nil
}
func (s *Session) password() string { s.mu.Lock(); defer s.mu.Unlock(); return s.secret }
func safeError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{contract.ErrRevoked, contract.ErrUnsupported, connections.ErrInvalid, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	return err
}

func validPart(v string) bool { return v != "" && len(v) <= 1024 && !strings.ContainsAny(v, "/?#\r\n") }
func namespaceRef(s *Session, name string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.ProfileID(), Catalog: name}
}
func (s *Session) checkNamespace(n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n.ProfileID != s.ProfileID() || !validPart(n.Catalog) || n.Schema != "" {
		return connections.ErrInvalid
	}
	return nil
}
func qualified(namespace, table string) string {
	if namespace == "" || namespace == defaultNamespace {
		return table
	}
	return namespace + ":" + table
}
func pathPart(v string) string { return url.PathEscape(v) }
func tablePath(namespace, table, suffix string) string {
	return "/" + pathPart(qualified(namespace, table)) + suffix
}

func (s *Session) Namespaces(ctx context.Context) (out []contract.Namespace, err error) {
	err = s.withRequest(ctx, http.MethodGet, "/namespaces", nil, "application/json", func(raw []byte, _ http.Header) error {
		var v namespaceResponse
		if e := json.Unmarshal(raw, &v); e != nil {
			return e
		}
		sort.Strings(v.Namespaces)
		for _, n := range v.Namespaces {
			if validPart(n) {
				out = append(out, contract.Namespace{Ref: namespaceRef(s, n), Label: n})
			}
		}
		if len(out) == 0 {
			out = []contract.Namespace{{Ref: namespaceRef(s, defaultNamespace), Label: defaultNamespace}}
		}
		return nil
	})
	return
}
func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) (out []contract.DBObject, err error) {
	if err = s.checkNamespace(n); err != nil {
		return nil, err
	}
	err = s.withRequest(ctx, http.MethodGet, "/", nil, "application/json", func(raw []byte, _ http.Header) error {
		var v tableListResponse
		if e := json.Unmarshal(raw, &v); e != nil {
			return e
		}
		sort.Slice(v.Tables, func(i, j int) bool { return v.Tables[i].Name < v.Tables[j].Name })
		for _, t := range v.Tables {
			ns, name := splitQualified(t.Name)
			if ns != n.Catalog || !validPart(name) {
				continue
			}
			out = append(out, contract.DBObject{Ref: n.Object("table", name), Name: name, Kind: "TABLE", Engine: "Apache HBase"})
		}
		return nil
	})
	return
}
func splitQualified(v string) (string, string) {
	if i := strings.IndexByte(v, ':'); i >= 0 {
		return v[:i], v[i+1:]
	}
	return defaultNamespace, v
}
func (s *Session) checkObject(o contract.ObjectRef) error {
	if err := s.checkNamespace(o.Namespace()); err != nil {
		return err
	}
	if o.Kind != "table" && o.Kind != "TABLE" {
		return contract.ErrUnsupported
	}
	if !validPart(o.Name) {
		return connections.ErrInvalid
	}
	return nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if err := s.checkObject(o); err != nil {
		return nil, err
	}
	var schema schemaResponse
	err := s.withRequest(ctx, http.MethodGet, tablePath(o.Catalog, o.Name, "/schema"), nil, "application/json", func(raw []byte, _ http.Header) error { return json.Unmarshal(raw, &schema) })
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: "TABLE", Engine: "Apache HBase", Editable: !s.profile.HBaseOptions.ReadOnly}
	for i, f := range schema.Families {
		if f.Name == "" {
			continue
		}
		t.Columns = append(t.Columns, contract.StructureColumn{Name: f.Name, Type: "COLUMN_FAMILY", DataType: "COLUMN_FAMILY", Position: int64(i + 1), Nullable: true, ValueKind: contract.Text})
	}
	return t, nil
}

type rowValue struct {
	key      string
	keyBytes []byte
	cells    map[string][]byte
}

func decodeB64(v string) ([]byte, error) { return base64.StdEncoding.DecodeString(v) }
func encodeB64(v []byte) string          { return base64.StdEncoding.EncodeToString(v) }
func (s *Session) scan(ctx context.Context, namespace, table, prefix string, limit int) ([]rowValue, bool, error) {
	if limit < 1 || limit > 1000 {
		return nil, false, connections.ErrInvalid
	}
	scanner := map[string]any{"batch": limit, "maxVersions": 1}
	if prefix != "" {
		scanner["startRow"] = encodeB64([]byte(prefix))
	}
	body, _ := json.Marshal(scanner)
	var location string
	err := s.withRequest(ctx, http.MethodPut, tablePath(namespace, table, "/scanner"), strings.NewReader(string(body)), "", func(_ []byte, h http.Header) error {
		location = h.Get("Location")
		if location == "" {
			return errors.New("HBase REST did not return scanner location")
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	path := location
	if u, e := url.Parse(location); e == nil && u.Path != "" {
		path = u.EscapedPath()
		if u.RawQuery != "" {
			path += "?" + u.RawQuery
		}
	}
	defer func() { _ = s.withRequest(context.Background(), http.MethodDelete, path, nil, "", nil) }()
	var rows []rowValue
	for len(rows) <= limit {
		var part scanResponse
		err = s.withRequest(ctx, http.MethodGet, path, nil, "application/json", func(raw []byte, _ http.Header) error {
			if len(strings.TrimSpace(string(raw))) == 0 {
				part.Rows = nil
				return nil
			}
			if e := json.Unmarshal(raw, &part); e != nil {
				return fmt.Errorf("decode HBase scanner response: %w (%q)", e, string(raw))
			}
			return nil
		})
		if err != nil {
			return nil, false, err
		}
		if len(part.Rows) == 0 {
			break
		}
		for _, r := range part.Rows {
			kb, e := decodeB64(r.Key)
			if e != nil {
				return nil, false, e
			}
			rv := rowValue{key: string(kb), keyBytes: kb, cells: map[string][]byte{}}
			for _, c := range r.Cells {
				col, e := decodeB64(c.Column)
				if e != nil {
					return nil, false, e
				}
				val, e := decodeB64(c.Value)
				if e != nil {
					return nil, false, e
				}
				rv.cells[string(col)] = val
			}
			rows = append(rows, rv)
			if len(rows) >= limit {
				break
			}
		}
		if len(part.Rows) == 0 {
			break
		}
	}
	return rows, len(rows) >= limit, nil
}

func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if err := s.checkObject(o); err != nil {
		return nil, err
	}
	return &dataLease{session: s, object: o}, nil
}

type dataLease struct {
	session *Session
	object  contract.ObjectRef
	mu      sync.Mutex
	closed  bool
}

func (l *dataLease) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	return nil
}
func (l *dataLease) ensure() error {
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return contract.ErrRevoked
	}
	if !l.session.Alive() {
		return contract.ErrRevoked
	}
	return nil
}
func (l *dataLease) Runtime() contract.DataRuntime {
	r := l.session.DataRuntime()
	r.ReserveDocument = nil
	r.Saver = func(ctx context.Context, id int64, db, table string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
		if err := l.ensure(); err != nil {
			return nil, err
		}
		if id != l.object.ProfileID || db != l.object.Catalog || table != l.object.Name {
			return nil, connections.ErrInvalid
		}
		return l.session.save(ctx, l.object, edits)
	}
	r.AdvancedLoader = func(ctx context.Context, id int64, db, table string, o contract.DataOptions) (*contract.DataPage, error) {
		if err := l.ensure(); err != nil {
			return nil, err
		}
		return l.session.page(ctx, id, db, table, o)
	}
	r.TableMetadata = func(ctx context.Context, id int64, db, table string) (*contract.TableStructure, error) {
		if err := l.ensure(); err != nil {
			return nil, err
		}
		return l.session.TableMetadata(ctx, l.object)
	}
	return r
}

func (s *Session) DataRuntime() contract.DataRuntime {
	return contract.DataRuntime{PageCancellationAcknowledged: true, ReserveDocument: s.ReserveDataDocument, AdvancedLoader: s.page, Saver: func(ctx context.Context, id int64, db, table string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
		return s.save(ctx, contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: table}, edits)
	}, TableMetadata: func(ctx context.Context, id int64, db, table string) (*contract.TableStructure, error) {
		return s.TableMetadata(ctx, contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: table})
	}, Capabilities: s.Capabilities(), EditKinds: []string{"insert", "update", "delete"}, ReadScopeHint: "HBase REST scanner reads an original live row range."}
}

func (s *Session) page(ctx context.Context, id int64, namespace, table string, o contract.DataOptions) (*contract.DataPage, error) {
	obj := o.Object
	if obj.ProfileID == 0 {
		obj = contract.ObjectRef{ProfileID: id, Catalog: namespace, Kind: "table", Name: table}
	}
	if obj.ProfileID != id || obj.Catalog != namespace || obj.Name != table {
		return nil, connections.ErrInvalid
	}
	if o.Offset != 0 {
		return nil, contract.ErrUnsupported
	}
	if o.Limit < 1 || o.Limit > 999 {
		return nil, connections.ErrInvalid
	}
	rows, more, err := s.scan(ctx, namespace, table, "", o.Limit+1)
	if err != nil {
		return nil, err
	}
	if len(rows) > o.Limit {
		rows = rows[:o.Limit]
	}
	columns := []string{"row_key"}
	seen := map[string]bool{"row_key": true}
	for _, r := range rows {
		for c := range r.cells {
			if !seen[c] {
				seen[c] = true
				columns = append(columns, c)
			}
		}
	}
	sort.Strings(columns[1:])
	editable := !s.profile.HBaseOptions.ReadOnly
	page := &contract.DataPage{Object: obj, Database: namespace, Table: table, Columns: columns, ColumnKinds: make([]string, len(columns)), Offset: 0, Limit: o.Limit, HasMore: more, Editable: &editable, LiveRead: true, PagingMode: "offset"}
	for i, c := range columns {
		page.ColumnKinds[i] = "TEXT"
		if c == "row_key" {
			page.ColumnKinds[i] = "ROW_KEY"
		}
		page.ColumnMetadata = append(page.ColumnMetadata, contract.StructureColumn{Name: c, Type: page.ColumnKinds[i], DataType: page.ColumnKinds[i], Position: int64(i + 1), Nullable: true, ValueKind: contract.Text})
	}
	for _, r := range rows {
		cells := make([]contract.DataCell, len(columns))
		original := make([]contract.Cell, len(columns))
		for i, c := range columns {
			var v []byte
			if c == "row_key" {
				v = r.keyBytes
			} else {
				v = r.cells[c]
			}
			cell := contract.Cell{Kind: contract.Text, Text: string(v)}
			original[i] = cell.Clone()
			copy := cell.Clone()
			cells[i] = contract.DataCell{Value: &copy, Text: cell.Text}
		}
		page.Rows = append(page.Rows, cells)
		values := make([][]byte, len(original))
		for i, cell := range original {
			if cell.Kind != contract.Null {
				values[i] = []byte(cell.Text)
			}
		}
		ref := contract.RowRef{Object: obj, Database: namespace, Table: table, Columns: append([]string(nil), columns...), Values: values, TypedValues: cloneCells(original)}
		page.RowRefs = append(page.RowRefs, &ref)
		page.RowSnapshots = append(page.RowSnapshots, &contract.RowSnapshot{Ref: ref, Mode: "values", Original: original, Columns: append([]string(nil), columns...)})
	}
	return page, nil
}

func cloneCells(cells []contract.Cell) []contract.Cell {
	out := make([]contract.Cell, len(cells))
	for i, cell := range cells {
		out[i] = cell.Clone()
	}
	return out
}

func snapshotForRow(obj contract.ObjectRef, namespace, table string, columns []string, row rowValue) *contract.RowSnapshot {
	original := make([]contract.Cell, len(columns))
	values := make([][]byte, len(columns))
	for i, column := range columns {
		var value []byte
		if column == "row_key" {
			value = row.keyBytes
		} else {
			value = row.cells[column]
		}
		if value == nil {
			original[i] = contract.Cell{Kind: contract.Null}
			continue
		}
		original[i] = contract.Cell{Kind: contract.Text, Text: string(value)}
		values[i] = append([]byte(nil), value...)
	}
	ref := contract.RowRef{Object: obj, Database: namespace, Table: table, Columns: append([]string(nil), columns...), Values: values, TypedValues: cloneCells(original)}
	return &contract.RowSnapshot{Ref: ref, Mode: "values", Original: original, Columns: append([]string(nil), columns...)}
}

func (s *Session) findRow(ctx context.Context, namespace, table, key string) (*rowValue, error) {
	rows, _, err := s.scan(ctx, namespace, table, "", 1000)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].key == key {
			return &rows[i], nil
		}
	}
	return nil, contract.ErrDataConflict
}

func sameCell(a, b contract.Cell) bool {
	if a.Kind != b.Kind {
		return false
	}
	return a.Kind == contract.Null || a.Text == b.Text
}

func matchesSnapshot(row *rowValue, snapshot *contract.RowSnapshot) bool {
	if snapshot == nil || len(snapshot.Original) == 0 || len(snapshot.Columns) != len(snapshot.Original) {
		return false
	}
	for i, column := range snapshot.Columns {
		var value []byte
		if column == "row_key" {
			value = row.keyBytes
		} else {
			value = row.cells[column]
		}
		current := contract.Cell{Kind: contract.Null}
		if value != nil {
			current = contract.Cell{Kind: contract.Text, Text: string(value)}
		}
		if !sameCell(current, snapshot.Original[i]) {
			return false
		}
	}
	return true
}

func (s *Session) save(ctx context.Context, obj contract.ObjectRef, edits []contract.DataEdit) (*contract.DataEditResult, error) {
	if s.profile.HBaseOptions.ReadOnly {
		return nil, contract.ErrUnsupported
	}
	if len(edits) != 1 {
		return nil, contract.ErrUnsupported
	}
	edit := edits[0]
	result := &contract.DataEditResult{RefreshRequired: true, CommitConfirmed: true}
	if edit.Kind == "delete" {
		if edit.Original == nil || len(edit.Original.Original) == 0 {
			return nil, connections.ErrInvalid
		}
		current, err := s.findRow(ctx, obj.Catalog, obj.Name, edit.Original.Original[0].Text)
		if err != nil {
			result.CommitConfirmed = false
			return result, err
		}
		if !matchesSnapshot(current, edit.Original) {
			result.CommitConfirmed = false
			return result, contract.ErrDataConflict
		}
		if err := s.deleteRow(ctx, obj.Catalog, obj.Name, []byte(edit.Original.Original[0].Text)); err != nil {
			result.CommitConfirmed = false
			return result, err
		}
		result.Applied = 1
		result.Outcomes = []contract.DataEditOutcome{{Kind: "delete", Original: edit.Original}}
		return result, nil
	}
	if edit.Kind != "insert" && edit.Kind != "update" {
		return nil, contract.ErrUnsupported
	}
	var key string
	var values map[string][]byte = map[string][]byte{}
	var original []contract.Cell
	if edit.Kind == "update" {
		if edit.Original == nil || len(edit.Original.Original) == 0 {
			return nil, connections.ErrInvalid
		}
		original = edit.Original.Original
		current, err := s.findRow(ctx, obj.Catalog, obj.Name, original[0].Text)
		if err != nil {
			result.CommitConfirmed = false
			return result, err
		}
		if !matchesSnapshot(current, edit.Original) {
			result.CommitConfirmed = false
			return result, contract.ErrDataConflict
		}
		key = original[0].Text
		for i, c := range edit.Original.Columns {
			if i > 0 && i < len(original) {
				values[c] = []byte(original[i].Text)
			}
		}
	} else {
		key = edit.Values["row_key"].Text
		if key == "" {
			return nil, connections.ErrInvalid
		}
		if current, findErr := s.findRow(ctx, obj.Catalog, obj.Name, key); findErr == nil && current != nil {
			result.CommitConfirmed = false
			return result, contract.ErrDataConflict
		} else if findErr != nil && !errors.Is(findErr, contract.ErrDataConflict) {
			result.CommitConfirmed = false
			return result, findErr
		}
	}
	if key == "" {
		return nil, connections.ErrInvalid
	}
	for c, v := range edit.Values {
		if c == "row_key" {
			continue
		}
		if v.Null || v.Kind == contract.Null {
			continue
		}
		values[c] = []byte(v.Text)
	}
	if len(values) == 0 {
		return nil, connections.ErrInvalid
	}
	cells := make([]map[string]string, 0, len(values))
	for c, v := range values {
		cells = append(cells, map[string]string{"column": encodeB64([]byte(c)), "$": encodeB64(v)})
	}
	body, _ := json.Marshal(map[string]any{"Row": []any{map[string]any{"key": encodeB64([]byte(key)), "Cell": cells}}})
	err := s.withRequest(ctx, http.MethodPut, tablePath(obj.Catalog, obj.Name, "/"+url.PathEscape(encodeB64([]byte(key)))), strings.NewReader(string(body)), "", nil)
	if err != nil {
		result.CommitConfirmed = false
		return result, err
	}
	result.Applied = 1
	savedRow, savedErr := s.findRow(ctx, obj.Catalog, obj.Name, key)
	if savedErr != nil {
		result.CommitConfirmed = false
		result.CommitUncertain = true
		return result, errors.Join(contract.ErrDataCommitUncertain, savedErr)
	}
	savedColumns := []string{"row_key"}
	for column := range savedRow.cells {
		savedColumns = append(savedColumns, column)
	}
	sort.Strings(savedColumns[1:])
	saved := snapshotForRow(obj, obj.Catalog, obj.Name, savedColumns, *savedRow)
	result.Outcomes = []contract.DataEditOutcome{{Kind: edit.Kind, Original: edit.Original, Saved: saved, PreviewColumns: append([]string(nil), savedColumns...), Previews: snapshotPreviews(saved)}}
	return result, nil
}

func snapshotPreviews(snapshot *contract.RowSnapshot) []contract.DataCell {
	if snapshot == nil {
		return nil
	}
	out := make([]contract.DataCell, len(snapshot.Original))
	for i := range snapshot.Original {
		cell := snapshot.Original[i].Clone()
		out[i] = contract.DataCell{Value: &cell, Text: cell.Display(), Null: cell.Kind == contract.Null}
	}
	return out
}

func (s *Session) deleteRow(ctx context.Context, namespace, table string, key []byte) error {
	return s.withRequest(ctx, http.MethodDelete, tablePath(namespace, table, "/"+url.PathEscape(encodeB64(key))), nil, "", nil)
}

var _ contract.Session = (*Session)(nil)
var _ contract.MetadataProvider = (*Session)(nil)
var _ contract.DataProvider = (*Session)(nil)
var _ contract.DataDocumentsProvider = (*Session)(nil)
