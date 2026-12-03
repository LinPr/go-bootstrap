# Recipe: kafka (franz-go)

`github.com/twmb/franz-go` exposes hooks. The instrumentation lives in
`github.com/twmb/franz-go/plugin/kotel`, which wraps the producer and consumer
in a `kgo.Hook` set: `WithHooks` is the only change to the client.

**Pick the version against the service's franz-go**:
`bash scripts/pick_version.sh github.com/twmb/franz-go/plugin/kotel github.com/twmb/franz-go`.
`v1.7.1` needs Go 1.25; the fallback pins are in `references/versions.md`. The API
below is the same in v1.6.0 and v1.7.1.

```bash
go doc github.com/twmb/franz-go/plugin/kotel
```

## Wire the hooks

```go
import (
    "github.com/twmb/franz-go/pkg/kgo"
    "github.com/twmb/franz-go/plugin/kotel"
)

tracer := kotel.NewTracer(
    kotel.ClientID(serviceName),
    kotel.ConsumerGroup(consumerGroup),
)
meter := kotel.NewMeter()

client, err := kgo.NewClient(
    kgo.SeedBrokers(brokers...),
    kgo.ConsumeTopics("orders"),
    kgo.ConsumerGroup(consumerGroup),
    kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
    kgo.WithHooks(kotel.NewKotel(
        kotel.WithTracer(tracer),
        kotel.WithMeter(meter),
    ).Hooks()...),
)
```

Producer and consumer share one client in some services and need separate ones in
others; the tracer is fine to share, and only `ConsumerGroup` differs between the
two roles. If a service both produces and consumes under different group names,
build two tracers.

`kgo.WithHooks` must be set at construction. Adding hooks afterwards does not
attach them to requests already in flight, and `kgo.NewClient` failures are
silent about hook misconfiguration — the spans just do not appear.

## Produce

```go
func (p *publisher) Publish(ctx context.Context, key, value []byte) error {
    record := &kgo.Record{Topic: "orders", Key: key, Value: value}
    return p.client.ProduceSync(ctx, record).FirstErr()
}
```

`ProduceSync` is what propagates the context into the message headers, which is
how the consumer links its span back to the producer's trace. `Produce` with a
callback works too — the hook still fires — but the callback runs on the
client's goroutine, so do not use it for request-scoped work.

## Consume

```go
func (c *consumer) Run(ctx context.Context) error {
    for {
        fetches := c.client.PollFetches(ctx)
        if err := fetches.Err(); err != nil {
            return err
        }
        fetches.EachRecord(func(r *kgo.Record) {
            // r.Context is the context that carries the producer's span.
            handle(r.Context, r)
        })
    }
}
```

`PollFetches(ctx)` takes the consumer's lifetime context — the one from the
service run loop, not a per-record one. Per-record work must use
`r.Context`, which the hook populates with the extracted trace parent; using the
loop context instead breaks the producer→consumer link that makes Kafka
tracing worth having.

## A consumer that never receives anything

If `PollFetches` blocks until its deadline and no spans appear, the client has no
subscription. `kgo.ConsumeTopics(...)` (or `ConsumePartitions`) is required, and a
fresh group with no committed offset also needs `kgo.ConsumeResetOffset`. This
looks like an instrumentation failure but is client configuration: the
instrumented client is working, the consumer just isn't assigned any partition.

## Attributes

`kotel` fills in the messaging semantic conventions from the record (topic,
partition, offset, group, client id). Custom per-message attributes go on the
record via `kotel.NewRecordCarrier(r)` in an injector you control; prefer that
over inventing attribute keys in the handler.

- `kotel.LinkSpans()` links the consume span to the produce span instead of
  parenting it. Use it when the consumer should start a fresh trace.
- `kotel.KeyFormatter(fn)` overrides how the record key becomes the
  `messaging.kafka.message.key` attribute — useful when the key is a binary id.
- `kotel.TracerPropagator(p)` must match the producer's propagator, otherwise
  extraction silently yields nothing.

## Verification

With a single producer and consumer against the same topic, the consumer span's
`trace_id` must equal the producer span's. If it differs, either the producer did
not use a context-bearing call or the consumer used the loop context for record
work.
