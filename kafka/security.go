package infrakafka

import (
	"crypto/tls"
	"crypto/x509"
	"time"

	"github.com/pkg/errors"
	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl"
	"github.com/segmentio/kafka-go/sasl/scram"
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

func (c *ConnectionConfig) saslMechanism() (sasl.Mechanism, error) {
	var algo scram.Algorithm

	switch c.SASL.Mechanism {
	case "":
		return nil, nil
	case SASLMechanismScramSHA256:
		algo = scram.SHA256
	case SASLMechanismScramSHA512:
		algo = scram.SHA512
	default:
		return nil, errors.Errorf("unsupported sasl.mechanism %q", c.SASL.Mechanism)
	}

	m, err := scram.Mechanism(algo, c.SASL.Username, c.SASL.Password)
	if err != nil {
		return nil, errors.Wrap(err, "sasl")
	}

	return m, nil
}

// transport is nil without TLS and SASL, so such writers keep kafka-go's DefaultTransport exactly as before.
func (c *ConnectionConfig) transport() (*kafka.Transport, error) {
	tlsCfg, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}

	mech, err := c.saslMechanism()
	if err != nil {
		return nil, err
	}

	if tlsCfg == nil && mech == nil {
		return nil, nil
	}

	return &kafka.Transport{TLS: tlsCfg, SASL: mech}, nil
}

// Dialer is the dialer for readers built outside the Container: it mirrors kafka.DefaultDialer and is nil
// without TLS and SASL, which kafka.ReaderConfig treats as the default one.
func (c *ConnectionConfig) Dialer() (*kafka.Dialer, error) {
	tlsCfg, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}

	mech, err := c.saslMechanism()
	if err != nil {
		return nil, err
	}

	if tlsCfg == nil && mech == nil {
		return nil, nil
	}

	return &kafka.Dialer{Timeout: 10 * time.Second, DualStack: true, TLS: tlsCfg, SASLMechanism: mech}, nil
}
