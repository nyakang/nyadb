package objectworkspace

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"testing"

	mysqlsvc "github.com/nyakang/nyadb/internal/services/mysql"
)

func TestProgramDocumentKeepsQualifiedIdentityAndOwnsSnapshots(t *testing.T) {
	rows := int64(9)
	source := mysqlsvc.MySQLDBObject{Name: "cleanup", Kind: "存储过程", Definition: "DELETE FROM logs", Definer: "admin@localhost", RowsEstimate: &rows}
	d := newProgram(41, "app", source)
	source.Definition, rows = "changed cache", 99
	if d == nil || d.ProfileID() != 41 || d.Database() != "app" || d.Name() != "cleanup" || d.Kind() != "存储过程" || d.Data().Definition != "DELETE FROM logs" || *d.Data().RowsEstimate != 9 {
		t.Fatal("document lost its qualified identity or shared a mutable metadata snapshot")
	}
	snapshot := d.Data()
	snapshot.Definer = "other@localhost"
	*snapshot.RowsEstimate = 100
	if d.Data().Definer != "admin@localhost" || *d.Data().RowsEstimate != 9 {
		t.Fatal("host presentation mutated the document snapshot")
	}
	for _, data := range []mysqlsvc.MySQLDBObject{{Name: "other", Kind: "存储过程"}, {Name: "cleanup", Kind: "函数"}} {
		if d.Update(data) || d.Data().Definition != "DELETE FROM logs" {
			t.Fatal("another object replaced the original definition")
		}
	}
	source.Definition = "DELETE FROM archived_logs"
	if !d.Update(source) || d.Data().Definition != source.Definition {
		t.Fatal("same-object metadata refresh did not update the document")
	}
	d.Close()
	d.Close()
	if d.Update(source) || d.Data().Definition != "" || d.Data().Name != "" || d.ProfileID() != 41 || d.Database() != "app" || d.Name() != "cleanup" {
		t.Fatal("closed document retained metadata, changed identity or reopened")
	}
}

func TestProgramDocumentsAdmitOnlyQualifiedSupportedObjects(t *testing.T) {
	for _, kind := range []string{"函数", "存储过程", "事件", "序列", "包", "触发器", "类型"} {
		d := newProgram(41, "app", mysqlsvc.MySQLDBObject{Name: "same_name", Kind: kind})
		if d == nil || !Supports(kind) {
			t.Fatalf("supported object rejected: %s", kind)
		}
	}
	for _, kind := range []string{"", "表", "视图", "SQL", "PROCEDURE"} {
		if Supports(kind) || newProgram(41, "app", mysqlsvc.MySQLDBObject{Name: "same_name", Kind: kind}) != nil {
			t.Fatalf("non-program object admitted: %s", kind)
		}
	}
	for _, input := range []struct {
		profile        int64
		database, name string
	}{{0, "app", "cleanup"}, {-1, "app", "cleanup"}, {41, "", "cleanup"}, {41, "app", ""}} {
		if newProgram(input.profile, input.database, mysqlsvc.MySQLDBObject{Name: input.name, Kind: "存储过程"}) != nil {
			t.Fatal("incomplete identity admitted")
		}
	}
}

func TestQualifiedProgramRejectsForeignRefreshAndClonesSequenceSettings(t *testing.T) {
	ref := contract.ObjectRef{ProfileID: 91, Catalog: "nyadb_it", Schema: "app", Kind: "sequence", Name: "counter"}
	object := contract.DBObject{Ref: ref, Name: ref.Name, Kind: "序列", Definition: "CREATE SEQUENCE app.counter", Sequence: &contract.SequenceInfo{Start: 9223372036854775805, Increment: -2, Min: -9223372036854775807, Max: 9223372036854775807, Cache: 17}}
	s := New(Dependencies{})
	d := s.OpenProgram(1, 91, "app", object)
	if d == nil || d.Object() != ref {
		t.Fatal("document lost qualified identity")
	}
	object.Sequence.Start = 1
	data := d.ProgramData()
	data.Sequence.Start = 2
	if d.ProgramData().Sequence.Start != 9223372036854775805 {
		t.Fatal("shared mutable sequence settings")
	}
	for _, change := range []func(*contract.DBObject){
		func(o *contract.DBObject) { o.Ref.ProfileID++ },
		func(o *contract.DBObject) { o.Ref.Catalog = "other" },
		func(o *contract.DBObject) { o.Ref.Schema = "other" },
		func(o *contract.DBObject) { o.Ref.Kind = "function" },
		func(o *contract.DBObject) { o.Ref.Name = "other" },
		func(o *contract.DBObject) { o.Ref = contract.ObjectRef{} },
	} {
		foreign := object
		change(&foreign)
		if d.Update(foreign) || d.ProgramData().Sequence.Start != 9223372036854775805 {
			t.Fatal("foreign snapshot changed the original document")
		}
		if foreign.Ref != (contract.ObjectRef{}) && foreign.Ref.Catalog != "other" && newProgram(91, "app", foreign) != nil {
			t.Fatal("invalid qualified identity admitted", foreign.Ref)
		}
	}
	if !d.Update(object) || d.ProgramData().Sequence.Start != 1 {
		t.Fatal("same identity refresh rejected")
	}
	s.Close(d)
	if d.ProgramData().Sequence != nil || d.Object() != ref || d.Update(object) {
		t.Fatal("close retained mutable data or lost cleanup identity")
	}
}

func TestWideSequencePropertiesPreserveDecimalValues(t *testing.T) {
	seq := contract.SequenceInfo{DataType: "int16", WideStart: "9223372036854775817", WideIncrement: "-9223372036854775809", WideMin: "-10000000000000000000000", WideMax: "10000000000000000000000", Cache: 3, Cycle: true}
	obj := contract.DBObject{Kind: "序列", Name: "big", Sequence: &seq}
	d := newProgram(91, "app", obj)
	seq.WideMax = "1"
	fields := map[string]string{}
	for _, row := range programProperties(d.Data()) {
		fields[row.label] = row.value
	}
	if fields["序列起点"] != "9223372036854775817" || fields["序列步长"] != "-9223372036854775809" || fields["序列最小值"] != "-10000000000000000000000" || fields["序列最大值"] != "10000000000000000000000" || fields["序列缓存"] != "3" || fields["序列循环"] != "CYCLE" {
		t.Fatal("wide sequence properties", fields)
	}
}
