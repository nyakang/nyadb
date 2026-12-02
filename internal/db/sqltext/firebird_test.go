package sqltext

import (
	"strings"
	"testing"
)

func TestFirebirdStatementsKeepDeclarationsNestedBlocksCasesAndTerminator(t *testing.T) {
	source := `SET TERM ^ ;
CREATE PROCEDURE "P" RETURNS (N INTEGER) AS
DECLARE VARIABLE S VARCHAR(100);
BEGIN
  S = q'[; ^ it''s]';
  BEGIN N = CASE WHEN S IS NOT NULL THEN 7 ELSE 0 END; END
  SUSPEND;
END^
SET TERM ; ^
SELECT * FROM "P";
EXECUTE BLOCK AS BEGIN BEGIN POST_EVENT 'x;'; END END;
`
	parts, err := SplitFirebird(source)
	if err != nil || len(parts) != 3 {
		t.Fatal(parts, err)
	}
	for _, source := range []string{`CREATE PROCEDURE P AS BEGIN X=1;`, `SELECT 'broken`, `EXECUTE BLOCK AS BEGIN END END;`} {
		if p, e := SplitFirebird(source); e == nil {
			t.Fatal("incomplete block admitted", p)
		}
	}
	parts, err = SplitFirebird(`CREATE PACKAGE BODY P AS BEGIN FUNCTION F RETURNS INTEGER AS BEGIN RETURN 7; END END; SELECT 1 FROM RDB$DATABASE;`)
	if err != nil || len(parts) != 2 {
		t.Fatal(parts, err)
	}
}

func TestFirebirdTriggerOptionsDoNotRequireOrConsumeAnotherBody(t *testing.T) {
	for _, source := range []string{
		`ALTER TRIGGER "T" ACTIVE POSITION 4; SELECT 1 FROM RDB$DATABASE;`,
		`ALTER TRIGGER "T" INACTIVE; ALTER TRIGGER "T" ACTIVE;`,
		`ALTER TRIGGER "T" SQL SECURITY INVOKER; SELECT 2 FROM RDB$DATABASE;`,
		`SET TERM ^ ; ALTER TRIGGER "T" INACTIVE^ SET TERM ; ^ SELECT 3 FROM RDB$DATABASE;`,
		`ALTER TRIGGER "T" ACTIVE AS DECLARE VARIABLE X INTEGER; BEGIN X=1; END; SELECT 4 FROM RDB$DATABASE;`,
	} {
		parts, err := SplitFirebird(source)
		if err != nil || len(parts) != 2 {
			t.Fatal("trigger alteration consumed subsequent statement", parts, err)
		}
	}
	for _, source := range []string{
		`ALTER TRIGGER "T" ACTIVE AS DECLARE VARIABLE X INTEGER;`,
		`ALTER TRIGGER "T" AS BEGIN X=1;`,
		`CREATE TRIGGER "T" FOR "R" ACTIVE BEFORE INSERT;`,
		`CREATE OR ALTER TRIGGER "T" ACTIVE;`,
	} {
		if parts, err := SplitFirebird(source); err == nil {
			t.Fatal("incomplete replacement admitted", parts)
		}
	}
}

func TestFirebirdCaretPreservesNestedPSQLAndIgnoresClientTerminators(t *testing.T) {
	block := "EXECUTE BLOCK RETURNS(N INTEGER) AS BEGIN BEGIN N=42; END SUSPEND; END"
	source := "SET TERM ^ ;\n" + block + "^ SET TERM ; ^ SELECT 9 FROM RDB$DATABASE;"
	if got := FirebirdStatementAt(source, strings.Index(source, "N=42")); got != block {
		t.Fatal("caret split original PSQL", got)
	}
	if got := FirebirdStatementAt(source, strings.Index(source, "SELECT 9")+3); got != "SELECT 9 FROM RDB$DATABASE" {
		t.Fatal("caret included client directive", got)
	}
}
