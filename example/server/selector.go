package main

import (
	"log/slog"

	"github.com/LinPr/go-bootstrap/example/otelconf"
	"github.com/LinPr/go-bootstrap/example/server/internal/data"
)

// selector converts the service configuration into the data layer's Selector.
// It lives in main because it is the wiring: which driver to open, and which
// database to name on spans, is the service's decision. The data package takes
// a dialector, not a driver name, so it never has to import one it may not use.
func selector(cfg *otelconf.Config) data.Selector {
	d := cfg.Data

	// Each store is opt-in by its own enable flag. A configured address with
	// enable=false must not be opened: the server would fail to start against a
	// database the operator deliberately left out.
	var s data.Selector

	if d.Redis.Enable {
		s.RedisAddr = d.Redis.Addr
		if s.RedisAddr == "" {
			s.RedisAddr = "127.0.0.1:6379"
		}
		s.RedisPassword = d.Redis.Password
		s.RedisDB = d.Redis.DB
	}
	if d.Kafka.Enable {
		s.KafkaBrokers = d.Kafka.Brokers
		s.KafkaTopic = d.Kafka.Topic
	}
	if d.Mongo.Enable {
		s.MongoURI = d.Mongo.URI
		s.MongoDB = d.Mongo.Database
		s.MongoColl = d.Mongo.Collection
	}

	if d.SQL.Enable {
		switch d.SQL.Driver {
		case "", "sqlite":
			s.SQLDialector = data.SQLiteDialector(d.SQL.DSN)
			s.SQLDBName = "sqlite"
		case "mysql":
			// A service that uses MySQL imports gorm.io/driver/mysql and passes
			// mysql.Open(dsn) here. The example does not carry that driver:
			// dragging one database driver into a demo is not worth the binary.
			slog.Warn("mysql driver is not linked into the example; falling back to sqlite",
				"driver", d.SQL.Driver)
			s.SQLDialector = data.SQLiteDialector("")
			s.SQLDBName = "sqlite"
		default:
			slog.Warn("unknown sql driver; falling back to sqlite", "driver", d.SQL.Driver)
			s.SQLDialector = data.SQLiteDialector("")
			s.SQLDBName = "sqlite"
		}
	}
	return s
}
