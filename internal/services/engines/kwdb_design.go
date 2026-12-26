package engines

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/schemaddl"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// KWDB's PostgreSQL wire endpoint exposes SHOW COLUMNS/SHOW CREATE as the
// stable native structure API. Its pg_catalog is PostgreSQL 9.5-shaped, so the
// complete PostgreSQL catalog designer cannot be reused safely.
func (s *Session) checkKWDBDesign(t contract.SchemaDesignTarget) error {
	if s.kind != connections.KWDB || t.Generation == 0 || t.Generation != s.generation || t.Object.Kind != "table" {
		return schemaddl.ErrUnsupported
	}
	if err := s.check(t.Object); err != nil {
		return err
	}
	return schemaddl.Identifier(t.Object.Name)
}

type kwdbColumn struct {
	name, typ, nullable, defaultSQL, generated string
}

func kwdbSnapshotRevision(ddl string, table schemaddl.Table) string {
	return schemaddl.Signature(struct {
		DDL   string
		Table schemaddl.Table
	}{ddl, table})
}

func (s *Session) kwdbDesignSnapshot(ctx context.Context, target contract.SchemaDesignTarget) (contract.SchemaDesignSnapshot, error) {
	if err := s.checkKWDBDesign(target); err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	ctx, done := s.requestContext(ctx)
	defer done()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	defer c.Close()
	return s.kwdbSnapshotOn(ctx, c, target)
}

func (s *Session) kwdbSnapshotOn(ctx context.Context, q queryer, target contract.SchemaDesignTarget) (contract.SchemaDesignSnapshot, error) {
	var exists bool
	if err := queryOne(ctx, q, `SELECT EXISTS(SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname=$2 AND c.relkind IN ('r','p'))`, []any{target.Object.Schema, target.Object.Name}, &exists); err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	snapshot := contract.SchemaDesignSnapshot{Target: target, Schema: schemaddl.Snapshot{Engine: "kwdb", Exists: exists, Table: schemaddl.Table{Name: target.Object.Name}}}
	if !exists {
		snapshot.Schema.Revision = schemaddl.Signature(struct{ Name, Schema string }{target.Object.Name, target.Object.Schema})
		return snapshot, nil
	}
	var shownName, ddl string
	rows, err := q.QueryContext(ctx, "SHOW CREATE "+qualified(target.Object))
	if err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	if !rows.Next() {
		err = errors.Join(sql.ErrNoRows, rows.Err())
		rows.Close()
		return contract.SchemaDesignSnapshot{}, err
	}
	if err = rows.Scan(&shownName, &ddl); err != nil {
		rows.Close()
		return contract.SchemaDesignSnapshot{}, err
	}
	rows.Close()
	if ddl == "" || len(ddl) > 1<<20 {
		return contract.SchemaDesignSnapshot{}, errors.New("KWDB table definition exceeds 1 MiB")
	}
	columns, err := q.QueryContext(ctx, "SELECT column_name,data_type,is_nullable,column_default,generation_expression FROM [SHOW COLUMNS FROM "+qualified(target.Object)+"] WHERE NOT is_hidden")
	if err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	var fields []kwdbColumn
	for columns.Next() {
		var f kwdbColumn
		var def, generated sql.NullString
		if err = columns.Scan(&f.name, &f.typ, &f.nullable, &def, &generated); err != nil {
			columns.Close()
			return contract.SchemaDesignSnapshot{}, err
		}
		if def.Valid {
			f.defaultSQL = def.String
		}
		if generated.Valid {
			f.generated = generated.String
		}
		fields = append(fields, f)
		if len(fields) > 10000 {
			columns.Close()
			return contract.SchemaDesignSnapshot{}, errors.New("KWDB column metadata limit exceeded")
		}
	}
	err = columns.Err()
	columns.Close()
	if err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	for _, f := range fields {
		if err := schemaddl.Identifier(f.name); err != nil {
			return contract.SchemaDesignSnapshot{}, err
		}
		sqlText := f.typ
		if f.generated != "" {
			sqlText += " AS (" + f.generated + ") STORED"
		} else if f.defaultSQL != "" {
			sqlText += " DEFAULT " + f.defaultSQL
		}
		if strings.EqualFold(f.nullable, "NO") {
			sqlText += " NOT NULL"
		}
		snapshot.Schema.Table.Clauses = append(snapshot.Schema.Table.Clauses, schemaddl.Clause{ID: "column:" + f.name, Kind: "column", Name: f.name, SQL: sqlText})
	}
	indexes, err := q.QueryContext(ctx, "SELECT index_name,non_unique,seq_in_index,column_name FROM [SHOW INDEXES FROM "+qualified(target.Object)+"] WHERE NOT storing AND NOT implicit ORDER BY index_name,seq_in_index")
	if err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	var primary []string
	for indexes.Next() {
		var name, column string
		var nonUnique bool
		var position int64
		if err = indexes.Scan(&name, &nonUnique, &position, &column); err != nil {
			indexes.Close()
			return contract.SchemaDesignSnapshot{}, err
		}
		if strings.EqualFold(name, "primary") && !nonUnique {
			primary = append(primary, column)
		}
	}
	err = indexes.Err()
	indexes.Close()
	if err != nil {
		return contract.SchemaDesignSnapshot{}, err
	}
	if len(primary) > 0 {
		parts := make([]string, len(primary))
		for i, name := range primary {
			parts[i] = schemaddl.Quote(name)
		}
		snapshot.Schema.Table.Clauses = append(snapshot.Schema.Table.Clauses, schemaddl.Clause{ID: "constraint:primary", Kind: "constraint", Name: "primary", SQL: "CONSTRAINT \"primary\" PRIMARY KEY (" + strings.Join(parts, ", ") + ")"})
	}
	snapshot.Schema.DDL = ddl
	snapshot.Schema.Revision = kwdbSnapshotRevision(ddl, snapshot.Schema.Table)
	_ = shownName
	return snapshot, nil
}

