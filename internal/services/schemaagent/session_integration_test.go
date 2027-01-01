package schemaagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

// Each fixture owns NYADB.GRID_TEST (ID primary key, LABEL, PRICE, ENABLED)
// and GRID_VIEW (ID, LABEL). Row 1 contains 你好 and row 2 has a NULL label.
func TestVastbaseSession(t *testing.T) { verifySchemaAgent(t, connections.Vastbase) }
func TestUXDBSession(t *testing.T)     { verifySchemaAgent(t, connections.UXDB) }
func TestCacheSession(t *testing.T)    { verifySchemaAgent(t, connections.Cache) }
func TestVerticaSession(t *testing.T)  { verifySchemaAgent(t, connections.Vertica) }
func TestHighGoSession(t *testing.T)   { verifySchemaAgent(t, connections.HighGo) }
func TestGBase8aSession(t *testing.T)  { verifySchemaAgent(t, connections.GBase8a) }
func TestGBase8sSession(t *testing.T)  { verifySchemaAgent(t, connections.GBase8s) }
func TestGBase8cSession(t *testing.T)  { verifySchemaAgent(t, connections.GBase8c) }
func TestOscarSession(t *testing.T)    { verifySchemaAgent(t, connections.Oscar) }
func TestXuguSession(t *testing.T)     { verifySchemaAgent(t, connections.Xugu) }
func TestYashanDBSession(t *testing.T) { verifySchemaAgent(t, connections.YashanDB) }

