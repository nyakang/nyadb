package dynamodb

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/nyakang/nyadb/internal/services/connections"
)

// loadTLS freezes root certificates once for the original session and leases.
func loadTLS(cfg connections.DynamoDBConfig) (*tls.Config, string, error) {
	var policy *tls.Config
	var ca []byte
	if cfg.TLSMode == "verify-full" {
		pool, e := x509.SystemCertPool()
		if e != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if cfg.CAFile != "" {
			f, e := os.Open(cfg.CAFile)
			if e != nil {
				return nil, "", ErrTLS
			}
			ca, e = io.ReadAll(io.LimitReader(f, (1<<20)+1))
			f.Close()
			if e != nil || len(ca) > 1<<20 || !pool.AppendCertsFromPEM(ca) {
				return nil, "", ErrTLS
			}
		}
		policy = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName, RootCAs: pool}
	}
	raw, _ := json.Marshal(struct {
		Mode, ServerName string
		CA               []byte
	}{cfg.TLSMode, cfg.ServerName, ca})
	digest := sha256.Sum256(raw)
	return policy, hex.EncodeToString(digest[:]), nil
}

func sameTrust(a, b *tls.Config) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.MinVersion == b.MinVersion && a.ServerName == b.ServerName && a.RootCAs.Equal(b.RootCAs)
}
