package sqlworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
)

type dynamo180Fixture struct{ Endpoint, AccessKeyID, Secret, Token, Table, Evidence string }

func dynamo180FixtureFor(t *testing.T) dynamo180Fixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_WORKSPACE_IT") != "1" {
		t.Skip("owned DynamoDB workspace fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_DYNAMODB_NATIVE_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f dynamo180Fixture
	if json.Unmarshal(raw, &f) != nil || f.Endpoint == "" || f.Table == "" || f.Evidence == "" {
		t.Fatal("invalid owned native fixture")
	}
	return f
}
func (f dynamo180Fixture) config() connections.DynamoDBConfig {
	return connections.DynamoDBConfig{Endpoint: f.Endpoint, Region: "us-east-1", AccessKeyID: f.AccessKeyID, ConnectTimeoutSeconds: 5, RequestTimeoutSeconds: 20}
}
func saveDynamo180(t *testing.T, f dynamo180Fixture, name string, v any) {
	t.Helper()
	raw, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, name+".json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func waitDynamo180(t *testing.T, s *State, done func() bool) {
	t.Helper()
	until := time.Now().Add(40 * time.Second)
	for !done() && time.Now().Before(until) {
		s.Consume()
		time.Sleep(time.Millisecond)
	}
	s.Consume()
	if !done() {
		t.Fatal("original workspace did not settle")
	}
}
func readDynamo180(t *testing.T, f dynamo180Fixture, pk, sk string) dynamodb.Receipt {
	t.Helper()
	c, e := dynamodb.Open(t.Context(), f.config(), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	raw, _ := json.Marshal(map[string]any{"TableName": f.Table, "Key": map[string]any{"pk": map[string]string{"S": pk}, "sk": map[string]string{"N": sk}}, "ConsistentRead": true})
	r, e := c.Do(t.Context(), dynamodb.Request{Operation: "GetItem", Body: raw})
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func proxyDynamo180(t *testing.T, f dynamo180Fixture, hook func(http.ResponseWriter, *http.Request, []byte, int, []byte) bool) *httptest.Server {
	t.Helper()
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			return
		}
		req, e := http.NewRequestWithContext(context.Background(), "POST", f.Endpoint+"/", bytes.NewReader(raw))
		if e != nil {
			t.Error(e)
			return
		}
		req.Header = r.Header.Clone()
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Error(e)
			return
		}
		defer res.Body.Close()
		body, e := io.ReadAll(res.Body)
		if e != nil {
			t.Error(e)
			return
		}
		if hook != nil && hook(w, r, raw, res.StatusCode, body) {
			return
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write(body)
	}))
	return p
}

type dynamo180Receipt struct {
	Namespace contract.NamespaceRef
	Document  uint64
	Language  string
	Current   dynamodb.ExecutionResult
	Unknown   *dynamodb.Receipt
}

func receiptDynamo180(t *testing.T, out *contract.SQLResult) dynamo180Receipt {
	t.Helper()
	var r dynamo180Receipt
	if out == nil || json.Unmarshal([]byte(out.NativeJSON), &r) != nil {
		t.Fatal("missing original native receipt")
	}
	return r
}
