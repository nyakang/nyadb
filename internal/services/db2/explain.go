package db2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// Explain uses a disposable agent session. The JCC plan reader temporarily
// disables autocommit and rolls back its tagged EXPLAIN table writes.
func (s *Session) ExplainIsolated(ctx context.Context, schema, source string) (result contract.SQLResult, err error) {
	query, err := sqltext.DB2ExplainQuery(source)
	if err != nil {
		return result, err
	}
	if schema != "" && !sqltext.ValidName(schema) {
		return result, agentbridge.ErrRequest
	}
	s.editMu.Lock()
	params := s.editParams
	s.editMu.Unlock()
	if params == nil || !s.Alive() {
		return result, contract.ErrRevoked
	}
	open, cancel := context.WithTimeout(ctx, s.connectTimeout)
	session, _, err := s.runtime.Client.OpenSession(open, params)
	cancel()
	if err != nil {
		return result, err
	}
	defer func() {
		_, closeErr := session.Close()
		err = errors.Join(err, closeErr)
	}()
	start := time.Now()
	r, err := session.Call(ctx, "get_explain_info", map[string]any{"sql": query, "schema": schema, "database": s.catalog, "timeoutSecs": s.timeout, "mode": "explain"})
	if err != nil {
		var remote *agentbridge.RemoteError
		if errors.As(err, &remote) && remote.VendorCode != nil {
			switch *remote.VendorCode {
			case -219:
				return result, fmt.Errorf("ask a Db2 administrator to create or migrate the EXPLAIN tables for this user: %w", err)
			case -551, -552:
				return result, fmt.Errorf("check Db2 EXPLAIN privileges and INSERT/SELECT access to the EXPLAIN tables: %w", err)
			}
		}
		return result, err
	}
	var receipt struct {
		Plan   string
		Actual *bool `json:"has_actual_stats"`
	}
	if !r.ExecutorAcknowledged || len(r.Result) > 8<<20 || json.Unmarshal(r.Result, &receipt) != nil || receipt.Actual == nil || *receipt.Actual || !json.Valid([]byte(receipt.Plan)) {
		return result, agentbridge.ErrProtocol
	}
	result.Duration = time.Since(start)
	result.NativeJSON = string(r.Result)
	result.Sets = []contract.ResultSet{{Columns: []contract.Column{{Name: "EXPLAIN PLAN", DatabaseType: "JSON"}}, Rows: [][]contract.Cell{{{Kind: contract.Text, Text: receipt.Plan}}}}}
	result.Steps = []contract.StatementOutcome{{SQL: "EXPLAIN PLAN FOR " + query, State: "completed"}}
	result.SetLegacyView()
	return result, nil
}
