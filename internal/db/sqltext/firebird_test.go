package sqltext

import "testing"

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
