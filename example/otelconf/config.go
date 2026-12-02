// Package otelconf holds the observability schema shared by the example's
// server and client, and its mapping onto the library's Config.
//
// The library does not deserialize: bsotel.Config has no struct tags. The tags
// below belong to this service, and the loader here (yaml.v3) is only what the
// example happens to use — a real service keeps its own loader and reuses just
// the schema and the mapping in otel.go.
package otelconf

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the service configuration. Observability is a top-level section.
type Config struct {
	Observability struct {
		ServiceName    string `yaml:"service_name"`
		ServiceVersion string `yaml:"service_version"`
		Trace          struct {
			Enable        bool              `yaml:"enable"`
			Exporter      string            `yaml:"exporter"`
			RemoteAddr    string            `yaml:"remote_addr"`
			Headers       map[string]string `yaml:"headers"`
			Pretty        bool              `yaml:"pretty"`
			SamplingRatio float64           `yaml:"sampling_ratio"`
		} `yaml:"trace"`
		Metric struct {
			Enable               bool              `yaml:"enable"`
			Exporter             string            `yaml:"exporter"`
			RemoteAddr           string            `yaml:"remote_addr"`
			Headers              map[string]string `yaml:"headers"`
			Pretty               bool              `yaml:"pretty"`
			IntervalSeconds      int               `yaml:"interval_seconds"`
			EnableRuntimeMetrics bool              `yaml:"enable_runtime_metrics"`
			CardinalityLimit     int               `yaml:"cardinality_limit"`
		} `yaml:"metric"`
		Log struct {
			Enable              bool              `yaml:"enable"`
			Logger              string            `yaml:"logger"`
			Exporter            string            `yaml:"exporter"`
			Level               string            `yaml:"level"`
			RemoteAddr          string            `yaml:"remote_addr"`
			Headers             map[string]string `yaml:"headers"`
			Pretty              bool              `yaml:"pretty"`
			AttributeCountLimit int               `yaml:"attribute_count_limit"`
			// BaggageMembers are copied onto every log record. They are the
			// request headers this service's gateway sets; empty means none.
			BaggageMembers []string `yaml:"baggage_members"`
			Rotate         struct {
				Filename   string `yaml:"filename"`
				MaxMB      int    `yaml:"max_mb"`
				MaxDay     int    `yaml:"max_day"`
				MaxBackups int    `yaml:"max_backups"`
				LocalTime  bool   `yaml:"local_time"`
				Compress   bool   `yaml:"compress"`
			} `yaml:"rotate"`
		} `yaml:"log"`
	} `yaml:"observability"`

	// Data selects the backing stores the server opens. It is the server's own
	// section, not part of observability: the observability library knows
	// nothing about databases.
	Data struct {
		SQL struct {
			Enable bool   `yaml:"enable"`
			Driver string `yaml:"driver"` // sqlite | mysql
			DSN    string `yaml:"dsn"`
		} `yaml:"sql"`
		Redis struct {
			Enable   bool   `yaml:"enable"`
			Addr     string `yaml:"addr"`
			Password string `yaml:"password"`
			DB       int    `yaml:"db"`
		} `yaml:"redis"`
		Kafka struct {
			Enable  bool     `yaml:"enable"`
			Brokers []string `yaml:"brokers"`
			Topic   string   `yaml:"topic"`
		} `yaml:"kafka"`
		Mongo struct {
			Enable     bool   `yaml:"enable"`
			URI        string `yaml:"uri"`
			Database   string `yaml:"database"`
			Collection string `yaml:"collection"`
		} `yaml:"mongo"`
	} `yaml:"data"`
}

// Load reads and validates the file. The path is the only input: anything that
// needs a different configuration passes -config, so there is no environment
// override that could change what production reads.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return &cfg, nil
}

// Validate rejects what the library accepts silently: an empty service name
// becomes "go-bootstrap", an unknown exporter fails late with a generic error,
// and a logger other than slog installs nothing usable.
func (c *Config) Validate() error {
	o := &c.Observability
	if o.ServiceName == "" {
		return fmt.Errorf("observability.service_name is required")
	}
	if err := checkExporter("trace", o.Trace.Exporter, "stdout", "http", "grpc"); err != nil {
		return err
	}
	if err := checkExporter("metric", o.Metric.Exporter, "stdout", "http", "grpc"); err != nil {
		return err
	}
	if err := checkExporter("log", o.Log.Exporter,
		"stdout", "http", "grpc", "file", "file_json", "file_otlp_json"); err != nil {
		return err
	}
	if o.Log.Enable && o.Log.Logger != "slog" {
		return fmt.Errorf("observability.log.logger %q is not supported; use slog", o.Log.Logger)
	}
	return nil
}

func checkExporter(signal, value string, allowed ...string) error {
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}
	return fmt.Errorf("observability.%s.exporter %q is not supported", signal, value)
}
