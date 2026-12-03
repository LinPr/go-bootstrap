package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/LinPr/go-bootstrap/example/server/internal/order"
	"go.opentelemetry.io/otel/attribute"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/plugin/opentelemetry/tracing"
)

// SQLStore is a gorm-backed repository, instrumented with gorm's own
// OpenTelemetry plugin (gorm.io/plugin/opentelemetry/tracing).
//
// The plugin hooks the callback chain, so every query, transaction and
// migration becomes a span without touching the call sites.
//
// The driver is supplied by the caller, not chosen here: which database a
// service uses is its own decision, and importing every driver into a shared
// package would drag all of them into the binary. The server passes
// sqlite.Open(dsn) in this example; a service passes postgres.Open or
// mysql.Open.
type SQLStore struct {
	db *gorm.DB
}

// OpenSQL opens the database through the caller's dialector and installs the
// tracing plugin.
func OpenSQL(ctx context.Context, dialector gorm.Dialector, dbName string) (*SQLStore, error) {
	db, err := gorm.Open(dialector, &gorm.Config{
		// gorm logs every query to stderr by default, which buries the OTel
		// output this example is about.
		Logger: logger.Discard,
	})
	if err != nil {
		return nil, fmt.Errorf("data: open database: %w", err)
	}

	// One plugin per handle. A second gorm.Open elsewhere is a separate handle
	// and stays uninstrumented.
	if err := db.Use(tracing.NewPlugin(
		// The plugin has no database-name option; the stable DB conventions
		// carry it as db.namespace.
		tracing.WithAttributes(attribute.String("db.namespace", dbName)),
		// Bound parameters are user data. Keep them out of spans unless a
		// reviewer has approved capturing them.
		tracing.WithoutQueryVariables(),
		// The plugin's pool metrics are named go.sql.connections_*, not the
		// db.client.connection.* the conventions define. Off unless the service
		// asked for them.
		tracing.WithoutMetrics(),
	)); err != nil {
		return nil, fmt.Errorf("data: install gorm tracing: %w", err)
	}

	if err := db.WithContext(ctx).AutoMigrate(&order.Order{}); err != nil {
		return nil, fmt.Errorf("data: migrate orders: %w", err)
	}

	store := &SQLStore{db: db}
	// AutoMigrate creates the table but leaves it empty, and the example's first
	// request reads order "1". Seeding here means Open returns a store that can
	// already serve, which is what the README's curl relies on.
	if err := store.Seed(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

// Get implements order.Repository. WithContext is what parents the span: the
// shared handle carries no request state, so every call attaches its own ctx.
func (s *SQLStore) Get(ctx context.Context, id string) (order.Order, error) {
	var o order.Order
	if err := s.db.WithContext(ctx).First(&o, "id = ?", id).Error; err != nil {
		return order.Order{}, fmt.Errorf("data: get order %s: %w", id, err)
	}
	return o, nil
}

// Save implements order.Repository.
func (s *SQLStore) Save(ctx context.Context, o order.Order) error {
	if err := s.db.WithContext(ctx).Save(&o).Error; err != nil {
		return fmt.Errorf("data: save order %s: %w", o.ID, err)
	}
	return nil
}

// Count implements order.Repository.
func (s *SQLStore) Count(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&order.Order{}).Count(&n).Error; err != nil {
		return 0, fmt.Errorf("data: count orders: %w", err)
	}
	return n, nil
}

// Stream implements order.Repository. SQL has no change feed here, so it reads
// the row once under the caller's ctx and paces the delivery; the point of the
// example is that the read is traced, not that the stream is real.
func (s *SQLStore) Stream(ctx context.Context, id string, count int) (<-chan order.Order, error) {
	o, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	out := make(chan order.Order, count)
	go func() {
		defer close(out)
		for i := 0; i < count; i++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Millisecond):
			}
			select {
			case <-ctx.Done():
				return
			case out <- o:
			}
		}
	}()
	return out, nil
}

// Seed inserts the demo rows once, inside a transaction. The transaction is its
// own span and the inserts nest under it, which is the case worth copying.
func (s *SQLStore) Seed(ctx context.Context) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, o := range []order.Order{
			{ID: "1", Number: "SO-1", Total: 42},
			{ID: "2", Number: "SO-2", Total: 99},
		} {
			var existing order.Order
			err := tx.Where("id = ?", o.ID).First(&existing).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				if err := tx.Create(&o).Error; err != nil {
					return err
				}
			case err != nil:
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("data: seed orders: %w", err)
	}
	slog.InfoContext(ctx, "sql store seeded")
	return nil
}

// Close closes the underlying pool.
func (s *SQLStore) Close() {
	sqlDB, err := s.db.DB()
	if err != nil {
		return
	}
	_ = sqlDB.Close()
}
