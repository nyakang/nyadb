package milvus

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/nyakang/nyadb/internal/services/connections"
)

var ErrTLS = errors.New("invalid Milvus TLS certificate configuration")
var ErrTLSVerification = errors.New("Milvus server certificate verification failed")

func certificateFile(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, ErrTLS
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return nil, ErrTLS
	}
	return raw, nil
}

// loadTLS captures certificate contents once. A session and its original leases
// keep this immutable policy even if a certificate file is later replaced.
func loadTLS(cfg connections.MilvusConfig) (*tls.Config, string, error) {
	policy := struct {
		Mode, ServerName string
		CA               []byte
		Client           [][]byte
	}{Mode: cfg.TLSMode, ServerName: cfg.ServerName}
	var config *tls.Config
	if cfg.TLSMode != "disable" {
		config = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName}
		// "require" is the explicit encrypted-only policy supported by DBX's
		// vector SSL option. Verified HTTPS remains the default for https URLs.
		config.InsecureSkipVerify = cfg.TLSMode == "require"
		if cfg.CAFile != "" {
			raw, e := certificateFile(cfg.CAFile)
			if e != nil {
				return nil, "", e
			}
			pool, e := x509.SystemCertPool()
			if e != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM(raw) {
				return nil, "", ErrTLS
			}
			config.RootCAs = pool
			policy.CA = raw
		}
		if cfg.ClientCertFile != "" {
			cert, e := certificateFile(cfg.ClientCertFile)
			if e != nil {
				return nil, "", e
			}
			key, e := certificateFile(cfg.ClientKeyFile)
			if e != nil {
				return nil, "", e
			}
			pair, e := tls.X509KeyPair(cert, key)
			clear(key)
			if e != nil {
				return nil, "", ErrTLS
			}
			config.Certificates = []tls.Certificate{pair}
			policy.Client = pair.Certificate
		}
	}
	raw, _ := json.Marshal(policy)
	digest := sha256.Sum256(raw)
	return config, hex.EncodeToString(digest[:]), nil
}
