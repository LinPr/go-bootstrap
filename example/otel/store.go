package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/glebarez/sqlite"
	"github.com/uptrace/opentelemetry-go-extra/otelgorm"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// order is the demo table. The gorm plugin does not inspect the schema, so any
// model works.
type order struct {
	ID     uint   `gorm:"primarykey"`
	Number string `gorm:"uniqueIndex"`
	Total  int
}

// runGormDemo wires gorm to OpenTelemetry with otelgorm.
//
// otelgorm is a GORM plugin: it hooks into the callback chain, so every
// operation issued through *gorm.DB becomes a span without touching the call
// sites. The driver stays whatever the service already uses; sqlite is used
// here only because it is pure Go and needs no external server.
//
// Two things make the difference between "spans exist" and "spans are useful":
//
//   - use WithContext(ctx) on every query, so the span parents onto the caller's
//     span and the trace stays connected;
//   - the plugin reads db name and system from the dialector, so configure the
//     DSN through configuration rather than a literal.
func runGormDemo(ctx context.Context) error {
	// file::memory: with cache=shared keeps the database alive across the pool.
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{
		// gorm logs to stderr by default, which would bury the OTel output.
		Logger: logger.Discard,
	})
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}

	if err := db.Use(otelgorm.NewPlugin(
		otelgorm.WithDBName("demo"),
		// Query variables are user data; keep them out of spans by default and
		// opt in per service when the policy allows it.
		otelgorm.WithoutQueryVariables(),
	)); err != nil {
		return fmt.Errorf("install otelgorm: %w", err)
	}

	if err := db.WithContext(ctx).AutoMigrate(&order{}); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	// A transaction is the interesting case: the plugin reports it as its own
	// span, and the statements inside become children of it.
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&order{Number: "SO-1", Total: 42}).Error; err != nil {
			return err
		}
		var found order
		if err := tx.Where("number = ?", "SO-1").First(&found).Error; err != nil {
			return err
		}
		return tx.Model(&found).Update("total", found.Total+1).Error
	})
	if err != nil {
		return fmt.Errorf("transaction: %w", err)
	}

	var count int64
	if err := db.WithContext(ctx).Model(&order{}).Count(&count).Error; err != nil {
		return fmt.Errorf("count: %w", err)
	}

	slog.InfoContext(ctx, "gorm demo finished", "orders", count)
	return nil
}

// errSkipped marks a demo that needs an external server the environment does
// not provide. It is reported, not treated as a failure.
var errSkipped = errors.New("skipped")
