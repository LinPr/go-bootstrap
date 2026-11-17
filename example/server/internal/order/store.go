// Package order is the demo domain: a tiny in-memory store the server exposes
// over HTTP and gRPC.
package order

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Order is the demo entity.
type Order struct {
	ID     string
	Number string
	Total  int64
}

// Store is an in-memory order store. A real service would put a repository
// interface here and back it with gorm, redis or mongo; the instrumentation
// recipes for those are in the skill's references.
type Store struct {
	mu     sync.RWMutex
	orders map[string]Order
}

// NewStore returns a store with one seeded order.
func NewStore() *Store {
	return &Store{orders: map[string]Order{
		"1": {ID: "1", Number: "SO-1", Total: 42},
		"2": {ID: "2", Number: "SO-2", Total: 99},
	}}
}

// Get returns one order. The ctx is taken even though nothing here blocks: a
// repository that does I/O needs it, and keeping the signature stable is what
// lets the instrumentation be added without touching call sites.
func (s *Store) Get(ctx context.Context, id string) (Order, error) {
	if err := ctx.Err(); err != nil {
		return Order{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	o, ok := s.orders[id]
	if !ok {
		return Order{}, fmt.Errorf("order %s not found", id)
	}
	return o, nil
}

// Stream yields up to count events for one order, one every few milliseconds,
// so the client sees a real stream rather than a single buffered response.
func (s *Store) Stream(ctx context.Context, id string, count int) (<-chan Order, error) {
	if _, err := s.Get(ctx, id); err != nil {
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
			s.mu.RLock()
			o := s.orders[id]
			s.mu.RUnlock()
			select {
			case <-ctx.Done():
				return
			case out <- o:
			}
		}
	}()
	return out, nil
}
