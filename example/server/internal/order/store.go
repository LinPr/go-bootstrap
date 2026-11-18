// Package order is the demo domain: the order model and the repository the
// handlers depend on.
package order

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Order is the demo entity.
type Order struct {
	ID     string `gorm:"primaryKey" json:"id"`
	Number string `gorm:"uniqueIndex" json:"number"`
	Total  int64  `json:"total"`
}

// Repository is the persistence boundary. The handlers depend on this, not on a
// concrete store, so the backing implementation can be gorm, redis, mongo or an
// in-memory map without touching them.
//
// Every method takes ctx first: that is what parents the span the storage
// instrumentation creates. A repository that drops ctx produces a new trace per
// query, which looks like working telemetry until you try to correlate it.
type Repository interface {
	Get(ctx context.Context, id string) (Order, error)
	Save(ctx context.Context, o Order) error
	Count(ctx context.Context) (int64, error)
	// Stream yields up to count copies of one order for the server-streaming
	// RPC. Implementations may simulate the pacing; a real one would subscribe
	// to a change feed.
	Stream(ctx context.Context, id string, count int) (<-chan Order, error)
}

// Memory is an in-process Repository. The example starts here and swaps in the
// instrumented data stores when config.yaml enables them.
type Memory struct {
	mu     sync.RWMutex
	orders map[string]Order
}

// NewMemory returns a Memory with two seeded orders.
func NewMemory() *Memory {
	return &Memory{orders: map[string]Order{
		"1": {ID: "1", Number: "SO-1", Total: 42},
		"2": {ID: "2", Number: "SO-2", Total: 99},
	}}
}

// Get returns one order.
func (m *Memory) Get(ctx context.Context, id string) (Order, error) {
	if err := ctx.Err(); err != nil {
		return Order{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	o, ok := m.orders[id]
	if !ok {
		return Order{}, fmt.Errorf("order %s not found", id)
	}
	return o, nil
}

// Save stores one order.
func (m *Memory) Save(ctx context.Context, o Order) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.orders[o.ID] = o
	return nil
}

// Count returns the number of orders.
func (m *Memory) Count(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return int64(len(m.orders)), nil
}

// Stream yields up to count copies of one order, one every few milliseconds, so
// the client sees a real stream rather than a single buffered response.
func (m *Memory) Stream(ctx context.Context, id string, count int) (<-chan Order, error) {
	o, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	out := make(chan Order, count)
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
