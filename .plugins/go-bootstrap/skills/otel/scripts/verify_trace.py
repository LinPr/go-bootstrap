#!/usr/bin/env python3
"""Assert that a captured stdout-exporter log contains a real, connected trace.

Usage:
    go run ./cmd/api > /tmp/otel-run.log 2>&1   # trigger one request, then stop
    python3 scripts/verify_trace.py /tmp/otel-run.log --require-server-span

Why this exists: the Phase 4 and Phase 5 gates used to say "look at the output and
confirm a trace_id is non-zero and the spans share a trace". That is not checkable,
so it becomes a claim. This script turns the same assertion into an exit code.

What it reads: whatever the stdout exporters wrote. Log records and spans are both
JSON objects; a span carries `SpanContext`/`Parent`, a log record carries `TraceID`.
The parser walks every JSON value in the file and ignores everything else, so log
lines printed before initialization or by other libraries do not break it.

What it can prove, and what it cannot. Every check here is about **one process**:
the ids are non-zero, the spans link across the wire, and every span this process
emitted is parented by a span this process emitted. That last rule needs no
knowledge of the call graph, so it holds for any topology — which is why one
command works on every service. The cost is that it also says nothing about the
topology: this script cannot tell you that a request should have produced both an
HTTP SERVER span and a gRPC one, and it cannot see a span that was never created.
A deleted SERVER span and a correctly parented one can produce the same `spans=`
count. Run `--require-server-span`, read `server_spans=` against the transports you
wired, and let a test that knows the service assert the rest.

Exit status:
    0  every requested assertion holds
    1  an assertion failed, or the file could not be read
"""

import argparse
import json
import sys
from collections import Counter

ZERO_TRACE = "0" * 32

# stdouttrace encodes SpanKind as the OTLP enum: 2 = server, 3 = client.
KIND_SERVER = 2
KIND_CLIENT = 3


def iter_json(text):
    """Yield every JSON object in text, outermost first."""
    decoder = json.JSONDecoder()
    pos = 0
    while True:
        start = text.find("{", pos)
        if start < 0:
            return
        try:
            obj, end = decoder.raw_decode(text, start)
        except ValueError:
            # Not the start of a JSON value (a lone brace in a message, say).
            pos = start + 1
            continue
        if isinstance(obj, dict):
            yield obj
        pos = end


