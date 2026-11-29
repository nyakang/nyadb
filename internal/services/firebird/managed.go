package firebird

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

var ErrManagedDriver = errors.New("Firebird managed driver must be installed and explicitly selected")

// ManagedProcess retains one immutable package and its captured process. There
// is no automatic reconnect or replay. All physical leases share its one pool.
type ManagedProcess struct {
	config             connections.FirebirdManagedConfig
	runtime            *driverstore.Runtime
	params             json.RawMessage
	metadataParams     json.RawMessage
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	closed             bool
	databaseIdentity   string
	sessions           map[*ManagedSession]bool
	workload, metadata chan struct{}
	opening            sync.WaitGroup
	once               sync.Once
	err                error
}

func StartManaged(ctx context.Context, store *driverstore.Store, config connections.FirebirdManagedConfig, password string, started func(int) error) (*ManagedProcess, error) {
	if ctx == nil || store == nil || !utf8.ValidString(password) || len(password) > 65536 || strings.ContainsRune(password, 0) {
		return nil, connections.ErrInvalid
	}
	c, err := connections.NormalizeFirebirdManagedConfig(config)
	if err != nil {
		return nil, err
	}
	request, cancel := context.WithTimeout(ctx, time.Duration(c.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	lease, err := store.Acquire(request, "firebird", c.DriverVersion, c.DriverSHA256)
	if err != nil {
		return nil, errors.Join(ErrManagedDriver, err)
	}
	m := lease.Manifest()
	// The package must use the reviewed binary-safe agent and original Jaybird.
	verified := map[string]string{"nyadb-agent-firebird.jar": managedAgentSHA256, "jaybird-6.0.7.jar": "c0186747e4d56c6083095b722a6da2ae513735c9e6f53c17e48a42f4c4a12158"}
	for _, f := range m.Files {
		if want, ok := verified[f.Path]; ok && want == f.SHA256 && slices.Contains(m.Classpath, f.Path) {
			delete(verified, f.Path)
		}
	}
	if len(verified) != 0 || m.Runtime != "java" || m.MainClass != "com.dbx.agent.firebird.FirebirdAgent" || m.JDBC != nil {
		_ = lease.Close()
		return nil, ErrManagedDriver
	}
	parameters := url.Values{"charSet": {c.Charset}, "sqlDialect": {strconv.Itoa(c.SQLDialect)}, "connectTimeout": {strconv.Itoa(c.ConnectTimeoutSeconds)}}
	if c.DataCharset != "" {
		parameters.Set("dataCharset", c.DataCharset)
	}
	if c.Role != "" {
		parameters.Set("roleName", c.Role)
	}
	connection := "jdbc:firebirdsql://" + net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) + "/" + c.Database + "?" + parameters.Encode()
	runtime, err := lease.StartJDBCObserved(request, "firebird", driverstore.JDBCSettings{MaxConnections: c.MaxConnections, MetadataReserve: c.MetadataReserve, WaitTimeout: time.Duration(c.PoolWaitMillis) * time.Millisecond}, agentbridge.Options{RetainOriginalResponses: true}, started)
	if err != nil {
		_ = lease.Close()
		return nil, err
	}
	p := &ManagedProcess{config: c, runtime: runtime, sessions: map[*ManagedSession]bool{}, workload: make(chan struct{}, c.MaxConnections-c.MetadataReserve), metadata: make(chan struct{}, c.MetadataReserve)}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.params, _ = json.Marshal(map[string]any{"connection_string": connection, "database": c.Database, "username": c.Username, "password": password})
	// Catalog statements require dialect 3 for quoted aliases and exact native
	// types. Keep workload sessions in the user's selected dialect. Both sets
	// of physical attachments share this process's global connection budget.
	parameters.Set("sqlDialect", "3")
	metadataConnection := "jdbc:firebirdsql://" + net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) + "/" + c.Database + "?" + parameters.Encode()
	p.metadataParams, _ = json.Marshal(map[string]any{"connection_string": metadataConnection, "database": c.Database, "username": c.Username, "password": password})
	if c.SQLDialect == 1 && c.Role != "" {
		// Role name interpretation also depends on the SQL dialect. Capture the
		// server's actual original role before creating any dialect3 metadata
		// attachment; never accidentally grant metadata a different role.
		if err = p.bindMetadataRole(request); err != nil {
			_ = p.Close()
			return nil, err
		}
	}
	if err = request.Err(); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *ManagedProcess) bindMetadataRole(ctx context.Context) (err error) {
	original, _, err := p.OpenSession(ctx, false)
	if err != nil {
		return err
	}
	defer func() {
		_, closeErr := original.Close()
		err = errors.Join(err, closeErr)
	}()
	r, err := original.Call(ctx, "execute_query", map[string]any{"sql": "SELECT CURRENT_ROLE FROM RDB$DATABASE", "maxRows": 1})
	if err != nil {
		return err
	}
	q, err := agentbridge.DecodeQuery(r, DecodeValue)
	if err != nil {
		return err
	}
	if q.SQL.Truncated || len(q.SQL.Sets) != 1 || len(q.SQL.Sets[0].Rows) != 1 || len(q.SQL.Sets[0].Rows[0]) != 1 {
		return contract.ErrUnsupported
	}
	role := q.SQL.Sets[0].Rows[0][0]
	if role.Kind != contract.Text || role.Truncated || role.Text == "" || len(role.Text) > 255 || strings.ContainsRune(role.Text, 0) {
		return contract.ErrUnsupported
	}
	var params map[string]any
	if json.Unmarshal(p.metadataParams, &params) != nil {
		return contract.ErrUnsupported
	}
	connection, ok := params["connection_string"].(string)
	if !ok {
		return contract.ErrUnsupported
	}
	base, query, ok := strings.Cut(connection, "?")
	if !ok {
		return contract.ErrUnsupported
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return contract.ErrUnsupported
	}
	values.Del("roleName")
	if role.Text != "NONE" {
		values.Set("roleName", `"`+strings.ReplaceAll(role.Text, `"`, `""`)+`"`)
	}
	params["connection_string"] = base + "?" + values.Encode()
	p.metadataParams, err = json.Marshal(params)
	return err
}

