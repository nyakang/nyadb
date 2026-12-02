// Package firebirdfixture reads the explicitly enabled owned native fixture.
package firebirdfixture

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

type Fixture struct {
	Archive, SHA256, Version, Directory, Host, Database string
	Port                                                int
	Starts                                              atomic.Int32
}

func Read(t *testing.T) *Fixture {
	t.Helper()
	if os.Getenv("NYADB_FIREBIRD_IT") != "1" {
		t.Skip("requires owned real Firebird fixture")
	}
	var f Fixture
	raw, e := os.ReadFile(os.Getenv("NYADB_FIREBIRD_FIXTURE"))
	if e != nil || json.Unmarshal(raw, &f) != nil || f.Directory == "" {
		t.Fatal("original fixture unavailable")
	}
	return &f
}
func (f *Fixture) Started(pid int) error {
	stat, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return e
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(fields) < 20 {
		return fmt.Errorf("process identity unavailable")
	}
	raw, _ := json.Marshal(map[string]any{"pid": pid, "start_ticks": fields[19]})
	log, e := os.OpenFile(filepath.Join(f.Directory, "processes.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer log.Close()
	_, e = log.Write(append(raw, '\n'))
	if e == nil {
		f.Starts.Add(1)
	}
	return e
}
func (f *Fixture) Evidence(t *testing.T, name string, value any) {
	t.Helper()
	raw, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Directory, name), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func (f *Fixture) Screenshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	file, e := os.Create(filepath.Join(f.Directory, name+".png"))
	if e != nil {
		t.Fatal(e)
	}
	e = png.Encode(file, tt.Image())
	closeErr := file.Close()
	if e != nil || closeErr != nil {
		t.Fatal(e, closeErr)
	}
}