def collect(text):
    spans = []
    log_traces = Counter()

    for obj in iter_json(text):
        if "SpanContext" in obj:
            ctx = obj.get("SpanContext") or {}
            parent = obj.get("Parent") or {}
            spans.append(
                {
                    "name": obj.get("Name") or "",
                    "trace": (ctx.get("TraceID") or "").lower(),
                    "span": (ctx.get("SpanID") or "").lower(),
                    "parent_trace": (parent.get("TraceID") or "").lower(),
                    "parent_span": (parent.get("SpanID") or "").lower(),
                    "kind": obj.get("SpanKind"),
                }
            )
            continue
        trace = obj.get("TraceID")
        if isinstance(trace, str):
            log_traces[trace.lower()] += 1

    return spans, log_traces


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("log", help="file holding the captured stdout exporter output")
    ap.add_argument(
        "--require-log",
        action="store_true",
        help="require at least one log record carrying a non-zero trace id",
    )
    ap.add_argument(
        "--require-server-span",
        action="store_true",
        help="require at least one server span with a non-zero trace id",
    )
    ap.add_argument(
        "--require-client-span",
        action="store_true",
        help="require a client span sharing a trace id with a server span",
    )
    ap.add_argument(
        "--require-parented",
        action="store_true",
        help="require every non-server span to hang off a span this process emitted, "
        "i.e. fail when a second Extract forked the trace",
    )
    ap.add_argument(
        "--min-spans",
        type=int,
        default=0,
        help="require at least this many spans in one trace",
    )
    args = ap.parse_args()

    try:
        with open(args.log, encoding="utf-8", errors="replace") as fh:
            text = fh.read()
    except OSError as exc:
        print(f"error=cannot read {args.log}: {exc}")
        return 1

    spans, log_traces = collect(text)

    live_spans = [s for s in spans if s["trace"] and s["trace"] != ZERO_TRACE]
    live_logs = {t: n for t, n in log_traces.items() if t and t != ZERO_TRACE}

    print(f"spans={len(spans)}")
    print(f"spans_with_trace={len(live_spans)}")
    print(f"logs={sum(log_traces.values())}")
    print(f"logs_with_trace={sum(live_logs.values())}")
    print(f"traces={len({s['trace'] for s in live_spans})}")

    if not live_spans and not live_logs:
        print("error=no telemetry carries a trace id")
        print("hint=the call site is not passing the request context, or the")
        print("hint=exporter captured only startup records")
        return 1

    by_trace = {}
    for span in live_spans:
        by_trace.setdefault(span["trace"], []).append(span)

    # A span is linked when its parent is another span in the same trace. A remote
    # parent has the same trace id but a span id this process never emitted.
    linked = 0
    for trace, group in by_trace.items():
        ids = {s["span"] for s in group}
        for span in group:
            same_trace = span["parent_trace"] in ("", trace)
            if same_trace and span["parent_span"] and span["parent_span"] != "0" * 16:
                linked += 1
                continue
            if span["parent_span"] in ids:
                linked += 1
    print(f"linked_spans={linked}")

    server_traces = {
        s["trace"] for s in live_spans if s["kind"] == KIND_SERVER
    }
    client_traces = {
        s["trace"] for s in live_spans if s["kind"] == KIND_CLIENT
    }
    print(f"server_spans={sum(1 for s in live_spans if s['kind'] == KIND_SERVER)}")
    print(f"client_spans={sum(1 for s in live_spans if s['kind'] == KIND_CLIENT)}")
    print(f"shared_server_client_traces={len(server_traces & client_traces)}")

    # A forked trace: a span *this process emitted* ends up parented by the inbound
    # remote span, because something extracted traceparent a second time after the
    # SERVER span already existed. The upstream process is not in this capture, so
    # its span id is absent from the file while every span this process created is
    # present — that is the whole test. A SERVER span with an absent parent is
    # normal (that is the one legitimate parse), so it is exempt.
    forked = []
    for trace, group in by_trace.items():
        if not any(s["kind"] == KIND_SERVER for s in group):
            continue
        ids = {s["span"] for s in group}
        for span in group:
            if span["kind"] == KIND_SERVER:
                continue
            parent = span["parent_span"]
            if not parent or parent == "0" * 16 or parent in ids:
                continue
            forked.append(span)
    print(f"forked_spans={len(forked)}")

    if args.require_log and not live_logs:
        print("error=no log record carries a non-zero trace id")
        print("hint=use slog.InfoContext(ctx, ...) / zapsugar.Infow(ctx, ...)")
        return 1

    if args.require_server_span and not server_traces:
        print("error=no server span carries a non-zero trace id")
        print("hint=the server middleware is missing or runs outside the trace")
        return 1

    if args.require_client_span and not (server_traces & client_traces):
        print("error=no client span shares a trace with a server span")
        print("hint=an outbound call dropped the context, so it started a new trace")
        return 1

    if args.require_parented and forked:
        for span in forked[:5]:
            print(
                f"error=span {span['name']!r} hangs off {span['parent_span']}, "
                "a span this process never emitted, while its trace has a server span"
            )
        print("hint=a second Extract replaced the SERVER span with the inbound remote one,")
        print("hint=so every span below it became a sibling of the SERVER span")
        print('hint=read references/context.md, "One Extract per process"')
        return 1

    if args.min_spans:
        widest = max((len(g) for g in by_trace.values()), default=0)
        print(f"largest_trace_spans={widest}")
        if widest < args.min_spans:
            print(f"error=no trace has {args.min_spans} spans")
            return 1

    print("ok=1")
    return 0


if __name__ == "__main__":
    sys.exit(main())
