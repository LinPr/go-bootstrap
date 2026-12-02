package data

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// Config selects which stores to open. A zero value opens nothing, so the server
// keeps the in-memory repository and still serves.
type Config struct {
	// SQLDialector is the database driver the server already imports, for
	// example sqlite.Open(dsn) or mysql.Open(dsn). Nil disables the SQL store.
	// The driver belongs to the caller: this package must not choose one.
	SQLDialector gorm.Dialector
	// SQLDBName is reported as db.name on every span.
	SQLDBName string

	// RedisAddr is host:port. Empty disables the cache.
	RedisAddr     string
	RedisPassword string
	RedisDB       int

	// KafkaBrokers is the seed broker list. Empty disables the event bus.
	KafkaBrokers []string
	KafkaTopic   string

	// MongoURI is the connection string. Empty skips MongoDB.
	MongoURI  string
	MongoDB   string
	MongoColl string
}

// Open returns the stores the configuration enables and reports every failure it
// hit, rather than stopping at the first: a service that misconfigures Redis and
// MongoDB in one edit should see both.
func Open(ctx context.Context, cfg Config) (*Stores, error) {
	s := &Stores{}
	var errs []error

	if cfg.SQLDialector != nil {
		sql, err := OpenSQL(ctx, cfg.SQLDialector, cfg.SQLDBName)
		if err != nil {
			errs = append(errs, err)
		} else {
			s.SQL = sql
		}
	}
	if cfg.RedisAddr != "" {
		cache, err := openRedis(ctx, cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
		if err != nil {
			errs = append(errs, err)
		} else {
			s.Cache = cache
		}
	}
	if len(cfg.KafkaBrokers) > 0 && cfg.KafkaTopic != "" {
		events, err := openKafka(ctx, cfg.KafkaBrokers, cfg.KafkaTopic)
		if err != nil {
			errs = append(errs, err)
		} else {
			s.Events = events
		}
	}
	if cfg.MongoURI != "" {
		docs, err := openMongo(ctx, cfg.MongoURI, cfg.MongoDB, cfg.MongoColl)
		if err != nil {
			errs = append(errs, err)
		} else {
			s.Docs = docs
		}
	}

	if err := errors.Join(errs...); err != nil {
		// Close whatever did open before reporting; a half-open set leaks
		// connections until the process exits.
		s.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return s, nil
}

// Stores groups the open clients. A nil field means that store is disabled.
type Stores struct {
	SQL    *SQLStore
	Cache  *Cache
	Events *EventBus
	Docs   *MongoStore
}

// Close releases every open client. Pass a context that is not already
// cancelled: a detached close with a cancelled parent fails silently.
func (s *Stores) Close(ctx context.Context) {
	if s == nil {
		return
	}
	if s.SQL != nil {
		s.SQL.Close()
	}
	if s.Cache != nil {
		s.Cache.Close()
	}
	if s.Events != nil {
		s.Events.Close()
	}
	if s.Docs != nil {
		s.Docs.Close(ctx)
	}
}
