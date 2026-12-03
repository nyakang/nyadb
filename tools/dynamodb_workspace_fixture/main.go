// Command dynamodb_workspace_fixture hosts the real internal request workspace.
// It requires an owned disposable fixture; it does not publish a provider.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/ui/sqlworkspace"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	root := os.Getenv("NYADB_DYNAMODB_DESKTOP")
	if root == "" {
		return fmt.Errorf("owned desktop fixture required")
	}
	if _, err := os.Stat(filepath.Join(root, ".owned")); err != nil {
		return err
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_DYNAMODB_NATIVE_FIXTURE"))
	if err != nil {
		return err
	}
	var f struct{ Endpoint, AccessKeyID, Secret, Token, Table string }
	if json.Unmarshal(raw, &f) != nil || !strings.HasPrefix(f.Endpoint, "http://127.0.0.1:") || f.Table == "" {
		return fmt.Errorf("invalid disposable fixture")
	}
	locale := os.Getenv("NYADB_DYNAMODB_DESKTOP_LOCALE")
	if locale != "en" && locale != "zh-Hans" {
		return fmt.Errorf("invalid locale")
	}
	pk := "desktop180_" + locale
	var writes atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, e := io.ReadAll(r.Body)
		if e != nil {
			return
		}
		req, e := http.NewRequestWithContext(r.Context(), "POST", f.Endpoint+"/", bytes.NewReader(body))
		if e != nil {
			return
		}
		req.Header = r.Header.Clone()
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			http.Error(w, "owned gateway failed", 502)
			return
		}
		defer res.Body.Close()
		reply, e := io.ReadAll(res.Body)
		if e != nil {
			return
		}
		if r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.PutItem" && writes.Add(1) == 1 {
			evidence, _ := json.Marshal(map[string]any{"request": json.RawMessage(body), "status": res.StatusCode, "response": json.RawMessage(reply)})
			_ = os.WriteFile(filepath.Join(root, "native-write.json"), evidence, 0600)
			conn, _, e := w.(http.Hijacker).Hijack()
			if e == nil {
				conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write(reply)
	}))
	defer proxy.Close()
	cfg := connections.DynamoDBConfig{Endpoint: proxy.URL, Region: "us-east-1", AccessKeyID: f.AccessKeyID, ConnectTimeoutSeconds: 5, RequestTimeoutSeconds: 20}
	open := func() (*dynamodb.Session, error) {
		return dynamodb.OpenScopedSession(context.Background(), 180, cfg, f.Secret, f.Token)
	}
	current, err := open()
	if err != nil {
		return err
	}
	defer func() {
		if current != nil {
			current.Close()
		}
	}()
	runtime := sqlworkspace.EngineRuntime(func(id int64) (contract.Session, error) {
		if current == nil || id != 180 || !current.Alive() {
			return nil, contract.ErrRevoked
		}
		return current, nil
	})
	state := sqlworkspace.New(sqlworkspace.Dependencies{Runtime: func() sqlworkspace.Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return "dynamodb" }, Namespace: func(int64, string) contract.NamespaceRef {
		return contract.NamespaceRef{ProfileID: 180, Catalog: "us-east-1"}
	}, ProfileName: func(int64) string { return "DynamoDB Local" }, Profiles: func() []sqlworkspace.ProfileChoice {
		return []sqlworkspace.ProfileChoice{{ID: 180, Name: "DynamoDB Local"}}
	}})
	defer state.CloseAll()
	state.SetPersistence(nil, sqlworkspace.Files{SavePath: func(string) (string, error) { return filepath.Join(root, "export.json"), nil }, WriteStream: queries.WriteStream}, nil)
	source := "DBX DYNAMODB INSERT ITEM\ntable: \"" + f.Table + "\"\nkey: {\"pk\":\"" + pk + "\",\"sk\":9007199254740993}\nitem: {\"pk\":\"" + pk + "\",\"sk\":9007199254740993,\"_id\":\"real user id\",\"title\":\"original; 猫\\nnext\"}\n"
	doc := state.Open(18001, source, 180, "us-east-1", false)
	state.Prepare(doc)
	theme.SetMode(theme.ModeLight)
	mygo.Theme.SetSource(mygo.ThemeLight)
	mygo.App.SetLocale(locale)
	last := ""
	stop := make(chan struct{})
	defer close(stop)
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{Title: "NyaDB DynamoDB owned " + locale, Width: 1280, Height: 800, MinWidth: 840, MinHeight: 560, UseContentSize: true, Content: ui.View(func(c *ui.Context) {
			theme.Apply(c)
			command, _ := os.ReadFile(filepath.Join(root, "command"))
			cmd := string(command)
			if cmd != last {
				last = cmd
				switch cmd {
				case "draft":
					doc.Editor.Buffer.Set(strings.ReplaceAll(source, pk, pk+"_replay"))
				case "disconnect":
					state.DisconnectProfile(180)
					current.Close()
					current = nil
				case "reconnect":
					current, err = open()
				case "read":
					doc.Editor.Buffer.Set("SELECT * FROM \"" + f.Table + "\" WHERE \"pk\"='" + pk + "' AND \"sk\"=9007199254740993")
				case "quit":
					mygo.App.Quit()
				}
			}
			state.Consume()
			state.ConsumeDocuments(c.Services())
			state.View(c, doc)
			state.Modals(c)
			status := map[string]any{"command": last, "busy": doc.Loading() || doc.Preparing(), "error": doc.Error(), "recovery": doc.NeedsRecovery(), "writes": writes.Load(), "text": doc.Editor.Buffer.String(), "result": doc.Result(), "connected": runtime.IsConnected(180)}
			if err != nil {
				status["host_error"] = err.Error()
			}
			b, _ := json.Marshal(status)
			tmp := filepath.Join(root, "status.tmp")
			_ = os.WriteFile(tmp, b, 0600)
			_ = os.Rename(tmp, filepath.Join(root, "status.json"))
		})})
		go func() {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					window.Invalidate()
				case <-stop:
					return
				}
			}
		}()
	})
	return mygo.App.Run()
}