func kwdbColumnSQL(name, definition string) error {
	if err := schemaddl.Identifier(name); err != nil {
		return err
	}
	definition = strings.TrimSpace(definition)
	if definition == "" || strings.ContainsAny(definition, ";\x00\r\n") || strings.Contains(strings.ToUpper(definition), "REFERENCES ") || strings.Contains(strings.ToUpper(definition), "CREATE ") {
		return schemaddl.ErrUnsupported
	}
	return nil
}

func (s *Session) kwdbDesignPlan(r contract.SchemaDesignRequest) (schemaddl.Plan, error) {
	if err := s.checkKWDBDesign(r.Original.Target); err != nil {
		return schemaddl.Plan{}, err
	}
	if r.Original.Schema.Engine != "kwdb" || r.Original.Schema.Table.Name != r.Original.Target.Object.Name {
		return schemaddl.Plan{}, schemaddl.ErrConflict
	}
	desired := r.Desired.Clone()
	if err := schemaddl.Identifier(desired.Name); err != nil {
		return schemaddl.Plan{}, err
	}
	original := r.Original.Schema.Table
	originalColumns := map[string]schemaddl.Clause{}
	for _, c := range original.Clauses {
		originalColumns[c.Name] = c
	}
	plan := schemaddl.Plan{Mode: "noop"}
	if !r.Original.Schema.Exists {
		if desired.Name != r.Original.Target.Object.Name {
			return schemaddl.Plan{}, schemaddl.ErrUnsupported
		}
		if len(desired.Clauses) == 0 {
			return schemaddl.Plan{}, schemaddl.ErrUnsupported
		}
		parts := make([]string, 0, len(desired.Clauses))
		for _, c := range desired.Clauses {
			if c.Kind != "column" {
				if c.Kind != "constraint" || !strings.Contains(strings.ToUpper(c.SQL), "PRIMARY KEY") {
					return schemaddl.Plan{}, schemaddl.ErrUnsupported
				}
				parts = append(parts, c.SQL)
				continue
			}
			if err := kwdbColumnSQL(c.Name, c.SQL); err != nil {
				return schemaddl.Plan{}, err
			}
			parts = append(parts, schemaddl.Quote(c.Name)+" "+c.SQL)
		}
		plan.Mode = "create"
		plan.SQL = []string{"CREATE TABLE " + qualified(r.Original.Target.Object) + " (" + strings.Join(parts, ", ") + ")"}
		return plan, nil
	}
	newColumns := 0
	for _, c := range desired.Clauses {
		before, found := originalColumns[c.Name]
		if found {
			if before.Kind != c.Kind || before.SQL != c.SQL || before.ID != c.ID {
				return schemaddl.Plan{}, schemaddl.ErrUnsupported
			}
			continue
		}
		if c.Kind != "column" || !strings.HasPrefix(c.ID, "new:") {
			return schemaddl.Plan{}, schemaddl.ErrUnsupported
		}
		newColumns++
		if newColumns > 1 || strings.Contains(strings.ToUpper(c.SQL), " NOT NULL") {
			return schemaddl.Plan{}, schemaddl.ErrUnsupported
		}
		if err := kwdbColumnSQL(c.Name, c.SQL); err != nil {
			return schemaddl.Plan{}, err
		}
		plan.SQL = append(plan.SQL, "ALTER TABLE "+qualified(r.Original.Target.Object)+" ADD COLUMN "+schemaddl.Quote(c.Name)+" "+c.SQL)
		plan.Mode = "add_column"
	}
	if desired.Name != original.Name {
		destination := r.Original.Target.Object
		destination.Name = desired.Name
		plan.SQL = append(plan.SQL, "ALTER TABLE "+qualified(r.Original.Target.Object)+" RENAME TO "+qualified(destination))
		if plan.Mode == "noop" {
			plan.Mode = "rename_table"
		}
	}
	return plan, nil
}

