package influxdb

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"github.com/nyakang/nyadb/internal/services/connections"
	"io"
	"os"
)

var ErrTLS = errors.New("InfluxDB TLS certificate configuration or verification failed")

// Certificate bytes are captured at Open, never reread by an original client.
func loadTLS(cfg connections.InfluxDBConfig) (*tls.Config, error) {
	c, _, err := loadTLSBound(cfg)
	return c, err
}
func loadTLSBound(cfg connections.InfluxDBConfig) (*tls.Config, string, error) {
	binding := "system-roots"
	if cfg.TLSMode == "disable" {
		return nil, "disabled", nil
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName, InsecureSkipVerify: cfg.TLSMode == "require"}
	// SystemCertPool returns an independent pool. Capture it before probing so
	// original leases never reload trust from a later environment or CA file.
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	c.RootCAs = pool
	if cfg.CAFile != "" {
		f, e := os.Open(expandCAPath(cfg.CAFile))
		if e != nil {
			return nil, "", ErrTLS
		}
		defer f.Close()
		raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if e != nil || len(raw) > 1<<20 {
			return nil, "", ErrTLS
		}
		h := sha256.Sum256(raw)
		binding = hex.EncodeToString(h[:])
		if !pool.AppendCertsFromPEM(raw) {
			cert, e := x509.ParseCertificate(raw)
			if e != nil {
				return nil, "", ErrTLS
			}
			pool.AddCert(cert)
		}
		c.RootCAs = pool
	}
	return c, binding, nil
}