func (p *ManagedProcess) PID() int { return p.runtime.Client.PID() }
func (p *ManagedProcess) StartupReceipt() agentbridge.Receipt {
	return p.runtime.Client.HandshakeReceipt()
}
func (p *ManagedProcess) Alive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.closed && p.runtime.Client.Alive()
}

// A no-op PSQL block pins this original physical attachment through the agent's
// native EXECUTE affinity rule, without changing server defaults or user data.
const pinAttachment = "EXECUTE BLOCK AS BEGIN END"

func (p *ManagedProcess) OpenSession(ctx context.Context, metadata bool) (*ManagedSession, []agentbridge.Receipt, error) {
	return p.openSession(ctx, metadata, metadata)
}

func (p *ManagedProcess) openSession(ctx context.Context, metadata, readSnapshot bool) (*ManagedSession, []agentbridge.Receipt, error) {
	return p.openSnapshot(ctx, metadata, readSnapshot, false)
}

func (p *ManagedProcess) openSnapshot(ctx context.Context, metadata, readSnapshot, writeSnapshot bool) (*ManagedSession, []agentbridge.Receipt, error) {
	if ctx == nil {
		return nil, nil, connections.ErrInvalid
	}
	child, cancel := context.WithTimeout(ctx, time.Duration(p.config.ConnectTimeoutSeconds)*time.Second)
	stop := context.AfterFunc(p.ctx, cancel)
	defer func() { stop(); cancel() }()
	slots := p.workload
	if metadata {
		slots = p.metadata
	}
	wait, done := context.WithTimeout(child, time.Duration(p.config.PoolWaitMillis)*time.Millisecond)
	defer done()
	select {
	case <-wait.Done():
		return nil, nil, wait.Err()
	case slots <- struct{}{}:
	}
	retained := false
	defer func() {
		if !retained {
			<-slots
		}
	}()
	p.mu.Lock()
	if p.closed || !p.runtime.Client.Alive() {
		p.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	if err := child.Err(); err != nil {
		p.mu.Unlock()
		return nil, nil, err
	}
	p.opening.Add(1)
	raw := slices.Clone(p.params)
	if metadata {
		raw = slices.Clone(p.metadataParams)
	}
	p.mu.Unlock()
	defer p.opening.Done()
	var params map[string]any
	_ = json.Unmarshal(raw, &params)
	params["sessionRole"] = "workload"
	params["nyadbReadSnapshot"] = readSnapshot
	params["nyadbWriteSnapshot"] = writeSnapshot
	if metadata {
		params["sessionRole"] = "metadata"
	}
	original, opened, err := p.runtime.Client.OpenSession(child, params)
	receipts := []agentbridge.Receipt{opened.Clone()}
	if err != nil {
		return nil, receipts, managedFailure(err)
	}
	pinned, err := original.Call(child, "execute_query", map[string]any{"sql": pinAttachment, "maxRows": 1})
	receipts = append(receipts, pinned.Clone())
	if err == nil {
		_, err = agentbridge.DecodeQuery(pinned, DecodeValue)
	}
	if err == nil {
		identity, e := original.Call(child, "execute_query", map[string]any{"sql": "SELECT RDB$GET_CONTEXT('SYSTEM','DB_GUID'),RDB$GET_CONTEXT('SYSTEM','DB_FILE_ID') FROM RDB$DATABASE", "maxRows": 1})
		receipts = append(receipts, identity.Clone())
		var observed string
		if e == nil {
			observed, e = attachmentIdentity(identity)
		}
		err = e
		p.mu.Lock()
		changed := err == nil && p.databaseIdentity != "" && p.databaseIdentity != observed
		if err == nil && p.databaseIdentity == "" {
			p.databaseIdentity = observed
		}
		p.mu.Unlock()
		if changed {
			// A cloned file can retain its GUID and every relation version. Stop
			// the captured runtime before admitting any work on a replacement.
			err = errors.Join(contract.ErrSQLSessionLost, p.runtime.Client.Close())
		}
	}
	p.mu.Lock()
	if err != nil || p.closed || child.Err() != nil {
		p.mu.Unlock()
		_, closeErr := original.Close()
		if err == nil {
			err = child.Err()
			if err == nil {
				err = contract.ErrRevoked
			}
		}
		return nil, receipts, managedFailure(errors.Join(err, closeErr))
	}
	s := &ManagedSession{owner: p, original: original, slots: slots, readSnapshot: readSnapshot, writeSnapshot: writeSnapshot}
	p.sessions[s] = true
	retained = true
	p.mu.Unlock()
	return s, receipts, nil
}

// GUID and server file identity must agree on every original attachment. The
// process never automatically rebinds to a restored/replaced database path.
func attachmentIdentity(r agentbridge.Receipt) (string, error) {
	q, err := agentbridge.DecodeQuery(r, DecodeValue)
	if err != nil {
		return "", err
	}
	if q.SQL.Truncated || len(q.SQL.Sets) != 1 || len(q.SQL.Sets[0].Rows) != 1 || len(q.SQL.Sets[0].Rows[0]) != 2 {
		return "", contract.ErrUnsupported
	}
	var values []string
	for _, v := range q.SQL.Sets[0].Rows[0] {
		if v.Kind != contract.Text || len(v.Text) == 0 || len(v.Text) > 256 || strings.ContainsRune(v.Text, 0) {
			return "", contract.ErrUnsupported
		}
		values = append(values, v.Text)
	}
	return strings.Join(values, "\x00"), nil
}

func managedFailure(err error) error {
	if errors.Is(err, agentbridge.ErrLost) || errors.Is(err, agentbridge.ErrClosed) {
		return errors.Join(contract.ErrSQLSessionLost, err)
	}
	return err
}

func (p *ManagedProcess) Close() error {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.cancel()
		sessions := make([]*ManagedSession, 0, len(p.sessions))
		for s := range p.sessions {
			sessions = append(sessions, s)
		}
		p.mu.Unlock()
		for _, s := range sessions {
			_, err := s.Close()
			p.err = errors.Join(p.err, err)
		}
		p.opening.Wait()
		p.err = errors.Join(p.err, p.runtime.Close())
		p.mu.Lock()
		p.params = nil
		p.metadataParams = nil
		clear(p.sessions)
		p.mu.Unlock()
	})
	return p.err
}

// ManagedSession owns the original logical session and physical attachment.
// Close confirms logical detachment; process Close also waits for physical exit.
type ManagedSession struct {
	owner         *ManagedProcess
	original      *agentbridge.Session
	slots         chan struct{}
	once          sync.Once
	closeReceipt  agentbridge.Receipt
	readSnapshot  bool
	writeSnapshot bool
	err           error
}

func (s *ManagedSession) Alive() bool { return s.owner.Alive() && s.original.Alive() }
func (s *ManagedSession) Call(ctx context.Context, method string, params any) (agentbridge.Receipt, error) {
	if ctx == nil {
		return agentbridge.Receipt{}, connections.ErrInvalid
	}
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.owner.ctx, cancel)
	defer func() { stop(); cancel() }()
	r, err := s.original.Call(child, method, params)
	return r, managedFailure(err)
}
func (s *ManagedSession) Close() (agentbridge.Receipt, error) {
	s.once.Do(func() {
		s.closeReceipt, s.err = s.original.Close()
		s.owner.mu.Lock()
		delete(s.owner.sessions, s)
		s.owner.mu.Unlock()
		<-s.slots
	})
	return s.closeReceipt.Clone(), s.err
}