func verifySchemaAgent(t *testing.T, kind connections.Kind) {
	prefix := "NYADB_" + strings.ToUpper(string(kind))
	if os.Getenv(prefix+"_IT") != "1" {
		t.Skip("requires isolated " + string(kind))
	}
	dir := os.Getenv(prefix + "_FIXTURE")
	var login struct {
		Username, Password, Database string
		Port                         uint16
	}
	loginFile := "login.json"
	if kind == connections.UXDB {
		loginFile = "readonly.json"
	}
	raw, err := os.ReadFile(filepath.Join(dir, loginFile))
	if err != nil || json.Unmarshal(raw, &login) != nil || login.Database == "" || login.Username == "" || login.Password == "" {
		t.Fatal("fixture login")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	address := string(kind) + "://" + url.User(login.Username).String() + "@127.0.0.1/" + login.Database
	if mode := os.Getenv(prefix + "_TLS"); kind.SupportsSchemaAgentTLS() && mode != "" {
		address += "?sslmode=" + url.QueryEscape(mode)
	}
	uri, err := connections.ParseURI(address)
	if err != nil {
		t.Fatal(err)
	}
	if kind == connections.GBase8s {
		uri, err = connections.ParseURI("jdbc:gbasedbt-sqli://" + url.User(login.Username).String() + "@127.0.0.1/" + login.Database + ":GBASEDBTSERVER=gbase8s")
		if err != nil {
			t.Fatal(err)
		}
	}
	p := uri.Profile
	if login.Port != 0 {
		p.Port = login.Port
	}
	p.ID = 84
	root := t.TempDir()
	store, err := driverstore.New(root)
	if err != nil {
		t.Fatal(err)
	}
	product, err := Product(kind)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.Import(ctx, product, filepath.Join(dir, string(kind)+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	a := &p.SchemaAgentOptions
	a.DriverDirectory, a.DriverVersion, a.DriverSHA256 = root, pin.Version, pin.SHA256
	a.ConnectTimeoutSeconds, a.QueryTimeoutSeconds = 180, 60
	provider := Provider{}
	if kind.SupportsSchemaAgentTLS() {
		if kind == connections.Vastbase && os.Getenv("NYADB_VASTBASE_MTLS") == "1" {
			a.ClientCertFile = filepath.Join(dir, "nyadb.crt")
			a.ClientKeyFile = filepath.Join(dir, "nyadb.key")
		}
		switch p.TLSMode {
		case "verify-ca", "verify-full":
			a.CAFile = filepath.Join(dir, "ca.pem")
			if p.TLSMode == "verify-ca" {
				p.Host = "localhost" // Deliberately outside the server certificate SANs.
			}
			verifyServerTLSFailures(t, ctx, p, dir, login.Password)
		case "disable":
			if os.Getenv(prefix+"_PLAINTEXT_ONLY") == "1" {
				secure := p
				secure.TLSMode = "require"
				rejectTLSLogin(t, ctx, secure, login.Password, "TLS unavailable")
			}
		}
		if a.ClientCertFile != "" {
			verifyVastbaseClientTLS(t, ctx, p, dir, login.Password)
		}
	}
	opened, err := provider.Open(ctx, p, login.Password)
	if err != nil {
		t.Fatal("open", err)
	}
	defer opened.Close()
	s := opened.(*Session)
	if kind == connections.UXDB {
		verifyUXDBCatalog(t, ctx, s, p, login.Password)
		return
	}
	readOnly := kind == connections.GBase8a
	lower := readOnly || kind == connections.Vastbase || kind == connections.GBase8c || kind == connections.GBase8s || kind == connections.HighGo || kind == connections.Vertica
	ident := func(name string) string {
		if lower {
			return strings.ToLower(name)
		}
		return name
	}
	if s.Catalog() != login.Database || s.Capabilities().EditableTables == readOnly {
		t.Fatal("catalog or capabilities")
	}
	ns, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	schema := ident("NYADB")
	found := false
	for _, n := range ns {
		if strings.ContainsRune(n.Label, 0) {
			t.Fatal("pseudo schema")
		}
		if n.Label == schema && n.Ref == s.Namespace(schema) {
			found = true
		}
	}
	if !found {
		t.Fatal("schema identity")
	}
	o := s.Namespace(schema).Object("table", ident("GRID_TEST"))
	view := s.Namespace(schema).Object("view", ident("GRID_VIEW"))
	meta, err := s.TableMetadata(ctx, o)
	if err != nil || meta.Object != o || len(meta.Columns) != 4 || meta.Columns[0].Key != "PRI" || meta.Columns[0].Nullable || !meta.Columns[1].Nullable || kind != connections.Vertica && (len(meta.Indexes) == 0 || !meta.Indexes[0].Unique) || kind == connections.Vertica && !strings.Contains(meta.Definition, "ENABLED") || !strings.Contains(meta.Definition, "CREATE TABLE") || meta.Editable {
		t.Fatal("table structure", err)
	}
	m, err := s.TableMetadata(ctx, view)
	if err != nil || m.Object != view || len(m.Columns) != 2 || !strings.Contains(m.Definition, o.Name) || m.Editable {
		t.Fatal("view source", err)
	}
	wrong := o
	if kind == connections.GBase8a {
		// Other databases are legitimate catalog choices. An extra
		// schema must never be silently ignored.
		wrong.Schema = "elsewhere"
	} else {
		wrong.Catalog = "elsewhere"
	}
	if _, err = s.TableMetadata(ctx, wrong); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign object")
	}
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	if kind == connections.HighGo {
		expect := "off"
		if p.TLSMode != "disable" && (p.TLSMode != "prefer" || os.Getenv(prefix+"_PLAINTEXT_ONLY") != "1") {
			expect = "on"
		}
		result, e := q.Execute(ctx, schema, "SELECT CASE WHEN ssl THEN 'on' ELSE 'off' END FROM pg_catalog.pg_stat_ssl WHERE pid=pg_catalog.pg_backend_pid()")
		if e != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != expect {
			t.Fatal("wrong HighGo TLS state", e)
		}
	}
	file, ok := q.(contract.QueryFileLease)
	if !ok {
		t.Fatal("file support")
	}
	script := "\ufeffSELECT COUNT(*) FROM NYADB.GRID_TEST; SELECT ID,LABEL FROM GRID_TEST WHERE ID=1;"
	if kind == connections.Cache {
		// The Cache driver resolves unqualified names against SQLUser.
		script = strings.Replace(script, "FROM GRID_TEST", "FROM NYADB.GRID_TEST", 1)
	}
	r, err := file.ExecuteFile(ctx, schema, strings.NewReader(ident(script)))
	if err != nil || len(r.Sets) != 2 || len(r.Sets[1].Rows) != 1 || r.Sets[1].Rows[0][1].Text != "你好" {
		t.Fatal("script", err)
	}
	if kind == connections.Xugu {
		short, err := q.Execute(ctx, schema, "SELECT 4273,CAST(NULL AS SMALLINT),CAST(1234567890123 AS BIGINT)")
		if err != nil || len(short.Sets) != 1 || len(short.Sets[0].Rows) != 1 || len(short.Sets[0].Columns) != 3 {
			t.Fatal("Xugu integer types", err)
		}
		set := short.Sets[0]
		if set.Columns[0].DatabaseType != "SHORT" || set.Rows[0][0].Kind != contract.Integer || set.Rows[0][0].Text != "4273" || set.Rows[0][1].Kind != contract.Null || set.Rows[0][2].Text != "1234567890123" {
			t.Fatal("Xugu integer projection")
		}
	}
	failed, err := q.Execute(ctx, schema, ident("SELECT * FROM NYADB.NYA_MISSING; SELECT ID FROM NYADB.GRID_TEST"))
	if err == nil || len(failed.Steps) != 2 || failed.Steps[1].State != "not_started" {
		t.Fatal("error boundary", err)
	}
	if _, err = q.Execute(ctx, schema, ident("SELECT ID FROM NYADB.GRID_TEST")); err != nil {
		t.Fatal("original session after error", err)
	}
	reads := s.DataReads()
	opt := contract.DataOptions{Object: o, Limit: 1, SortColumn: ident("ID")}
	page, err := reads.AdvancedLoader(ctx, p.ID, schema, o.Name, opt)
	if err != nil || page.Editable == nil || *page.Editable == readOnly || !page.HasMore || len(page.Rows) != 1 || page.Rows[0][1].Text != "你好" || page.Rows[0][2].Value.Kind != contract.Decimal || page.StableOrder == readOnly {
		t.Fatal("first page", err)
	}
	opt.Offset = 1
	page, err = reads.AdvancedLoader(ctx, p.ID, schema, o.Name, opt)
	if err != nil || len(page.Rows) != 1 || page.Rows[0][0].Text != "2" || !page.Rows[0][1].Null || page.HasMore {
		t.Fatal("offset", err)
	}
	opt.Object, opt.Offset, opt.FilterColumn, opt.FilterMode, opt.FilterValue = view, 0, ident("LABEL"), "equal", "你好"
	page, err = reads.AdvancedLoader(ctx, p.ID, schema, view.Name, opt)
	if err != nil || len(page.Rows) != 1 || page.HasMore || page.Rows[0][0].Text != "1" || page.Editable == nil || *page.Editable || strings.Contains(page.QuerySQL, "你好") {
		t.Fatal("filtered view", err)
	}
	opt.FilterValue = "a'b"
	page, err = reads.AdvancedLoader(ctx, p.ID, schema, view.Name, opt)
	if err != nil || len(page.Rows) != 0 {
		t.Fatal("quoted filter", err)
	}
	if lower {
		if mode := os.Getenv(prefix + "_MODE"); mode != "" && s.mode != mode {
			t.Fatal("unexpected compatibility mode", s.mode)
		}
		opt.FilterValue = `path\'a`
		page, err = reads.AdvancedLoader(ctx, p.ID, schema, view.Name, opt)
		if err != nil || len(page.Rows) != 0 || strings.Contains(page.QuerySQL, opt.FilterValue) {
			t.Fatal("backslash filter", err)
		}
	}
	if count, err := reads.Count(ctx, p.ID, schema, o.Name); err != nil || count != 2 {
		t.Fatal("count", count, err)
	}
	if kind == connections.HighGo || kind == connections.Vastbase || kind == connections.GBase8c {
		verifyPGCancel(t, ctx, s, q, schema)
		verifyPGForeignKeys(t, ctx, s, q, s.Namespace(schema))
		verifyPGIndexes(t, ctx, s, q, s.Namespace(schema))
		if kind == connections.HighGo || kind == connections.GBase8c {
			verifyPGTableDDL(t, ctx, s, q, s.Namespace(schema))
			verifyPGTriggers(t, ctx, s, q, s.Namespace(schema))
		}
		verifyPGRoutines(t, ctx, s, q, s.Namespace(schema))
		verifyPGSequences(t, ctx, s, q, s.Namespace(schema))
	}
	if kind == connections.Oscar {
		verifyOscarMetadata(t, ctx, s, q, s.Namespace(schema))
	}
	if readOnly {
		verifyGBase8a(t, ctx, s, q, o)
	} else {
		verifyEdits(t, ctx, s, q, s.Namespace(schema))
		if kind == connections.YashanDB {
			verifyYashanImport(t, ctx, s, q, s.Namespace(schema))
		}
	}
	// A new physical session must check its own catalog before dispatch.
	rejectInitialization := func(mismatched *Session) {
		t.Helper()
		initSQL := s.catalogSQL
		pool, err := agentbridge.NewQueryPool(s.runtime.Client, s.editParams, agentbridge.QueryConfig{InitializeSQL: initSQL, ValidateInitialization: mismatched.validateCatalog, Decoder: s.decodeValue, MaxLeases: 1, MaxRows: 5, Split: sqltext.SplitPortable})
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		other, err := pool.ReserveQuery(2)
		if err != nil {
			t.Fatal(err)
		}
		result, err := other.Execute(ctx, schema, ident("SELECT ID FROM NYADB.GRID_TEST"))
		if !errors.Is(err, contract.ErrSQLSessionLost) || !errors.Is(err, connections.ErrInvalid) || len(result.Steps) != 0 {
			t.Fatal("foreign catalog or mode reached execution", err)
		}
	}
	rejectInitialization(&Session{catalog: "NYADB_ABSENT", mode: s.mode})
	if s.mode != "" {
		rejectInitialization(&Session{catalog: s.catalog, mode: "wrong_mode"})
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, schema, ident("SELECT ID FROM NYADB.GRID_TEST")); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("lease survived close", err)
	}
	if _, err = s.Namespaces(ctx); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("metadata survived close", err)
	}
	bad := p
	bad.Database = "NYADB_ABSENT"
	if other, err := provider.Open(ctx, bad, login.Password); err == nil {
		other.Close()
		t.Fatal("wrong database")
	}
	if kind == connections.Cache {
		// The reader has SELECT on the fixture table but no class dictionary access.
		reader := p
		raw, err = os.ReadFile(filepath.Join(dir, "reader.json"))
		if err != nil || json.Unmarshal(raw, &login) != nil || login.Username == p.Username || login.Username == "" || login.Password == "" {
			t.Fatal("reader login")
		}
		reader.Username = login.Username
		other, e := provider.Open(ctx, reader, login.Password)
		if e != nil {
			t.Fatal("reader", e)
		}
		defer other.Close()
		data := contract.ComposeData(other)
		page, e := data.AdvancedLoader(ctx, reader.ID, schema, o.Name, contract.DataOptions{Limit: 2, Object: o})
		if e != nil || len(page.Rows) != 2 || page.Editable == nil || *page.Editable || page.RowSnapshots[0] != nil {
			t.Fatal("dictionary access unexpectedly required or editable", e)
		}
		if _, e = data.Saver(ctx, reader.ID, schema, o.Name, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "9"}}}}); !errors.Is(e, contract.ErrDataReadOnly) {
			t.Fatal("reader save", e)
		}
	}
	if kind == connections.GBase8s {
		// The second disposable database has the same owner and table but no transaction log.
		noLog := p
		noLog.Database = "nyanolog"
		other, err := provider.Open(ctx, noLog, login.Password)
		if err != nil {
			t.Fatal("unlogged fixture", err)
		}
		defer other.Close()
		data := contract.ComposeData(other)
		page, err := data.AdvancedLoader(ctx, p.ID, schema, o.Name, contract.DataOptions{Limit: 2})
		if err != nil || page.Editable == nil || *page.Editable || !page.StableOrder || len(page.ColumnMetadata) != 2 || len(page.Rows) != 0 || !strings.Contains(page.QuerySQL, "`nyanolog`.`grid_test`") {
			t.Fatal("unlogged grid", err)
		}
		if count, e := data.Count(ctx, p.ID, schema, o.Name); e != nil || count != 0 {
			t.Fatal("unlogged count", e)
		}
		if _, err = data.Saver(ctx, p.ID, schema, o.Name, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Text: "1"}}}}); !errors.Is(err, contract.ErrDataReadOnly) {
			t.Fatal("unlogged write", err)
		}
	}
	// Never send incorrect credentials for a real fixture account.
	p.Username = "NYADB_ABSENT_USER"
	invalid := "invalid-fixture-credential"
	if other, err := provider.Open(ctx, p, invalid); err == nil {
		other.Close()
		t.Fatal("invalid login")
	} else if strings.Contains(err.Error(), invalid) {
		t.Fatal("credential disclosure")
	}
}

