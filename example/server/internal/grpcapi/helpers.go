package grpcapi

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
)

func now() time.Time { return time.Now() }

func attrString(k, v string) attribute.KeyValue { return attribute.String(k, v) }
