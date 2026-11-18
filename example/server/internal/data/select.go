package data

import (
	"context"

	"github.com/LinPr/go-bootstrap/example/server/internal/order"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// Selector is the subset of the server's configuration this package needs.
// Declaring it here rather than importing the config package keeps the data
// layer free of that dependency and makes the wiring testable.
type Selector struct {
	SQLDialector gorm.Dialector
	SQLDBName    string

	RedisAddr     string
	RedisPassword string
	RedisDB       int

	KafkaBrokers []string
	KafkaTopic   string

	MongoURI  string
	MongoDB   string
	MongoColl string
}

// Config converts a Selector into the Config Open expects.
func (s Selector) Config() Config {
	return Config{
		SQLDialector:  s.SQLDialector,
		SQLDBName:     s.SQLDBName,
		RedisAddr:     s.RedisAddr,
		RedisPassword: s.RedisPassword,
		RedisDB:       s.RedisDB,
		KafkaBrokers:  s.KafkaBrokers,
		KafkaTopic:    s.KafkaTopic,
		MongoURI:      s.MongoURI,
		MongoDB:       s.MongoDB,
		MongoColl:     s.MongoColl,
	}
}

// SQLiteDialector returns the in-process dialector the example uses by default.
// It lives here so the server does not have to import a driver it may not use.
func SQLiteDialector(dsn string) gorm.Dialector {
	if dsn == "" {
		dsn = "file::memory:?cache=shared"
	}
	return sqlite.Open(dsn)
}

// Names lists the stores that are open, for the startup log and /healthz.
func Names(s *Stores) []string {
	if s == nil {
		return nil
	}
	var out []string
	if s.SQL != nil {
		out = append(out, "sql")
	}
	if s.Cache != nil {
		out = append(out, "redis")
	}
	if s.Events != nil {
		out = append(out, "kafka")
	}
	if s.Docs != nil {
		out = append(out, "mongodb")
	}
	return out
}

// Repository picks the first store that is open and can act as the order
// repository, in a fixed order: SQL, then MongoDB, then the in-memory map. The
// choice is logged so a reader can tell what the server actually used.
//
// A real service picks one in main, not by probing: this helper exists so the
// example serves whatever the configuration enabled without branching at every
// handler.
func Repository(s *Stores, metrics *order.Metrics) order.Repository {
	if s != nil {
		if s.SQL != nil {
			return s.SQL
		}
		if s.Docs != nil {
			return &docsRepository{store: s.Docs}
		}
	}
	return order.NewMemory()
}

// Backend names the repository Repository selected, for the startup log.
func Backend(s *Stores) string {
	switch {
	case s != nil && s.SQL != nil:
		return "sql"
	case s != nil && s.Docs != nil:
		return "mongodb"
	default:
		return "memory"
	}
}

// docsRepository adapts MongoStore to order.Repository. MongoDB has no Count in
// this example's shape, so it reports zero; Get and Save are enough to show that
// the spans parent correctly.
type docsRepository struct {
	store *MongoStore
}

func (r *docsRepository) Get(ctx context.Context, id string) (order.Order, error) {
	var o order.Order
	if err := r.store.FindOne(ctx, map[string]any{"id": id}, &o); err != nil {
		return order.Order{}, err
	}
	return o, nil
}

func (r *docsRepository) Save(ctx context.Context, o order.Order) error {
	return r.store.Save(ctx, o)
}

func (r *docsRepository) Count(ctx context.Context) (int64, error) { return 0, nil }

func (r *docsRepository) Stream(ctx context.Context, id string, count int) (<-chan order.Order, error) {
	// Delegate to the in-memory streaming shape: the example's point is the
	// traced Read, not a real Mongo change stream.
	return order.NewMemory().Stream(ctx, id, count)
}
