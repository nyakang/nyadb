package influxdb

import (
	"errors"
	"testing"
)

func TestInfluxQLPreservesStatementOutcomesAndScalarSpellings(t *testing.T) {
	result, err := decodeInfluxQL([]byte(`{"results":[{"statement_id":0,"series":[{"name":"x","columns":["time","v","v"],"values":[["2023-11-14T22:13:20.123456789Z",18446744073709551615,null]],"tags":{"site":"a"}}]},{"statement_id":1,"error":"original failure"}]}`))
	var failed *QueryError
	if !errors.As(err, &failed) || failed.Failures != 1 || string(result.Statements[0].Series[0].Values[0][1]) != "18446744073709551615" {
		t.Fatal("outcomes lost", err)
	}
	for _, source := range []string{`{}`, `{"results":null}`, `{"results":[],"results":[]}`, `{"results":[{"series":[{"name":"x","columns":["a"],"values":[[1,2]]}]}]}`, `{"results":[{"series":[{"name":"x","columns":["a"],"values":[[{}]]}]}]}`, `{"results":[{"series":[{"name":"x","columns":["a"],"partial":true}]}]}`, `{"results":[{"statement_id":0},{"statement_id":0}]}`} {
		if _, err := decodeInfluxQL([]byte(source)); err == nil {
			t.Fatal("invalid outcome accepted")
		}
	}
}

func TestFluxPreservesTableBoundariesDefaultsAndLateErrors(t *testing.T) {
	source := "#datatype,string,long,long,string\n#group,false,false,false,false\n#default,original,,,\n,result,table,value,note\n,,0,9007199254740993,\n,,1,9223372036854775807,猫\n\n,error,reference\n,late native error,ref1\n"
	result, err := decodeFlux([]byte(source))
	var failed *QueryError
	if !errors.As(err, &failed) || len(result.Tables) != 2 || len(result.Failures) != 1 || !result.Tables[0].Rows[0][3].Null || result.Tables[0].Rows[0][0].Value != "original" || result.Tables[1].Rows[0][2].Value != "9223372036854775807" {
		t.Fatal("Flux loss", err, result)
	}
	for _, source := range []string{",result,table,value\n,,0,1\n", "#datatype,string,long\n#group,false,false\n#default,,\n,result,table\n,,invalid\n", "#datatype,string,long\n#group,false,false\n#default,,\n,result,table\n,,0,extra\n", "#datatype,string,long\n", ",error,reference\n,,\n"} {
		if _, err := decodeFlux([]byte(source)); err == nil {
			t.Fatal("invalid Flux accepted")
		}
	}
}
