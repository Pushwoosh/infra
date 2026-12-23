package infraredis

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// The live tests run against Redis 8.x when REDIS_E2E_* is set; testdata/e2e.sh starts such servers in podman
// or docker and prints the variables.
func liveConfig(t *testing.T, addrVar string) *ConnectionConfig {
	t.Helper()

	addr := os.Getenv(addrVar)
	if addr == "" {
		t.Skip(addrVar + " not set")
	}

	noRetry := time.Duration(0)

	return &ConnectionConfig{
		Address:             addr,
		Username:            os.Getenv("REDIS_E2E_USER"),
		Password:            os.Getenv("REDIS_E2E_PASSWORD"),
		ConnectRetryTimeout: &noRetry,
	}
}

func withTLS(t *testing.T, c *ConnectionConfig) *ConnectionConfig {
	t.Helper()

	ca, err := os.ReadFile(os.Getenv("REDIS_E2E_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}

	c.TLS = TLSConfig{Enabled: true, CAPEM: string(ca), ServerName: os.Getenv("REDIS_E2E_SERVER_NAME")}

	return c
}

func connect(t *testing.T, c *ConnectionConfig) (redis.UniversalClient, error) {
	t.Helper()

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	cont := NewContainer()
	if err := cont.Connect("e2e", c); err != nil {
		return nil, err
	}

	conn := cont.Get("e2e")
	t.Cleanup(func() { _ = conn.Close() })

	return conn, nil
}

func roundTrip(t *testing.T, conn redis.UniversalClient, keys int) {
	t.Helper()

	ctx := t.Context()
	prefix := fmt.Sprintf("infra-e2e:%d:", time.Now().UnixNano())

	for i := range keys {
		key := fmt.Sprintf("%s%d", prefix, i)
		if err := conn.Set(ctx, key, i, time.Minute).Err(); err != nil {
			t.Fatalf("SET %s: %v", key, err)
		}

		if got, err := conn.Get(ctx, key).Int(); err != nil || got != i {
			t.Fatalf("GET %s = %d, %v", key, got, err)
		}
	}
}

func TestACLUserLive(t *testing.T) {
	c := liveConfig(t, "REDIS_E2E_ADDR")

	conn, err := connect(t, c)
	if err != nil {
		t.Fatal(err)
	}

	roundTrip(t, conn, 10)

	if who, err := conn.Do(t.Context(), "ACL", "WHOAMI").Text(); err != nil || who != c.Username {
		t.Fatalf("ACL WHOAMI = %q, %v; expected %q", who, err, c.Username)
	}
}

func TestWrongPasswordLive(t *testing.T) {
	c := liveConfig(t, "REDIS_E2E_ADDR")
	c.Password += "-wrong"

	if _, err := connect(t, c); err == nil || !strings.Contains(err.Error(), "WRONGPASS") {
		t.Fatalf("Connect() = %v, expected WRONGPASS", err)
	}
}

func TestTLSLive(t *testing.T) {
	conn, err := connect(t, withTLS(t, liveConfig(t, "REDIS_E2E_TLS_ADDR")))
	if err != nil {
		t.Fatal(err)
	}

	roundTrip(t, conn, 10)
}

func TestTLSRefusesForeignCALive(t *testing.T) {
	c := withTLS(t, liveConfig(t, "REDIS_E2E_TLS_ADDR"))
	c.TLS.CAPEM = testCAPEM(t)

	if _, err := connect(t, c); err == nil || !strings.Contains(err.Error(), "x509") {
		t.Fatalf("Connect() = %v, expected an x509 error", err)
	}
}

func TestTLSRefusesWrongServerNameLive(t *testing.T) {
	c := withTLS(t, liveConfig(t, "REDIS_E2E_TLS_ADDR"))
	c.TLS.ServerName = "not-" + c.TLS.ServerName

	if _, err := connect(t, c); err == nil || !strings.Contains(err.Error(), "x509") {
		t.Fatalf("Connect() = %v, expected an x509 error", err)
	}
}

// The client is given one node: it reaches the others through CLUSTER SLOTS, which hands out node IPs,
// so every hop is verified against server_name rather than the address dialled.
func TestClusterTLSLive(t *testing.T) {
	c := withTLS(t, liveConfig(t, "REDIS_E2E_CLUSTER_TLS_ADDR"))
	nodes := strings.Split(c.Address, ",")
	c.ClusterMode = true
	c.Address = nodes[0]

	conn, err := connect(t, c)
	if err != nil {
		t.Fatal(err)
	}

	cluster, ok := conn.(*redis.ClusterClient)
	if !ok {
		t.Fatalf("client = %T, expected *redis.ClusterClient", conn)
	}

	roundTrip(t, conn, 200)

	var masters, empty atomic.Int64
	err = cluster.ForEachMaster(t.Context(), func(ctx context.Context, node *redis.Client) error {
		masters.Add(1)
		n, err := node.DBSize(ctx).Result()
		if n == 0 {
			empty.Add(1)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if masters.Load() < 3 || empty.Load() > 0 {
		t.Fatalf("masters = %d, without keys = %d; expected keys on every one of at least 3", masters.Load(), empty.Load())
	}
}

// A TLS client must be redirected to a TLS port: Redis 8 does it, 7.0 hands out the plain one.
func TestClusterTLSRedirectLive(t *testing.T) {
	c := withTLS(t, liveConfig(t, "REDIS_E2E_CLUSTER_TLS_ADDR"))
	tlsPorts := map[string]bool{}
	for _, n := range strings.Split(c.Address, ",") {
		tlsPorts[n[strings.LastIndex(n, ":")+1:]] = true
	}

	c.Address = strings.Split(c.Address, ",")[0]

	conn, err := connect(t, c)
	if err != nil {
		t.Fatal(err)
	}

	for i := range 100 {
		err := conn.Get(t.Context(), fmt.Sprintf("infra-e2e-redirect:%d", i)).Err()
		if err == nil || err == redis.Nil {
			continue
		}

		f := strings.Fields(err.Error())
		if len(f) != 3 || f[0] != "MOVED" {
			t.Fatalf("GET: %v", err)
		}

		if port := f[2][strings.LastIndex(f[2], ":")+1:]; !tlsPorts[port] {
			t.Fatalf("redirected to %s, expected one of the TLS ports %v", f[2], tlsPorts)
		}

		return
	}

	t.Fatal("no MOVED in 100 keys: is it a cluster?")
}
