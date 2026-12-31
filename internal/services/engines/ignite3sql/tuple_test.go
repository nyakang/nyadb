package ignite3sql

import (
	"bytes"
	"context"
	"database/sql/driver"
	"math"
	"os"
	"testing"

	wire "github.com/yo000/ignite3-go-client/binary/v1"
)

func TestTupleSignedWidthsAndEmptyValues(t *testing.T) {
	cols := []wire.ColumnMetadata{}
	for _, typ := range []string{"INT", "BIGINT", "VARCHAR", "VARCHAR", "VARBINARY"} {
		cols = append(cols, wire.ColumnMetadata{Type: &wire.ColumnType{SQLTypeName: typ}})
	}
	dest := make([]driver.Value, len(cols))
	b := []byte{0, 1, 3, 3, 4, 7, 255, 127, 255, 128, 128, 128, 0}
	if err := decodeRow(b, cols, dest); err != nil {
		t.Fatal(err)
	}
	if dest[0] != int64(-1) || dest[1] != int64(-129) || dest[2] != nil || dest[3] != "" || !bytes.Equal(dest[4].([]byte), []byte{128, 0}) {
		t.Fatal(dest)
	}
	for i := 0; i < len(b); i++ {
		if decodeRow(b[:i], cols, dest) == nil {
			t.Fatal("truncated tuple accepted", i)
		}
	}
	for _, bad := range [][]byte{{3}, {0, 1, 3, 2, 4, 7, 255, 127, 255, 128, 128, 128, 0}, {0, 1, 3, 3, 4, 20}} {
		if decodeRow(bad, cols, dest) == nil {
			t.Fatal("invalid offset table")
		}
	}
}

func TestIgniteV3RealParameterExtremesAndEarlyCursorClose(t *testing.T) {
	if os.Getenv("NYADB_IGNITE3_IT") != "1" {
		t.Skip("requires isolated Ignite 3")
	}
	d, err := Open("127.0.0.1", 10800, "", "", "disable")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c, err := d.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rows, err := c.QueryContext(context.Background(), "SELECT X FROM TABLE(SYSTEM_RANGE(1,550))")
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatal("first page", rows.Err())
	}
	if err := rows.Close(); err != nil {
		t.Fatal("close cursor", err)
	}
	for _, n := range []int64{math.MinInt64, -65535, -129, -128, 127, 128, 255, math.MaxInt64} {
		var got int64
		var text string
		var bin []byte
		err := c.QueryRowContext(context.Background(), "SELECT CAST(? AS BIGINT),CAST(? AS VARCHAR),CAST(? AS VARBINARY)", n, "", []byte{128, 0, 255}).Scan(&got, &text, &bin)
		if err != nil || n != got || text != "" || !bytes.Equal(bin, []byte{128, 0, 255}) {
			t.Fatal(n, got, text, bin, err)
		}
	}
}
