package manticorefixture

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Lifecycle fixtures are created by tools/verify_manticore_distributed_fixture.py.
// The runner owns container identities. Tests can request only stop/start of its
// captured remote; neither an arbitrary command nor a container ID is accepted.
func ReadLifecycle(t *testing.T) Fixture {
	t.Helper()
	if os.Getenv("NYADB_MANTICORE_LIFECYCLE_IT") != "1" {
		t.Skip("requires an owned real Manticore remote lifecycle controller")
	}
	f := Read(t)
	if _, _, err := net.SplitHostPort(os.Getenv("NYADB_MANTICORE_REMOTE_ENDPOINT")); err != nil {
		t.Fatal("missing remote endpoint")
	}
	if _, _, err := net.SplitHostPort(os.Getenv("NYADB_MANTICORE_AGENT_ADDRESS")); err != nil {
		t.Fatal("missing native agent address")
	}
	return f
}

func (f Fixture) Remote() Fixture {
	f.Endpoint = os.Getenv("NYADB_MANTICORE_REMOTE_ENDPOINT")
	return f
}

func (f Fixture) Agent() string { return os.Getenv("NYADB_MANTICORE_AGENT_ADDRESS") }

func (f Fixture) RemoteAction(ctx context.Context, action string) (string, error) {
	if os.Getenv("NYADB_MANTICORE_LIFECYCLE_IT") != "1" || (action != "stop" && action != "start") {
		return "", fmt.Errorf("invalid native fixture lifecycle action")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(nonce[:])
	dir := filepath.Join(f.Directory, "lifecycle")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(map[string]string{"id": id, "action": action})
	request := filepath.Join(dir, "request-"+id+".json")
	if err := os.WriteFile(request+".tmp", raw, 0600); err != nil {
		return "", err
	}
	if err := os.Rename(request+".tmp", request); err != nil {
		return "", err
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err := os.ReadFile(filepath.Join(dir, "ack-"+id+".json"))
		if err == nil {
			var ack struct{ Endpoint, Error string }
			if err = json.Unmarshal(raw, &ack); err != nil {
				return "", err
			}
			if ack.Error != "" {
				return "", fmt.Errorf("native fixture lifecycle: %s", ack.Error)
			}
			if _, _, err = net.SplitHostPort(ack.Endpoint); err != nil {
				return "", err
			}
			return ack.Endpoint, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}
