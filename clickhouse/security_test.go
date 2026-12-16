package infraclickhouse

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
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

func baseConfig() *ConnectionConfig {
	return &ConnectionConfig{
		Address:     "ch:9440",
		Credentials: Credentials{Database: "default", Username: "u", Password: "p"},
	}
}

func TestTLSConfigDisabledIsNil(t *testing.T) {
	cfg, err := baseConfig().tlsConfig()
	if err != nil || cfg != nil {
		t.Fatalf("tls off: want nil config, got %v, %v", cfg, err)
	}
}

func TestTLSConfigSystemPoolWithoutCA(t *testing.T) {
	c := baseConfig()
	c.TLS.Enabled = true

	cfg, err := c.tlsConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.RootCAs != nil || cfg.InsecureSkipVerify || cfg.MinVersion < 0x0303 {
		t.Fatalf("want system pool, verification on, TLS 1.2+: %+v", cfg)
	}
}

func TestTLSConfigCustomCA(t *testing.T) {
	c := baseConfig()
	c.TLS = TLSConfig{Enabled: true, CAPEM: testCAPEM(t)}

	cfg, err := c.tlsConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.RootCAs == nil || cfg.InsecureSkipVerify {
		t.Fatalf("want custom pool and verification on: %+v", cfg)
	}
}

func TestValidateTLS(t *testing.T) {
	cases := map[string]struct {
		tls     TLSConfig
		wantErr string
	}{
		"off":           {TLSConfig{}, ""},
		"on system":     {TLSConfig{Enabled: true}, ""},
		"on custom ca":  {TLSConfig{Enabled: true, CAPEM: "x"}, "holds no PEM certificate"},
		"ca without on": {TLSConfig{CAPEM: "-----BEGIN CERTIFICATE-----"}, "tls.enabled is false"},
	}

	for name, tc := range cases {
		c := baseConfig()
		c.TLS = tc.tls

		err := c.Validate()
		if tc.wantErr == "" && err != nil {
			t.Errorf("%s: unexpected error %v", name, err)
		}

		if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s: want error with %q, got %v", name, tc.wantErr, err)
		}
	}
}

func TestOpenPlainAndTLS(t *testing.T) {
	plain := baseConfig()
	if db, err := open(plain); err != nil || db == nil {
		t.Fatalf("plain: %v", err)
	}

	secured := baseConfig()
	secured.TLS = TLSConfig{Enabled: true, CAPEM: testCAPEM(t)}

	if db, err := open(secured); err != nil || db == nil {
		t.Fatalf("tls: %v", err)
	}
}

// Opt-in: a live server on its secure port, e.g. CLICKHOUSE_TLS_TEST_ADDR=localhost:9440 with the CA in
// CLICKHOUSE_TLS_TEST_CA (PEM file); user default with an empty password unless CLICKHOUSE_TLS_TEST_PASSWORD is set.
func TestConnectTLSLive(t *testing.T) {
	addr := os.Getenv("CLICKHOUSE_TLS_TEST_ADDR")
	if addr == "" {
		t.Skip("CLICKHOUSE_TLS_TEST_ADDR not set")
	}

	ca, err := os.ReadFile(os.Getenv("CLICKHOUSE_TLS_TEST_CA"))
	if err != nil {
		t.Fatal(err)
	}

	cfg := &ConnectionConfig{
		Address:     addr,
		Credentials: Credentials{Database: "default", Username: "default", Password: os.Getenv("CLICKHOUSE_TLS_TEST_PASSWORD")},
		TLS:         TLSConfig{Enabled: true, CAPEM: string(ca)},
	}

	cont := NewContainer()
	if err := cont.Connect("tls-live", cfg); err != nil {
		t.Fatal(err)
	}

	var one int
	if err := cont.Get("tls-live").QueryRow("SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("SELECT 1 over TLS: %v, %d", err, one)
	}

	wrong := *cfg
	wrong.TLS.CAPEM = testCAPEM(t)

	if err := NewContainer().Connect("tls-live-wrong-ca", &wrong); err == nil {
		t.Fatal("connect with a foreign CA must fail")
	}
}
