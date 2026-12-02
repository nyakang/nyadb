package victoriametrics

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"github.com/nyakang/nyadb/internal/services/connections"
	"io"
	"os"
)

var ErrTLS = errors.New("VictoriaMetrics TLS certificate configuration or verification failed")

// Certificate bytes are captured at Open, never reread by an original client.
func loadTLS(cfg connections.VictoriaMetricsConfig) (*tls.Config, error) {
	if cfg.TLSMode == "disable" {
		return nil, nil
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName, InsecureSkipVerify: cfg.TLSMode == "require"}
	if cfg.CAFile != "" {
		f, e := os.Open(cfg.CAFile)
		if e != nil {
			return nil, ErrTLS
		}
		defer f.Close()
		raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if e != nil || len(raw) > 1<<20 {
			return nil, ErrTLS
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(raw) {
			cert, e := x509.ParseCertificate(raw)
			if e != nil {
				return nil, ErrTLS
			}
			pool.AddCert(cert)
		}
		c.RootCAs = pool
	}
	return c, nil
}
