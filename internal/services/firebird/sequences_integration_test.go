package firebird

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestFirebirdNativeExactSequenceSettingsAndReplay(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10701, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(10701)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, c.Database, sql)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	fixtures := []struct {
		name             string
		start, increment int64
	}{
		{" seq107", 100, -2}, {"seq107", 200, 3}, {"Seq107", 300, 5},
		{"seq.107", 9223372036854775805, -7}, {`seq"猫107`, -9223372036854775805, 7},
		{"seq'107", -17, -1}, {"seqzero107", 0, 1},
	}
	quotes := map[string]string{}
	comment := "  original 猫\n" + strings.Repeat("Unicode source ' ", 520) + "  "
	for _, fixture := range fixtures {
		quote, e := sqltext.Identifier(fixture.name, false)
		if e != nil {
			t.Fatal(e)
		}
		quotes[fixture.name] = quote
		execute(fmt.Sprintf("CREATE SEQUENCE %s START WITH %d INCREMENT BY %d", quote, fixture.start, fixture.increment))
	}
	execute("COMMENT ON SEQUENCE " + quotes[" seq107"] + " IS " + sqltext.Literal(comment))
	read := func() []contract.DBObject {
		t.Helper()
		objects, e := s.Browse(ctx, s.Namespace(""))
		if e != nil {
			t.Fatal(e)
		}
		return objects
	}
	sequences := func(objects []contract.DBObject) map[string]contract.DBObject {
		result := map[string]contract.DBObject{}
		for _, object := range objects {
			if object.Ref.Kind != "sequence" {
				continue
			}
			if _, exists := result[object.Name]; exists {
				t.Fatal("aliased sequence", object.Name)
			}
			result[object.Name] = object
		}
		return result
	}
	before := sequences(read())
	for i, fixture := range fixtures {
		object, exists := before[fixture.name]
		if !exists || object.Ref != s.Namespace("").Object("sequence", fixture.name) || object.Sequence == nil || object.Sequence.Start != fixture.start || object.Sequence.Increment != fixture.increment || object.Sequence.Unavailable != contract.SequenceMinimum|contract.SequenceMaximum|contract.SequenceCache|contract.SequenceCycle || object.Sequence.DefinitionFromServer {
			t.Fatal("native sequence identity/settings", fixture.name, object)
		}
		if fixture.name == " seq107" && object.Comment != comment {
			t.Fatal("native comment changed")
		}
		if e := os.WriteFile(filepath.Join(f.Directory, fmt.Sprintf("sequence107-%d.sql", i)), []byte(object.Definition), 0600); e != nil {
			t.Fatal(e)
		}
		for _, want := range []int64{fixture.start, fixture.start + fixture.increment} {
			result := execute("SELECT NEXT VALUE FOR " + quotes[fixture.name] + " FROM RDB$DATABASE")
			if len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != fmt.Sprint(want) {
				t.Fatal("native sequence values", fixture.name, result)
			}
		}
	}
	if !reflect.DeepEqual(before, sequences(read())) {
		t.Fatal("live generator state replaced immutable settings")
	}
	// DDL commits on a different attachment must not mix with the original
	// metadata transaction, even though generator values themselves are live.
	original := openNative(t, s.process, true)
	old, err := s.sequences(ctx, original, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER SEQUENCE " seq107" INCREMENT BY -11`)
	same, err := s.sequences(ctx, original, s.Namespace(""))
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("original sequence snapshot changed", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh := sequences(read())
	if fresh[" seq107"].Sequence.Increment != -11 || fresh["seq107"].Sequence.Increment != 3 {
		t.Fatal("fresh/aliased sequence settings")
	}
	execute(`ALTER SEQUENCE " seq107" INCREMENT BY -2`)
	foreign := s.Namespace("")
	foreign.ProfileID++
	if _, err = s.Browse(ctx, foreign); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign namespace", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for range 20 {
		if _, err = s.Browse(cancelled, s.Namespace("")); !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled metadata", err)
		}
	}
	if !reflect.DeepEqual(before, sequences(read())) {
		t.Fatal("metadata recovery changed original settings")
	}
	f.evidence(t, "sequence107.json", map[string]any{"sequences": before, "native_values_verified": true, "settings_independent_of_current_value": true, "original_snapshot_across_ddl": true, "exact_name_case_space_quote_dot": true, "cancelled_read_recovers": true})
}
