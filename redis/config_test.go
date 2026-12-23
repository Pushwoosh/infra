package infraredis

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"
)

func testCAPEM(t *testing.T) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func secured(t *testing.T) *ConnectionConfig {
	t.Helper()

	return &ConnectionConfig{
		Address:  "redis:6380",
		Username: "app",
		Password: "pw",
		TLS:      TLSConfig{Enabled: true, CAPEM: testCAPEM(t), ServerName: "redis.example"},
	}
}

func TestPasswordNeverFormatted(t *testing.T) {
	c := secured(t)
	c.Password = "s3cr3t-value"

	for _, out := range []string{
		fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", *c), fmt.Sprintf("%+v", *c), fmt.Sprintf("%#v", *c), fmt.Sprint(c),
		fmt.Sprintf("%v", ConnectionsConfig{"main": c}),
	} {
		if strings.Contains(out, "s3cr3t-value") {
			t.Errorf("password leaked: %s", out)
		}

		if !strings.Contains(out, "<redacted>") || !strings.Contains(out, "app") {
			t.Errorf("expected the username and a redaction marker in %s", out)
		}
	}

	if got := fmt.Sprintf("%#v", *c); !strings.HasPrefix(got, "infraredis.ConnectionConfig{") {
		t.Errorf("%%#v = %s", got)
	}
}

func TestEmptyPasswordStaysVisible(t *testing.T) {
	if got := fmt.Sprintf("%+v", ConnectionConfig{Address: "a:6379"}); strings.Contains(got, "<redacted>") {
		t.Errorf("empty password shown as redacted: %s", got)
	}
}

func TestTLSConfig(t *testing.T) {
	plain := &ConnectionConfig{Address: "a:6379"}
	if cfg, err := plain.tlsConfig(); cfg != nil || err != nil {
		t.Fatalf("tls off: %v, %v; expected nil, nil", cfg, err)
	}

	cfg, err := secured(t).tlsConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.RootCAs == nil || cfg.ServerName != "redis.example" || cfg.MinVersion != tls.VersionTLS12 || cfg.InsecureSkipVerify {
		t.Fatalf("tls config = %+v", cfg)
	}
}

func TestValidate(t *testing.T) {
	valid := map[string]func(c *ConnectionConfig){
		"secured":                   func(*ConnectionConfig) {},
		"plain, as before":          func(c *ConnectionConfig) { *c = ConnectionConfig{Address: c.Address} },
		"password for default user": func(c *ConnectionConfig) { c.Username = "" },
		"auth without tls":          func(c *ConnectionConfig) { c.TLS = TLSConfig{} },
	}

	invalid := map[string]func(c *ConnectionConfig){
		"no address":                func(c *ConnectionConfig) { c.Address = "" },
		"username without password": func(c *ConnectionConfig) { c.Password = "" },
		"tls without ca_pem":        func(c *ConnectionConfig) { c.TLS.CAPEM = "" },
		"tls without server_name":   func(c *ConnectionConfig) { c.TLS.ServerName = "" },
		"ca_pem is not PEM":         func(c *ConnectionConfig) { c.TLS.CAPEM = "garbage" },
		"ca_pem with tls disabled":  func(c *ConnectionConfig) { c.TLS.Enabled = false },
	}

	for name, mutate := range valid {
		c := secured(t)
		mutate(c)

		if err := c.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v", name, err)
		}
	}

	for name, mutate := range invalid {
		c := secured(t)
		mutate(c)

		if err := c.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, expected an error", name)
		}
	}
}

// Connect must refuse a broken TLS setup itself: callers are not obliged to run Validate first.
func TestConnectRefusesBrokenTLS(t *testing.T) {
	cases := map[string]func(c *ConnectionConfig){
		"ca_pem":      func(c *ConnectionConfig) { c.TLS.CAPEM = "garbage" },
		"server_name": func(c *ConnectionConfig) { c.TLS.ServerName = "" },
	}

	for want, mutate := range cases {
		c := secured(t)
		mutate(c)

		if err := NewContainer().Connect("bad", c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Connect() = %v, expected a %s error", err, want)
		}
	}
}
