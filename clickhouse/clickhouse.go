package infraclickhouse

import (
	"database/sql"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/dlmiddlecote/sqlstats"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
)

// Container is a simple container for holding named clickhouse connections.
type Container struct {
	mu         *sync.RWMutex
	cfg        map[string]ConnectionConfig
	conns      map[string]*sql.DB
	collectors map[string]*sqlstats.StatsCollector
}

func NewContainer() *Container {
	return &Container{
		mu:         &sync.RWMutex{},
		cfg:        make(map[string]ConnectionConfig),
		conns:      make(map[string]*sql.DB),
		collectors: make(map[string]*sqlstats.StatsCollector),
	}
}

// Connect creates a new named clickhouse connection
func (cont *Container) Connect(name string, cfg *ConnectionConfig) error {
	conn, err := open(cfg)
	if err != nil {
		return err
	}

	err = conn.Ping()
	if err != nil {
		return errors.Wrapf(err, "conn.Ping")
	}

	if cfg.MaxConnections <= 0 {
		cfg.MaxConnections = 10
	}
	conn.SetMaxOpenConns(cfg.MaxConnections)

	if cfg.MaxIdleConnections <= 0 {
		cfg.MaxIdleConnections = 4
	}
	conn.SetMaxIdleConns(cfg.MaxIdleConnections)

	if cfg.MaxConnectionLifetime <= 0 {
		cfg.MaxConnectionLifetime = 1 * time.Hour
	}
	conn.SetConnMaxLifetime(cfg.MaxConnectionLifetime)

	if cfg.MaxConnectionIdleTime <= 0 {
		cfg.MaxConnectionIdleTime = 10 * time.Second
	}
	conn.SetConnMaxIdleTime(cfg.MaxConnectionIdleTime)

	if collector := cont.GetCollector(name); collector != nil {
		prometheus.Unregister(collector)
	}
	collector := sqlstats.NewStatsCollector(name, conn)
	prometheus.MustRegister(collector)

	cont.mu.Lock()
	defer cont.mu.Unlock()

	cont.conns[name] = conn
	cont.cfg[name] = *cfg
	cont.collectors[name] = collector

	return nil
}

// open keeps the plain path exactly as before (sql.Open with the DSN); with TLS on the DSN is parsed into options
// so a custom CA pool can be set, which the DSN cannot carry.
func open(cfg *ConnectionConfig) (*sql.DB, error) {
	tlsCfg, err := cfg.tlsConfig()
	if err != nil {
		return nil, err
	}

	if tlsCfg == nil {
		conn, err := sql.Open("clickhouse", cfg.GetConnectionDSN())
		return conn, errors.Wrapf(err, "sql.Open")
	}

	opts, err := clickhouse.ParseDSN(cfg.GetConnectionDSN())
	if err != nil {
		return nil, errors.Wrap(err, "clickhouse.ParseDSN")
	}

	opts.TLS = tlsCfg

	return clickhouse.OpenDB(opts), nil
}

// Get gets connection from a container
func (cont *Container) Get(name string) *sql.DB {
	cont.mu.RLock()
	defer cont.mu.RUnlock()

	return cont.conns[name]
}

// GetCollector gets metrics collector from a container
func (cont *Container) GetCollector(name string) *sqlstats.StatsCollector {
	cont.mu.RLock()
	defer cont.mu.RUnlock()

	return cont.collectors[name]
}
