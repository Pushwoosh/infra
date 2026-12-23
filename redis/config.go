package infraredis

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"strings"
	"time"

	"github.com/pkg/errors"
)

const defaultConnectRetryTimeout = 30 * time.Second

type ConnectionsConfig map[string]*ConnectionConfig

type ConnectionConfig struct {
	// Whether the connection is enabled.
	// If not set, the connection is considered enabled.
	// If set to false, the program must not try to connect to this Redis instance.
	Enabled *bool `mapstructure:"enabled"`

	// Whether to use cluster client or single node client
	ClusterMode bool `mapstructure:"cluster_mode"`

	// Database Address.
	// if ClusterMode == false then "host:port" is expected
	// if ClusterMode == true  then "host:port[,host:port]" is expected
	Address string `mapstructure:"address"`

	// Read and write timeouts. Default values using getters: -1 (no timeout)
	ReadTimeout  *time.Duration `mapstructure:"read_timeout"`
	WriteTimeout *time.Duration `mapstructure:"write_timeout"`

	// How long Connect keeps retrying a failed connection attempt before giving up.
	// Default value using getter: 30s. Zero or negative value disables retries.
	ConnectRetryTimeout *time.Duration `mapstructure:"connect_retry_timeout"`

	// ACL user and password sent with AUTH. Both empty means no AUTH; a password alone logs in as the default user.
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`

	TLS TLSConfig `mapstructure:"tls"`
}

// TLSConfig turns TLS on for every node connection. ServerName is checked against the certificate instead of
// the dialled address, because cluster redirects (MOVED, CLUSTER SLOTS) point at node IPs.
type TLSConfig struct {
	Enabled    bool   `mapstructure:"enabled"`
	CAPEM      string `mapstructure:"ca_pem"`
	ServerName string `mapstructure:"server_name"`
}

// String keeps the password out of %v and %+v.
func (c ConnectionConfig) String() string {
	type plain ConnectionConfig
	p := plain(c)
	p.Password = redacted(p.Password)

	return fmt.Sprintf("%+v", p)
}

// GoString does the same for %#v.
func (c ConnectionConfig) GoString() string {
	type plain ConnectionConfig
	p := plain(c)
	p.Password = redacted(p.Password)

	return "infraredis.ConnectionConfig" + strings.TrimPrefix(fmt.Sprintf("%#v", p), "infraredis.plain")
}

func redacted(secret string) string {
	if secret == "" {
		return ""
	}

	return "<redacted>"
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

func (c *ConnectionConfig) GetEnabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

func (c *ConnectionConfig) GetReadTimeout() time.Duration {
	if c.ReadTimeout == nil {
		return -1
	}

	return *c.ReadTimeout
}

func (c *ConnectionConfig) GetWriteTimeout() time.Duration {
	if c.WriteTimeout == nil {
		return -1
	}

	return *c.WriteTimeout
}

func (c *ConnectionConfig) GetConnectRetryTimeout() time.Duration {
	if c.ConnectRetryTimeout == nil {
		return defaultConnectRetryTimeout
	}

	return *c.ConnectRetryTimeout
}

func (c *ConnectionConfig) Validate() error {
	if c == nil {
		return errors.New("empty connection config")
	}

	if c.Address == "" {
		return errors.New("address is mandatory")
	}

	if c.Username != "" && c.Password == "" {
		return errors.New("username is set but password is empty")
	}

	if !c.TLS.Enabled {
		if c.TLS.CAPEM != "" || c.TLS.ServerName != "" {
			return errors.New("tls.ca_pem/server_name are set but tls.enabled is false")
		}

		return nil
	}

	_, err := c.tlsConfig()

	return err
}

// tlsConfig is nil with TLS off. With it on, ca_pem and server_name are mandatory, so Connect refuses them
// missing even when the caller skipped Validate.
func (c *ConnectionConfig) tlsConfig() (*tls.Config, error) {
	if !c.TLS.Enabled {
		return nil, nil
	}

	if c.TLS.CAPEM == "" {
		return nil, errors.New("tls.ca_pem is mandatory with tls.enabled")
	}

	if c.TLS.ServerName == "" {
		return nil, errors.New("tls.server_name is mandatory with tls.enabled")
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(c.TLS.CAPEM)) {
		return nil, errors.New("tls.ca_pem holds no PEM certificate")
	}

	return &tls.Config{RootCAs: pool, ServerName: c.TLS.ServerName, MinVersion: tls.VersionTLS12}, nil
}
