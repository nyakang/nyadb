package firebird

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeLegacyNumericDeclarationsRemainUnavailable(t *testing.T) {
	f, store, config := fixture(t)
	config.Database = os.Getenv("NYADB_FIREBIRD_DIALECT1_DATABASE")
	if config.Database == "" {
		t.Fatal("owned dialect1 database missing")
	}
	config.SQLDialect = 1
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 11801, config, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) contract.SQLResult {
		t.Helper()
		v, e := q.Execute(ctx, config.Database, sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return v
	}
	if execute("SELECT MON$SQL_DIALECT FROM MON$DATABASE").Sets[0].Rows[0][0].Text != "1" {
		t.Fatal("fixture is not a native dialect1 file")
	}
	for _, sql := range []string{
		`CREATE TABLE LEGACY118(ID INTEGER, N NUMERIC(15,2), D DECIMAL(18,5), STAMP DATE, CHECK(N>=0))`,
		`INSERT INTO LEGACY118 VALUES(1,123456789012.123456789,123456789012.123456789,'2026-11-29 12:34:56.7891')`,
		`COMMENT ON TABLE LEGACY118 IS 'original legacy numeric 猫'`,
		`CREATE DOMAIN LEGACY_DOMAIN118 AS NUMERIC(15,2) DEFAULT 1.25 CHECK(VALUE>=0)`,
		`CREATE TABLE LEGACY_DOMAIN_TABLE118(N LEGACY_DOMAIN118)`,
		`CREATE FUNCTION LEGACY_FUNCTION118(N NUMERIC(15,2)) RETURNS DECIMAL(18,5) AS BEGIN RETURN N;END`,
		`CREATE PROCEDURE LEGACY_PROCEDURE118(N DECIMAL(18,5)) RETURNS (V NUMERIC(15,2)) AS BEGIN V=N;SUSPEND;END`,
		`CREATE TABLE PLAIN118(F FLOAT,D DOUBLE PRECISION)`,
		`INSERT INTO PLAIN118 VALUES(1.25,123456789012.123456789)`,
		`CREATE DOMAIN PLAIN_DOMAIN118 AS DOUBLE PRECISION`,
		`CREATE TABLE PLAIN_DOMAIN_TABLE118(D PLAIN_DOMAIN118)`,
		`CREATE FUNCTION PLAIN_FUNCTION118(N DOUBLE PRECISION) RETURNS DOUBLE PRECISION AS BEGIN RETURN N;END`,
	} {
		execute(sql)
	}
	var structures []*contract.TableStructure
	for _, name := range []string{"LEGACY118", "LEGACY_DOMAIN_TABLE118", "PLAIN118", "PLAIN_DOMAIN_TABLE118"} {
		structure, e := s.TableMetadata(ctx, s.Namespace("").Object("table", name))
		if e != nil {
			t.Fatal("native legacy metadata", e)
		}
		structures = append(structures, structure)
		for _, definition := range structure.Definitions {
			if name == "LEGACY118" && definition.Kind == "TABLE DDL" || name == "LEGACY_DOMAIN_TABLE118" && definition.Kind == "DOMAIN DDL" {
				t.Fatal("lossy scaled floating declaration exposed", definition)
			}
			if name == "PLAIN118" && definition.Kind == "TABLE DDL" {
				if !strings.Contains(definition.SQL, "FLOAT") || !strings.Contains(definition.SQL, "DOUBLE PRECISION") {
					t.Fatal("plain floating declaration lost")
				}
				if err = os.WriteFile(filepath.Join(f.Directory, "plain118.sql"), []byte(definition.SQL), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if structures[0].Comment != "original legacy numeric 猫" || len(structures[0].Columns) != 4 || structures[0].Columns[3].DataType != "TIMESTAMP" {
		t.Fatal("remaining metadata lost")
	}
	objects, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, object := range objects {
		if object.Name != `"LEGACY_FUNCTION118"` && object.Name != `"LEGACY_PROCEDURE118"` && object.Name != `"PLAIN_FUNCTION118"` {
			continue
		}
		found[object.Name] = true
		if object.ProgramSource == nil || object.ProgramSource.Body == nil || !strings.Contains(*object.ProgramSource.Body, "BEGIN") {
			t.Fatal("original program body lost")
		}
		if object.Name == `"PLAIN_FUNCTION118"` {
			if object.ProgramSource.ReconstructedDDL == nil || !strings.Contains(*object.ProgramSource.ReconstructedDDL, "DOUBLE PRECISION") {
				t.Fatal("plain floating function unavailable")
			}
		} else if object.ProgramSource.ReconstructedDDL != nil {
			t.Fatal("lossy scaled floating program declaration exposed")
		}
	}
	if len(found) != 3 {
		t.Fatal("native routines missing")
	}
	values := execute("SELECT N,D,CAST(N AS DOUBLE PRECISION),STAMP FROM LEGACY118")
	if values.Sets[0].Rows[0][0].Text != "123456789012.12" || values.Sets[0].Rows[0][1].Text != "123456789012.12346" {
		t.Fatal("original JDBC scaled values changed")
	}
	f.evidence(t, "legacy-numeric118.json", map[string]any{"native_database_dialect": 1, "scaled_table_domain_routine_ddl_unavailable": true, "original_metadata_and_bodies_retained": true, "plain_floating_ddl_retained": true, "structures": structures, "objects": objects, "original_values": values})
}
