package infrakafka

import (
	"fmt"
	"strings"

	"github.com/pkg/errors"
)

type ConnectionsConfig map[string]*ConnectionConfig

type StartOffset string

const (
	StartOffsetFirst StartOffset = "first"
	StartOffsetLast  StartOffset = "last"
)

type ConnectionConfig struct {
	// Broker Address. Comma-separated list of "host:port" expected
	Address     string      `mapstructure:"address"`
	StartOffset StartOffset `mapstructure:"start_offset"`
	TLS         TLSConfig   `mapstructure:"tls"`
	SASL        SASLConfig  `mapstructure:"sasl"`
}

// TLSConfig turns TLS on for every broker connection. CAPEM is the PEM bundle of the CAs to trust; empty means the
// system pool. Hostname verification is always on, so the broker certificate must name the address dialled.
type TLSConfig struct {
	Enabled bool   `mapstructure:"enabled"`
	CAPEM   string `mapstructure:"ca_pem"`
}

// SASLConfig logs in with SCRAM. Empty Mechanism means no SASL; a set one needs TLS, so the password never goes in clear.
type SASLConfig struct {
	Mechanism string `mapstructure:"mechanism"`
	Username  string `mapstructure:"username"`
	Password  string `mapstructure:"password"`
}

// String keeps the password out of %v/%+v, including when the whole ConnectionConfig is logged.
func (s SASLConfig) String() string {
	return fmt.Sprintf("{Mechanism:%s Username:%s Password:%s}", s.Mechanism, s.Username, redacted(s.Password))
}

// GoString does the same for %#v.
func (s SASLConfig) GoString() string {
	return fmt.Sprintf("infrakafka.SASLConfig{Mechanism:%q, Username:%q, Password:%q}", s.Mechanism, s.Username, redacted(s.Password))
}

func redacted(secret string) string {
	if secret == "" {
		return ""
	}

	return "<redacted>"
}

const (
	SASLMechanismScramSHA256 = "SCRAM-SHA-256"
	SASLMechanismScramSHA512 = "SCRAM-SHA-512"
)

// Brokers is Address split on commas, blanks dropped.
func (c *ConnectionConfig) Brokers() []string {
	var out []string
	for _, b := range strings.Split(c.Address, ",") {
		if b = strings.TrimSpace(b); b != "" {
			out = append(out, b)
		}
	}

	return out
}

func (c *ConnectionsConfig) Validate() error {
	if c == nil {
		return nil
	}

	for name, conf := range *c {
		if err := conf.Validate(); err != nil {
			return errors.Wrap(err, name)
		}
	}

	return nil
}

func (c *ConnectionConfig) Validate() error {
	if c == nil {
		return errors.New("empty connection config")
	}

	if c.Address == "" {
		return errors.New("address is mandatory")
	}

	if len(c.StartOffset) == 0 {
		c.StartOffset = StartOffsetFirst
	}

	if c.StartOffset != StartOffsetFirst && c.StartOffset != StartOffsetLast {
		return errors.New("start_offset must be either 'first' or 'last'")
	}

	if c.TLS.CAPEM != "" && !c.TLS.Enabled {
		return errors.New("tls.ca_pem is set but tls.enabled is false")
	}

	if _, err := c.tlsConfig(); err != nil {
		return err
	}

	switch c.SASL.Mechanism {
	case "":
		if c.SASL.Username != "" || c.SASL.Password != "" {
			return errors.New("sasl.username/password are set but sasl.mechanism is empty")
		}
	case SASLMechanismScramSHA256, SASLMechanismScramSHA512:
		if c.SASL.Username == "" || c.SASL.Password == "" {
			return errors.New("sasl.username and sasl.password are mandatory with sasl.mechanism")
		}

		if !c.TLS.Enabled {
			return errors.New("sasl needs tls.enabled: SCRAM over a plaintext connection is refused")
		}
	default:
		return errors.Errorf("sasl.mechanism must be %s or %s", SASLMechanismScramSHA256, SASLMechanismScramSHA512)
	}

	return nil
}
