package transport

import (
	"context"
	"errors"
	"net"
	"runtime"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// ResolveSSHAgentSocket snapshots the selected endpoint before asynchronous work.
func ResolveSSHAgentSocket(configured string) string { return captureSSHAgentSocket(configured) }

// ListSSHAgentIdentities reads public identities from the captured socket. It
// never resolves a later environment, signs, unlocks or modifies the agent.
func ListSSHAgentIdentities(ctx context.Context, resolvedSocket string) ([]connections.SSHAgentIdentity, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("SSH agent discovery via Windows named pipe or Pageant is not supported")
	}
	if resolvedSocket == "" {
		return nil, errors.New("SSH agent socket is not configured")
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", resolvedSocket)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("original SSH agent socket is unavailable")
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err = conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	identities, err := agent.NewClient(conn).List()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("original SSH agent identity request failed")
	}
	if len(identities) > 256 {
		return nil, errors.New("SSH agent identity list exceeds 256 keys")
	}
	result := make([]connections.SSHAgentIdentity, 0, len(identities))
	for _, key := range identities {
		public, err := ssh.ParsePublicKey(key.Blob)
		if err != nil {
			return nil, errors.New("SSH agent returned an invalid public identity")
		}
		if len(key.Comment) > 4096 {
			return nil, errors.New("SSH agent identity comment exceeds 4096 bytes")
		}
		result = append(result, connections.SSHAgentIdentity{Fingerprint: ssh.FingerprintSHA256(public), Algorithm: public.Type(), Comment: key.Comment})
	}
	return result, nil
}