func verifyVastbaseClientTLS(t *testing.T, ctx context.Context, p connections.Profile, dir, password string) {
	t.Helper()
	bad := p
	bad.SchemaAgentOptions.ClientCertFile, bad.SchemaAgentOptions.ClientKeyFile = "", ""
	rejectTLSLogin(t, ctx, bad, password, "missing client certificate")
	bad = p
	bad.SchemaAgentOptions.ClientCertFile = filepath.Join(dir, "untrusted.crt")
	rejectTLSLogin(t, ctx, bad, password, "untrusted client certificate")
	for _, file := range []string{"mismatch.key", "missing.key"} {
		bad = p
		bad.SchemaAgentOptions.ClientKeyFile = filepath.Join(dir, file)
		other, err := (Provider{}).Open(ctx, bad, password)
		if err == nil {
			other.Close()
		}
		if err != errVastbaseClientPair {
			t.Fatal("missing or mismatched key must fail before login")
		}
	}
}

// The TLS fixture accepts only hostssl, with a private CA and an IP SAN
// for 127.0.0.1. The plaintext control runs separately on its own fixture.
func verifyServerTLSFailures(t *testing.T, ctx context.Context, p connections.Profile, dir, password string) {
	t.Helper()
	for _, file := range []string{"other.pem", "missing.pem", ""} {
		bad := p
		bad.SchemaAgentOptions.CAFile = ""
		if file != "" {
			bad.SchemaAgentOptions.CAFile = filepath.Join(dir, file)
		}
		rejectTLSLogin(t, ctx, bad, password, "untrusted or unavailable CA "+file)
	}
	if p.TLSMode == "verify-full" {
		bad := p
		bad.Host = "localhost"
		rejectTLSLogin(t, ctx, bad, password, "wrong server name")
	}
	p.TLSMode, p.SchemaAgentOptions.CAFile = "disable", ""
	p.SchemaAgentOptions.ClientCertFile, p.SchemaAgentOptions.ClientKeyFile = "", ""
	rejectTLSLogin(t, ctx, p, password, "plaintext on TLS-only server")
}

func rejectTLSLogin(t *testing.T, ctx context.Context, p connections.Profile, password, reason string) {
	t.Helper()
	session, err := (Provider{}).Open(ctx, p, password)
	if err == nil {
		session.Close()
		t.Fatal("unexpected login", reason)
	}
	if errors.Is(err, connections.ErrInvalid) || strings.Contains(err.Error(), password) || ctx.Err() != nil {
		t.Fatal("invalid fixture, timeout or credential disclosure", reason)
	}
	t.Log("rejected", reason)
}
