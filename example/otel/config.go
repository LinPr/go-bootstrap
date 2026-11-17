package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	bsotel "github.com/LinPr/go-bootstrap/otel"
	"gopkg.in/yaml.v3"
)

// Config is the business-side configuration schema. It mirrors only the fields
// this service exposes, which is not the same thing as the SDK's struct: a real
// service keeps its own schema, validates its own values, and maps them across.
//
// Parsing straight into bsotel.Config does not work. Those structs carry json
// and yaml tags only on Rotate, so `service_name` and `sampling_ratio` silently
// decode to zero values — the service starts with the SDK's defaults and no
// error. Hence this struct, and the explicit mapping in toOtel.
type Config struct {
	Observability ObservabilityConfig `yaml:"observability"`
}

type ObservabilityConfig struct {
	ServiceName    string       `yaml:"service_name"`
	ServiceVersion string       `yaml:"service_version"`
	Trace          TraceConfig  `yaml:"trace"`
	Metric         MetricConfig `yaml:"metric"`
	Log            LogConfig    `yaml:"log"`
}

type TraceConfig struct {
	Enable        bool              `yaml:"enable"`
	Exporter      string            `yaml:"exporter"`
	RemoteAddr    string            `yaml:"remote_addr"`
	Headers       map[string]string `yaml:"headers"`
	Pretty        bool              `yaml:"pretty"`
	SamplingRatio float64           `yaml:"sampling_ratio"`
}

type MetricConfig struct {
	Enable               bool              `yaml:"enable"`
	Exporter             string            `yaml:"exporter"`
	RemoteAddr           string            `yaml:"remote_addr"`
	Headers              map[string]string `yaml:"headers"`
	Pretty               bool              `yaml:"pretty"`
	IntervalSeconds      int               `yaml:"interval_seconds"`
	EnableRuntimeMetrics bool              `yaml:"enable_runtime_metrics"`
	CardinalityLimit     int               `yaml:"cardinality_limit"`
}

type LogConfig struct {
	Enable              bool              `yaml:"enable"`
	Logger              string            `yaml:"logger"`
	Exporter            string            `yaml:"exporter"`
	Level               string            `yaml:"level"`
	RemoteAddr          string            `yaml:"remote_addr"`
	Headers             map[string]string `yaml:"headers"`
	Pretty              bool              `yaml:"pretty"`
	AttributeCountLimit int               `yaml:"attribute_count_limit"`
	Rotate              RotateConfig      `yaml:"rotate"`
}

// RotateConfig carries its own yaml tags because bsotel.Rotate's tags are
// `maxmb` / `maxday`, not `max_mb` / `max_day`.
type RotateConfig struct {
	Filename   string `yaml:"filename"`
	MaxMB      int    `yaml:"max_mb"`
	MaxDay     int    `yaml:"max_day"`
	MaxBackups int    `yaml:"max_backups"`
	LocalTime  bool   `yaml:"local_time"`
	Compress   bool   `yaml:"compress"`
}

// loadConfig reads the YAML file and validates what the SDK cannot.
func loadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return &cfg, nil
}

// validate rejects the failures that would otherwise be silent: an empty service
// name becomes `go-bootstrap`, and an unknown exporter is accepted by the struct
// but fails later with a less obvious message.
func (c *Config) validate() error {
	o := &c.Observability
	if o.ServiceName == "" {
		return fmt.Errorf("observability.service_name is required")
	}
	for name, exporter := range map[string]string{
		"trace":  o.Trace.Exporter,
		"metric": o.Metric.Exporter,
		"log":    o.Log.Exporter,
	} {
		if err := validateExporter(name, exporter); err != nil {
			return err
		}
	}
	if o.Log.Logger != "" && o.Log.Logger != "slog" && o.Log.Logger != "zap" {
		return fmt.Errorf("observability.log.logger %q installs nothing; use slog or zap", o.Log.Logger)
	}
	return nil
}

func validateExporter(signal, exporter string) error {
	allowed := map[string][]string{
		"trace":  {"stdout", "http", "grpc"},
		"metric": {"stdout", "http", "grpc"},
		"log":    {"stdout", "http", "grpc", "file", "file_json", "file_otlp_json"},
	}[signal]

	if slices.Contains(allowed, exporter) {
		return nil
	}
	return fmt.Errorf("observability.%s.exporter %q is not supported; use one of %s",
		signal, exporter, strings.Join(allowed, ", "))
}

// toOtel maps the business config onto the SDK struct. The wrapper type is
// bsotel.Config, unchanged: there is no Init layer in this service.
func (c *Config) toOtel() *bsotel.Config {
	o := &c.Observability
	cfg := bsotel.DefaultConfig()

	cfg.ServiceName = o.ServiceName
	cfg.ServiceVersion = o.ServiceVersion

	cfg.Trace.Enable = o.Trace.Enable
	cfg.Trace.Exporter = bsotel.ExporterType(o.Trace.Exporter)
	cfg.Trace.RemoteAddr = o.Trace.RemoteAddr
	cfg.Trace.Headers = o.Trace.Headers
	cfg.Trace.Pretty = o.Trace.Pretty
	cfg.Trace.SamplingRatio = o.Trace.SamplingRatio

	cfg.Metric.Enable = o.Metric.Enable
	cfg.Metric.Exporter = bsotel.ExporterType(o.Metric.Exporter)
	cfg.Metric.RemoteAddr = o.Metric.RemoteAddr
	cfg.Metric.Headers = o.Metric.Headers
	cfg.Metric.Pretty = o.Metric.Pretty
	cfg.Metric.IntervalSeconds = o.Metric.IntervalSeconds
	cfg.Metric.EnableRuntimeMetrics = o.Metric.EnableRuntimeMetrics
	cfg.Metric.CardinalityLimit = o.Metric.CardinalityLimit

	cfg.Log.Enable = o.Log.Enable
	cfg.Log.Logger = bsotel.LoggerType(o.Log.Logger)
	cfg.Log.Exporter = bsotel.ExporterType(o.Log.Exporter)
	cfg.Log.Level = o.Log.Level
	cfg.Log.RemoteAddr = o.Log.RemoteAddr
	cfg.Log.Headers = o.Log.Headers
	cfg.Log.Pretty = o.Log.Pretty
	cfg.Log.AttributeCountLimit = o.Log.AttributeCountLimit
	cfg.Log.Rotate = bsotel.Rotate{
		Filename:   o.Log.Rotate.Filename,
		MaxMB:      o.Log.Rotate.MaxMB,
		MaxDay:     o.Log.Rotate.MaxDay,
		MaxBackups: o.Log.Rotate.MaxBackups,
		LocalTime:  o.Log.Rotate.LocalTime,
		Compress:   o.Log.Rotate.Compress,
	}
	return cfg
}

// applyEndpointOverride lets the conformance harness point every signal at its
// OTLP listener without editing the file. It is the only environment variable
// this service reads; the SDK itself reads none for exporter addresses.
func (c *Config) applyEndpointOverride() {
	endpoint := os.Getenv("BS_OTEL_ENDPOINT")
	if endpoint == "" {
		return
	}
	o := &c.Observability
	o.Trace.Exporter, o.Trace.RemoteAddr = "grpc", endpoint
	o.Metric.Exporter, o.Metric.RemoteAddr = "grpc", endpoint
	o.Log.Exporter, o.Log.RemoteAddr = "grpc", endpoint
}
