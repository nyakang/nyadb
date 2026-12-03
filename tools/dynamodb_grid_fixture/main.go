// Command dynamodb_grid_fixture hosts the production shared grid against an
// owned disposable DynamoDB Local. It never registers a public provider.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
	"github.com/nyakang/nyadb/internal/ui/dataworkspace"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run() error {
	root := os.Getenv("NYADB_DYNAMODB_GRID_DESKTOP")
	if root == "" {
		return fmt.Errorf("owned grid fixture required")
	}
	if _, e := os.Stat(filepath.Join(root, ".owned")); e != nil {
		return e
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_DYNAMODB_NATIVE_FIXTURE"))
	if e != nil {
		return e
	}
	var f struct{ Endpoint, AccessKeyID, Secret, Token string }
	if json.Unmarshal(raw, &f) != nil || !strings.HasPrefix(f.Endpoint, "http://127.0.0.1:") {
		return fmt.Errorf("invalid disposable fixture")
	}
	language := os.Getenv("NYADB_DYNAMODB_DESKTOP_LOCALE")
	if language != "en" && language != "zh-Hans" {
		return fmt.Errorf("invalid language")
	}
	cfg := connections.DynamoDBConfig{Endpoint: f.Endpoint, Region: "us-east-1", AccessKeyID: f.AccessKeyID, ConnectTimeoutSeconds: 5, RequestTimeoutSeconds: 20}
	handle, e := dynamodb.OpenScopedSession(context.Background(), 182, cfg, f.Secret, f.Token)
	if e != nil {
		return e
	}
	defer handle.Close()
	active := dataworkspace.Session{ProfileID: 182, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	state := dataworkspace.New(dataworkspace.Dependencies{Session: func() dataworkspace.Session { return active }, SessionFor: func(int64) dataworkspace.Session { return active }, RuntimeFor: func(int64) dataworkspace.Runtime { return runtime }, Inspector: dataworkspace.InspectorDependencies{Profile: func(int64) (connections.Profile, bool) { return connections.Profile{Kind: "dynamodb"}, true }, Session: func() dataworkspace.Session { return active }}})
	defer state.CloseAll()
	doc := state.OpenObject(18201, handle.Namespace("").Object("table", "grid182desktop"), handle.Capabilities())
	state.Load(ui.Services{}, doc, false)
	theme.SetMode(theme.ModeLight)
	mygo.Theme.SetSource(mygo.ThemeLight)
	mygo.App.SetLocale(language)
	stop := make(chan struct{})
	defer close(stop)
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{Title: "NyaDB DynamoDB grid " + language, Width: 1440, Height: 900, MinWidth: 720, MinHeight: 560, UseContentSize: true, Content: ui.View(func(c *ui.Context) {
			theme.Apply(c)
			command, _ := os.ReadFile(filepath.Join(root, "command"))
			if string(command) == "quit" {
				mygo.App.Quit()
			}
			state.Consume(c.Services())
			ui.Row(c).Fill().Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() { state.View(c, doc) })
				ui.Column(c).Width(340).FillHeight().Children(func() { state.InspectorView(c, doc) })
			})
			state.Modals(c)
			status := map[string]any{"busy": doc.Busy(), "error": doc.Error(), "page": doc.Page(), "offset": doc.Offset(), "command": string(command)}
			if p := doc.Inspector(); p != nil {
				status["filtered_count"] = p.FilteredCount()
				status["filtered_count_busy"] = p.FilteredCountLoading()
				status["filtered_count_error"] = p.FilteredCountError()
				status["filtered_count_current"] = p.FilteredCountCurrent()
				status["count"] = p.Count()
				status["count_busy"] = p.CountLoading()
				status["count_error"] = p.CountError()
				status["field_mode"] = p.FieldMode()
				status["chunk"] = p.ChunkText()
				status["chunk_next"] = p.ChunkNext()
				status["chunk_busy"] = p.ChunkLoading()
				status["chunk_error"] = p.ChunkError()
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
