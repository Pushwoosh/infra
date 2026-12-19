package infrakafka

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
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
		Address: "a:9094, b:9094,", StartOffset: StartOffsetFirst,
		TLS:  TLSConfig{Enabled: true, CAPEM: testCAPEM(t)},
		SASL: SASLConfig{Mechanism: SASLMechanismScramSHA512, Username: "svc", Password: "pw"},
	}
}

func TestSASLPasswordNeverFormatted(t *testing.T) {
	c := secured(t)
	c.SASL.Password = "s3cr3t-value"

	for _, out := range []string{
		fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", *c), fmt.Sprintf("%+v", c.SASL), fmt.Sprintf("%#v", c.SASL), fmt.Sprint(c.SASL),
	} {
		if strings.Contains(out, "s3cr3t-value") {
			t.Errorf("password leaked: %s", out)
		}

		if !strings.Contains(out, "<redacted>") {
			t.Errorf("no redaction marker in %s", out)
		}
	}
}

func TestBrokersSplitsTheAddress(t *testing.T) {
	got := (&ConnectionConfig{Address: "a:9094, b:9094,"}).Brokers()
	if strings.Join(got, "|") != "a:9094|b:9094" {
		t.Fatalf("Brokers() = %q", got)
	}
}

// Without tls and sasl nothing may change for the existing callers: default transport and dialer.
func TestPlainConnectionKeepsDefaults(t *testing.T) {
	cont := container(t)

	w, err := cont.CreateProducer("test")
	if err != nil {
		t.Fatal(err)
	}

	if w.Transport != nil {
		t.Errorf("Transport = %T, expected nil (kafka.DefaultTransport)", w.Transport)
	}

	if w.Addr.String() != "127.0.0.1:9092" {
		t.Errorf("Addr = %q", w.Addr.String())
	}

	r, err := cont.CreateConsumer("test", "g", []string{"t"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	if r.Config().Dialer != kafka.DefaultDialer {
		t.Errorf("Dialer = %+v, expected kafka.DefaultDialer", r.Config().Dialer)
	}
}

func TestSecuredConnectionWiresTLSAndSCRAM(t *testing.T) {
	cont := NewContainer()
	if err := cont.AddConnection("sec", secured(t)); err != nil {
		t.Fatal(err)
	}

	w, err := cont.CreateProducer("sec")
	if err != nil {
		t.Fatal(err)
	}

	tr, ok := w.Transport.(*kafka.Transport)
	if !ok || tr.TLS == nil || tr.TLS.RootCAs == nil || tr.SASL == nil || tr.SASL.Name() != "SCRAM-SHA-512" {
		t.Fatalf("Transport = %+v, expected TLS with the CA pool and SCRAM-SHA-512", w.Transport)
	}

	if w.Addr.String() != "a:9094,b:9094" {
		t.Errorf("Addr = %q, expected both brokers", w.Addr.String())
	}

	r, err := cont.CreateConsumer("sec", "g", []string{"t"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	d := r.Config().Dialer
	if d == nil || d.TLS == nil || d.SASLMechanism == nil || d.SASLMechanism.Name() != "SCRAM-SHA-512" {
		t.Fatalf("Dialer = %+v, expected TLS and SCRAM-SHA-512", d)
	}

	if got := r.Config().Brokers; len(got) != 2 {
		t.Errorf("Brokers = %q", got)
	}
}

// Readers built by hand (customer-journey dispatchers) take the dialer straight from the config.
func TestDialerForHandBuiltReaders(t *testing.T) {
	plain := &ConnectionConfig{Address: "127.0.0.1:9092"}
	if d, err := plain.Dialer(); err != nil || d != nil {
		t.Errorf("plain Dialer() = %+v, %v; expected nil, nil", d, err)
	}

	d, err := secured(t).Dialer()
	if err != nil {
		t.Fatal(err)
	}

	if d == nil || d.TLS == nil || d.TLS.RootCAs == nil || d.SASLMechanism == nil || d.SASLMechanism.Name() != "SCRAM-SHA-512" {
		t.Fatalf("secured Dialer() = %+v, expected TLS with the CA pool and SCRAM-SHA-512", d)
	}

	bad := secured(t)
	bad.TLS.CAPEM = "not a pem"
	if _, err := bad.Dialer(); err == nil {
		t.Error("Dialer() with a broken CA returned no error")
	}
}

func TestValidateSecurity(t *testing.T) {
	cases := map[string]func(c *ConnectionConfig){
		"sasl without tls":          func(c *ConnectionConfig) { c.TLS = TLSConfig{} },
		"sasl without password":     func(c *ConnectionConfig) { c.SASL.Password = "" },
		"unknown mechanism":         func(c *ConnectionConfig) { c.SASL.Mechanism = "PLAIN" },
		"credentials, no mechanism": func(c *ConnectionConfig) { c.SASL.Mechanism = "" },
		"ca_pem with tls disabled":  func(c *ConnectionConfig) { c.TLS.Enabled = false; c.SASL = SASLConfig{} },
		"ca_pem is not PEM":         func(c *ConnectionConfig) { c.TLS.CAPEM = "garbage" },
	}

	if err := secured(t).Validate(); err != nil {
		t.Fatalf("secured config: %v", err)
	}

	for name, mutate := range cases {
		c := secured(t)
		mutate(c)

		if err := c.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, expected an error", name)
		}
	}
}

// TestSecuredRoundTrip runs against a real SASL_SSL listener when KAFKA_E2E_ADDRESS is set
// (KAFKA_E2E_CA_FILE, KAFKA_E2E_USER, KAFKA_E2E_PASSWORD, KAFKA_E2E_TOPIC alongside).
func TestSecuredRoundTrip(t *testing.T) {
	addr := os.Getenv("KAFKA_E2E_ADDRESS")
	if addr == "" {
		t.Skip("KAFKA_E2E_ADDRESS not set")
	}

	ca, err := os.ReadFile(os.Getenv("KAFKA_E2E_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}

	cfg := &ConnectionConfig{
		Address: addr, StartOffset: StartOffsetFirst,
		TLS: TLSConfig{Enabled: true, CAPEM: string(ca)},
		SASL: SASLConfig{
			Mechanism: SASLMechanismScramSHA512,
			Username:  os.Getenv("KAFKA_E2E_USER"), Password: os.Getenv("KAFKA_E2E_PASSWORD"),
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	cont := NewContainer()
	_ = cont.AddConnection("e2e", cfg)
	topic := os.Getenv("KAFKA_E2E_TOPIC")
	payload := "infra-e2e-" + time.Now().Format(time.RFC3339Nano)

	w, err := cont.CreateOrderedProducer("e2e")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	ctx := t.Context()
	if err := w.WriteMessages(ctx, kafka.Message{Topic: topic, Value: []byte(payload)}); err != nil {
		t.Fatalf("write over SASL_SSL: %v", err)
	}

	r, err := cont.CreateConsumer("e2e", "infra-e2e-"+payload, []string{topic})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	for {
		m, err := r.ReadMessage(ctx)
		if err != nil {
			t.Fatalf("read over SASL_SSL: %v", err)
		}

		if string(m.Value) == payload {
			return
		}
	}
}
