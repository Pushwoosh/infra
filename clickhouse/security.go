package infraclickhouse

import (
	"crypto/tls"
	"crypto/x509"

	"github.com/pkg/errors"
)

func (c *ConnectionConfig) tlsConfig() (*tls.Config, error) {
	if !c.TLS.Enabled {
		return nil, nil
	}

	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.TLS.CAPEM != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.TLS.CAPEM)) {
			return nil, errors.New("tls.ca_pem holds no PEM certificate")
		}

		cfg.RootCAs = pool
	}

	return cfg, nil
}