func (s *Session) kwdbDesignApply(ctx context.Context, request contract.SchemaDesignRequest) (out contract.SchemaDesignOutcome) {
	out.State = "not_executed"
	r := request.Clone()
	plan, err := s.kwdbDesignPlan(r)
	if err != nil {
		out.Error = err
		return
	}
	ctx, done := s.requestContext(ctx)
	defer done()
	c, err := s.db.Conn(ctx)
	if err != nil {
		out.Error = err
		return
	}
	defer c.Close()
	if _, err = c.ExecContext(ctx, "BEGIN PRIORITY HIGH"); err != nil {
		out.Error = err
		return
	}
	settled, committing := false, false
	defer func() {
		if settled {
			return
		}
		rollbackErr := rollbackDesign(c)
		if committing || rollbackErr != nil {
			out.State, out.Error = "uncertain", errors.Join(out.Error, ErrUncertain, rollbackErr)
		} else {
			out.State = "rolled_back"
		}
	}()
	actual, err := s.kwdbSnapshotOn(ctx, c, r.Original.Target)
	if err != nil {
		out.Error = err
		return
	}
	if actual.Schema.Revision != r.Original.Schema.Revision || actual.Schema.Exists != r.Original.Schema.Exists {
		out.Error = schemaddl.ErrConflict
		return
	}
	for _, statement := range plan.SQL {
		if _, err = c.ExecContext(ctx, statement); err != nil {
			out.Error = err
			return
		}
	}
	resultTarget := r.Original.Target
	resultTarget.Object.Name = r.Desired.Name
	committing = true
	if _, err = c.ExecContext(ctx, "COMMIT"); err != nil {
		out.Error = err
		return
	}
	settled = true
	// KWDB publishes schema changes after commit.  A SHOW CREATE executed on
	// the transaction's connection can still return the pre-DDL descriptor, so
	// verify through a fresh connection before replacing the host draft.
	verified, verifyErr := s.kwdbDesignSnapshot(ctx, resultTarget)
	if verifyErr != nil {
		out.State, out.Error = "uncertain", errors.Join(ErrUncertain, verifyErr)
		return
	}
	out.State, out.Verified, out.Actual = "committed", true, &verified
	return
}

func (s *Session) kwdbDesignDrop(ctx context.Context, original contract.SchemaDesignSnapshot) (out contract.SchemaDesignOutcome) {
	out.State = "not_executed"
	if err := s.checkKWDBDesign(original.Target); err != nil {
		out.Error = err
		return
	}
	ctx, done := s.requestContext(ctx)
	defer done()
	c, err := s.db.Conn(ctx)
	if err != nil {
		out.Error = err
		return
	}
	defer c.Close()
	if _, err = c.ExecContext(ctx, "BEGIN PRIORITY HIGH"); err != nil {
		out.Error = err
		return
	}
	actual, err := s.kwdbSnapshotOn(ctx, c, original.Target)
	if err != nil {
		_ = rollbackDesign(c)
		out.Error = err
		return
	}
	if actual.Schema.Revision != original.Schema.Revision {
		_ = rollbackDesign(c)
		out.Error = schemaddl.ErrConflict
		return
	}
	if _, err = c.ExecContext(ctx, "DROP TABLE "+qualified(original.Target.Object)); err != nil {
		_ = rollbackDesign(c)
		out.Error = err
		return
	}
	if _, err = c.ExecContext(ctx, "COMMIT"); err != nil {
		out.State, out.Error = "uncertain", errors.Join(ErrUncertain, err)
		return
	}
	verified := original.Clone()
	verified.Schema.Exists = false
	verified.Schema.Revision = schemaddl.Signature(struct{ Name, Schema string }{original.Target.Object.Name, original.Target.Object.Schema})
	out.State, out.Verified, out.Actual = "committed", true, &verified
	return
}
