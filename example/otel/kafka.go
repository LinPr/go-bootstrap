package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/plugin/kotel"
)

// kafkaTopic is created in the fake cluster before the client connects.
const kafkaTopic = "demo-events"

// runKafkaDemo instruments the franz-go client with kotel.
//
// kotel is a hook set, not a wrapper: kgo.WithHooks attaches it to the client
// and every produce and fetch then opens a span, records broker latency and
// injects or extracts the propagator on the record headers. Application code
// keeps calling Produce and PollFetches exactly as before.
//
// The demo runs against kfake, an in-process broker, so it needs no Docker and
// no Kafka. Point it at a real cluster by replacing the seed brokers with the
// service's own configuration; nothing else changes.
func runKafkaDemo(ctx context.Context) error {
	cluster, err := kfake.NewCluster(
		kfake.NumBrokers(1),
		kfake.SeedTopics(1, kafkaTopic),
		// Quiet: the fake broker logs every request otherwise, which buries the
		// telemetry this example is about.
		kfake.WithLogger(kfake.BasicLogger(discardWriter{}, kfake.LogLevelNone)),
	)
	if err != nil {
		return fmt.Errorf("start fake kafka: %w", err)
	}
	defer cluster.Close()

	tracer := kotel.NewTracer(
		// ClientID and ConsumerGroup end up as attributes; a real service takes
		// them from configuration, not from a literal.
		kotel.ClientID("demo-producer"),
		kotel.ConsumerGroup("demo-group"),
	)
	// The tracer's propagator defaults to the global one, so the record headers
	// carry traceparent and the consumer side joins the same trace.
	client, err := kgo.NewClient(
		kgo.SeedBrokers(cluster.ListenAddrs()...),
		// ConsumeTopics and ConsumerGroup are what the tracer turns into
		// messaging.* attributes; without a topic there is nothing to fetch.
		kgo.ConsumeTopics(kafkaTopic),
		kgo.ConsumerGroup("demo-group"),
		// A brand-new group has no committed offset, so start from the record
		// this demo produces a moment later.
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.WithHooks(kotel.NewKotel(kotel.WithTracer(tracer)).Hooks()...),
	)
	if err != nil {
		return fmt.Errorf("create kafka client: %w", err)
	}
	defer client.Close()

	// The context carries the span: produce and fetch read it to parent the
	// spans they create. Dropping it here would break the trace in two.
	produceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.ProduceSync(produceCtx, &kgo.Record{
		Topic: kafkaTopic,
		Key:   []byte("order-1"),
		Value: []byte(`{"order":"SO-1","total":42}`),
	}).FirstErr(); err != nil {
		return fmt.Errorf("produce: %w", err)
	}

	fetchCtx, cancelFetch := context.WithTimeout(ctx, 10*time.Second)
	defer cancelFetch()
	fetches := client.PollFetches(fetchCtx)
	if errs := fetches.Errors(); len(errs) > 0 {
		return fmt.Errorf("fetch: %w", errors.Join(errs[0].Err))
	}

	var seen int
	fetches.EachRecord(func(r *kgo.Record) { seen++ })

	slog.InfoContext(ctx, "kafka demo finished", "topic", kafkaTopic, "records", seen)
	return nil
}

// discardWriter swallows the fake broker's log output.
type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
