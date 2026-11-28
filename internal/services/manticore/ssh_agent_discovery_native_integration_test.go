package manticore

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/transport"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func TestNativeSSHAgentDiscoveryOriginalListSelectionAndEnvironment(t *testing.T) {
	if os.Getenv("NYADB_SSH_AGENT_IT") != "1" {
		t.Skip("requires owned real SSH agent and native database")
	}
	original := os.Getenv("NYADB_AGENT_SOCKET")
	t.Setenv("SSH_AUTH_SOCK", original)
	captured := transport.ResolveSSHAgentSocket("")
	if captured != original {
		t.Fatal("environment not captured")
	}
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(t.TempDir(), "late-missing.sock"))
	identities, err := transport.ListSSHAgentIdentities(context.Background(), captured)
	if err != nil || len(identities) != 2 {
		t.Fatal("original identities unavailable", err, identities)
	}
	if identities[0].Fingerprint == os.Getenv("NYADB_AGENT_FINGERPRINT") || identities[1].Fingerprint != os.Getenv("NYADB_AGENT_FINGERPRINT") {
		t.Fatal("agent order/identity changed", identities)
	}
	for _, identity := range identities {
		if identity.Algorithm != "ssh-ed25519" {
			t.Fatal("public algorithm changed", identity)
		}
	}
	if _, err = transport.ListSSHAgentIdentities(context.Background(), ""); err == nil {
		t.Fatal("empty captured socket reread environment")
	}
	if _, err = transport.ListSSHAgentIdentities(context.Background(), transport.ResolveSSHAgentSocket("")); err == nil {
		t.Fatal("later missing environment accepted")
	}
	cfg, secret, owner := nativeSSHTransportOptions(t, func(options *connections.TransportOptions, _ *transport.Options) {
		options.SSH.AuthMethod = connections.MySQLSSHAgent
		options.SSH.AgentSocket = captured
		options.SSH.AgentFingerprint = identities[1].Fingerprint
	})
	session, err := OpenWithTransport(context.Background(), 91, cfg, secret, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	actual := runNative(t, nativeLease(t, session, 9101), "SELECT 1")
	if fmt.Sprint(actual.Rows) != "[[1]]" {
		t.Fatal(actual)
	}
	objectEvidence(t, "ssh-agent-discovered-selection.json", map[string]any{"identities": identities, "actual": actual, "original_socket_captured": captured == original})
}

