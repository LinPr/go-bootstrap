package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/plugin/kotel"
)

// EventBus is a Kafka producer and consumer instrumented with kotel.
//
// kotel is a hook set, not a wrapper: kgo.WithHooks attaches it to the client and
// every produce and fetch opens a span, records broker latency, and injects or
// extracts the propagator on the record headers. Application code keeps calling
// ProduceSync and PollFetches unchanged.
type EventBus struct {
	client *kgo.Client
	topic  string
}

// openKafka creates the instrumented client. Hooks must be set at construction;
// adding them afterwards does not attach them to requests already in flight, and
// a misconfigured hook set fails silently by simply producing no spans.
func openKafka(ctx context.Context, brokers []string, topic string) (*EventBus, error) {
	tracer := kotel.NewTracer(
		// ClientID and ConsumerGroup become messaging.* attributes. A real
		// service takes both from configuration.
		kotel.ClientID("example-server"),
		kotel.ConsumerGroup("example-orders"),
	)

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumerGroup("example-orders"),
		// A fresh group has no committed offset; start at the beginning so the
		// records this service produces are also the ones it consumes.
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.WithHooks(kotel.NewKotel(kotel.WithTracer(tracer)).Hooks()...),
	)
	if err != nil {
		return nil, fmt.Errorf("data: create kafka client: %w", err)
	}

	slog.InfoContext(ctx, "kafka client connected", "brokers", brokers, "topic", topic)
	return &EventBus{client: client, topic: topic}, nil
}

// Publish sends one order event. ProduceSync is what propagates the context into
// the record headers, which is how a consumer links its span back to this trace.
func (e *EventBus) Publish(ctx context.Context, key, value []byte) error {
	record := &kgo.Record{Topic: e.topic, Key: key, Value: value}
	if err := e.client.ProduceSync(ctx, record).FirstErr(); err != nil {
		return fmt.Errorf("data: publish to %s: %w", e.topic, err)
	}
	return nil
}

// Consume reads what is available until the context expires or max records have
// been seen, and returns the count. Per-record work uses r.Context, which the
// hook populated with the producer's trace parent; using the loop context
// instead is what breaks the producer→consumer link.
func (e *EventBus) Consume(ctx context.Context, max int) (int, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	seen := 0
	for seen < max {
		fetches := e.client.PollFetches(fetchCtx)
		if errs := fetches.Errors(); len(errs) > 0 {
			if errors.Is(errs[0].Err, context.DeadlineExceeded) {
				break
			}
			return seen, fmt.Errorf("data: poll %s: %w", e.topic, errs[0].Err)
		}
		if fetches.IsClientClosed() || fetchCtx.Err() != nil {
			break
		}
		if fetches.NumRecords() == 0 {
			break
		}

		fetches.EachRecord(func(r *kgo.Record) {
			// r.Context carries the producer's span; log with it, not with the
			// loop context, or the line loses the trace link.
			slog.InfoContext(r.Context, "kafka record consumed",
				"topic", r.Topic, "partition", r.Partition, "offset", r.Offset)
			seen++
		})
	}
	return seen, nil
}

// Close closes the client.
func (e *EventBus) Close() {
	e.client.Close()
}