func TestNativeSSHAgentDiscoveryHeldActualListCancellationAndRetry(t *testing.T) {
	if os.Getenv("NYADB_SSH_AGENT_IT") != "1" {
		t.Skip("requires owned real SSH agent")
	}
	dir, err := os.MkdirTemp("", "nyadb-agent-list91-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "list.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	held := make(chan int, 1)
	ended := make(chan error, 1)
	go func() {
		front, err := listener.Accept()
		if err != nil {
			ended <- err
			return
		}
		defer front.Close()
		front.SetDeadline(time.Now().Add(10 * time.Second))
		back, err := net.Dial("unix", os.Getenv("NYADB_AGENT_SOCKET"))
		if err != nil {
			ended <- err
			return
		}
		defer back.Close()
		back.SetDeadline(time.Now().Add(10 * time.Second))
		var request [5]byte
		if _, err = io.ReadFull(front, request[:]); err != nil {
			ended <- err
			return
		}
		if binary.BigEndian.Uint32(request[:4]) != 1 || request[4] != 11 {
			ended <- errors.New("discovery sent operation other than List")
			return
		}
		if _, err = back.Write(request[:]); err != nil {
			ended <- err
			return
		}
		var header [4]byte
		if _, err = io.ReadFull(back, header[:]); err != nil {
			ended <- err
			return
		}
		size := binary.BigEndian.Uint32(header[:])
		if size > 1<<20 {
			ended <- errors.New("fixture list oversized")
			return
		}
		reply := make([]byte, size)
		if _, err = io.ReadFull(back, reply); err != nil {
			ended <- err
			return
		}
		if len(reply) < 5 || reply[0] != 12 || binary.BigEndian.Uint32(reply[1:5]) != 2 {
			ended <- errors.New("real agent list unexpected")
			return
		}
		held <- len(reply)
		var one [1]byte
		_, err = front.Read(one[:])
		ended <- err
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		ids, e := transport.ListSSHAgentIdentities(ctx, socket)
		if len(ids) != 0 {
			done <- errors.New("canceled list published identities")
			return
		}
		done <- e
	}()
	size := 0
	select {
	case size = <-held:
	case e := <-ended:
		t.Fatal("real list failed", e)
	case <-time.After(10 * time.Second):
		t.Fatal("real list never reached")
	}
	cancel()
	select {
	case err = <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("original cancellation lost", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled List stalled")
	}
	select {
	case err = <-ended:
		if err != io.EOF {
			t.Fatal("original socket retained", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("original socket not closed")
	}
	ids, err := transport.ListSSHAgentIdentities(context.Background(), os.Getenv("NYADB_AGENT_SOCKET"))
	if err != nil || len(ids) != 2 {
		t.Fatal("explicit retry failed", err)
	}
	objectEvidence(t, "ssh-agent-discovery-cancel.json", map[string]any{"real_list_bytes": size, "request_type": 11, "original_socket_closed": true, "identities_published": 0, "retry_identities": ids})
}

func TestNativeSSHAgentDiscoveryLockedEmptyRefreshAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_SSH_AGENT_IT") != "1" {
		t.Skip("requires owned mutable SSH agent")
	}
	socket := os.Getenv("NYADB_AGENT_SOCKET")
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := agent.NewClient(conn)
	lock := []byte("owned-list-test-lock")
	if err = client.Lock(lock); err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			_ = client.Unlock(lock)
		}
	}()
	ids, err := transport.ListSSHAgentIdentities(context.Background(), socket)
	if err != nil || len(ids) != 0 {
		t.Fatal("locked agent list was not empty", err, ids)
	}
	if err = client.Unlock(lock); err != nil {
		t.Fatal(err)
	}
	locked = false
	ids, err = transport.ListSSHAgentIdentities(context.Background(), socket)
	if err != nil || len(ids) != 2 {
		t.Fatal("unlock refresh did not restore identities", err, ids)
	}
	if err = client.RemoveAll(); err != nil {
		t.Fatal(err)
	}
	restore := func() error {
		for _, name := range []string{"rejected_key", "client_key"} {
			data, e := os.ReadFile(filepath.Join(filepath.Dir(os.Getenv("NYADB_SSH_CLIENT_KEY")), name))
			if e != nil {
				return e
			}
			private, e := ssh.ParseRawPrivateKey(data)
			clear(data)
			if e != nil {
				return e
			}
			if e = client.Add(agent.AddedKey{PrivateKey: private, Comment: "restored list fixture"}); e != nil {
				return e
			}
		}
		return nil
	}
	restored := false
	defer func() {
		if !restored {
			if e := restore(); e != nil {
				t.Error(e)
			}
		}
	}()
	ids, err = transport.ListSSHAgentIdentities(context.Background(), socket)
	if err != nil || len(ids) != 0 {
		t.Fatal("empty agent refresh retained removed keys", err, ids)
	}
	if err = restore(); err != nil {
		t.Fatal(err)
	}
	restored = true
	ids, err = transport.ListSSHAgentIdentities(context.Background(), socket)
	if err != nil || len(ids) != 2 {
		t.Fatal("explicit restored refresh failed", err, ids)
	}
	cfg, secret, owner := nativeSSHTransportOptions(t, func(options *connections.TransportOptions, _ *transport.Options) {
		options.SSH.AuthMethod = connections.MySQLSSHAgent
		options.SSH.AgentSocket = socket
		options.SSH.AgentFingerprint = ids[1].Fingerprint
	})
	session, err := OpenWithTransport(context.Background(), 91, cfg, secret, owner)
	if err != nil {
		t.Fatal("selected restored identity did not authenticate", err)
	}
	defer session.Close()
	actual := runNative(t, nativeLease(t, session, 9102), "SELECT 1")
	if fmt.Sprint(actual.Rows) != "[[1]]" {
		t.Fatal(actual)
	}
	objectEvidence(t, "ssh-agent-discovery-empty-lock.json", map[string]any{"locked_count": 0, "empty_count": 0, "restored_identities": ids, "actual": actual})
}
