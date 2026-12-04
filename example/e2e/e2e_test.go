//go:build e2e

// Package e2e drives the paired server and client and asserts the telemetry
// they emit. It is the executable form of the skill's Phase 4 and Phase 5
// gates: instead of reading stdout by eye, it captures both processes and
// checks the trace structure.
//
// Run it:
//
//	cd example && go test -tags e2e ./e2e/ -v
//
// It builds nothing itself: the test starts `go run ./server` and `go run
// ./client` so the wiring under test is exactly what a user runs.
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// run starts a command, captures its combined output, and returns a handle.
// Both binaries read config.yaml from the example module root.
type proc struct {
	cmd     *exec.Cmd
	out     *syncBuffer
	done    chan struct{} // closed when the process exits
	waitErr error
	cancel  context.CancelFunc
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func exampleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Dir(dir) // e2e -> example
}

func start(t *testing.T, dir string, args ...string) *proc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "go", append([]string{"run"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")

	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start %v: %v", args, err)
	}
	// done is closed rather than sent on: several helpers wait for the exit, and
	// a buffered channel lets exactly one of them observe it.
	p := &proc{cmd: cmd, out: out, done: make(chan struct{}), cancel: cancel}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-p.done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
		}
	})
	return p
}

// waitExit waits for the process to exit on its own, so its deferred shutdown
// runs and flushes the batch processors. Killing it would lose the last batch.
func (p *proc) waitExit(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-p.done:
		if p.waitErr != nil {
			t.Fatalf("process exited with error: %v\noutput:\n%s", p.waitErr, p.out.String())
		}
	case <-time.After(timeout):
		p.cancel()
		t.Fatalf("process did not exit within %s\noutput:\n%s", timeout, p.out.String())
	}
}

// firstCapture returns the first capture group of a match, or the whole match
// when the pattern has none. Extra patterns like `client=done` are written
// without a group, so indexing m[1] blindly panics.
func firstCapture(m []string) string {
	if len(m) > 1 {
		return m[1]
	}
	return m[0]
}

// waitForLine blocks until the output contains a line matching re, or fails.
//
// The output is re-checked when the process exits: the client prints its final
// line and exits immediately, so the line and the exit can arrive between two
// poll iterations. Failing on the exit without looking again turns a successful
// run into a flake.
func (p *proc) waitForLine(t *testing.T, re *regexp.Regexp, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if m := re.FindStringSubmatch(p.out.String()); m != nil {
			return firstCapture(m)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s\noutput:\n%s", re, p.out.String())
		}
		select {
		case err := <-p.done:
			if m := re.FindStringSubmatch(p.out.String()); m != nil {
				return firstCapture(m)
			}
			t.Fatalf("process exited before matching %s: %v\noutput:\n%s", re, err, p.out.String())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// TestPairedExample is the end-to-end assertion: one HTTP request produces a
// trace that spans the client, the HTTP server, the gRPC client and the gRPC
// server, and the log records produced inside those handlers carry the same
// trace id.
func TestPairedExample(t *testing.T) {
	root := exampleRoot(t)

	// Point both binaries at a config that writes telemetry to stdout, which is
	// what this test parses. The shipped config.yaml uses stdout as well; a
	// generated file passed with -config keeps the test independent of it.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(testConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	server := start(t, root, "./server", "-http", "127.0.0.1:0", "-grpc", "127.0.0.1:0", "-config", cfgPath)
	httpAddr := server.waitForLine(t, regexp.MustCompile(`http_addr=(\S+)`), 90*time.Second)
	grpcAddr := server.waitForLine(t, regexp.MustCompile(`grpc_addr=(\S+)`), 30*time.Second)

	client := start(t, root, "./client", "-http", httpAddr, "-grpc", grpcAddr, "-config", cfgPath)
	// The client prints its final line and exits; waitForLine tolerates the exit
	// arriving first, and waitExit collects the exit status.
	client.waitForLine(t, regexp.MustCompile(`client=done`), 120*time.Second)
	client.waitExit(t, 30*time.Second)

	// The server is still running, so its span processor may not have exported
	// the request's spans yet; assertTraceConnected polls for them.
	clientOut := assertTraceConnected(t, "client", client)
	serverOut := assertTraceConnected(t, "server", server)
	assertSameTrace(t, clientOut, serverOut)
	assertBaggageOnLogs(t, serverOut)

	// Sharing a trace id is not enough: every process can extract traceparent a
	// second time and still export spans under that id. These assert the shape.
	assertServerSpansPerTransport(t, serverOut)
	assertNoForkedSpans(t, serverOut)
}

// TestHTTPBaggageFromHeader proves the server promotes a plain header into
// baggage on the HTTP path, the way the gRPC interceptors already do.
//
// The request deliberately carries x-request-id and nothing else: no `baggage`
// header and no traceparent. If the promotion were missing, the handler would
// read an empty member and echo back an empty request_id, which is what the
// assertion catches. Sending the header as well as the baggage header — as the
// demo client does — would pass either way and prove nothing.
func TestHTTPBaggageFromHeader(t *testing.T) {
	root := exampleRoot(t)

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(testConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	server := start(t, root, "./server", "-http", "127.0.0.1:0", "-grpc", "127.0.0.1:0", "-config", cfgPath)
	httpAddr := server.waitForLine(t, regexp.MustCompile(`http_addr=(\S+)`), 90*time.Second)
	server.waitForLine(t, regexp.MustCompile(`grpc_addr=(\S+)`), 30*time.Second)

	req, err := http.NewRequest(http.MethodGet, "http://"+httpAddr+"/orders/1", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("x-request-id", "header-only-1")
	if req.Header.Get("baggage") != "" {
		t.Fatal("the request must not carry a baggage header")
	}

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("http request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %s", resp.Status)
	}

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode body: %v", err)
	}

	// The handler echoes the member it read from the context. A value here means
	// WithBaggage promoted the header; an empty one means it did not.
	if got := out["request_id"]; got != "header-only-1" {
		t.Fatalf("request_id = %v, want %q — the header was not promoted to baggage", got, "header-only-1")
	}
}

// TestSQLRepository is the counterpart to the shipped config.yaml, which enables
// data.sql while the config above leaves it disabled.
//
// The server must be ready to serve without any seeding step: a store that opens
// successfully but returns "record not found" on the request every reader tries
// first is a bug the rest of the suite cannot see, because every other case runs
// on the in-memory repository. Asserting on the client's exit status is enough —
// callHTTP, callGRPC and watchOrders all fail on a non-OK response.
func TestSQLRepository(t *testing.T) {
	root := exampleRoot(t)

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(testConfig+sqlDataConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	server := start(t, root, "./server", "-http", "127.0.0.1:0", "-grpc", "127.0.0.1:0", "-config", cfgPath)
	httpAddr := server.waitForLine(t, regexp.MustCompile(`http_addr=(\S+)`), 90*time.Second)
	grpcAddr := server.waitForLine(t, regexp.MustCompile(`grpc_addr=(\S+)`), 30*time.Second)

	// The server logs the repository it selected. Asserting on "sql" rather than
	// on "backing" alone catches a store that failed to open and fell back to
	// memory, which would make the assertions below pass without touching sqlite.
	waitForSubstring(t, server, `"backing"`, 30*time.Second)
	if out := server.out.String(); !strings.Contains(out, `"Value":"sql"`) {
		t.Fatalf("server did not select the sql repository\n%s", truncate(out))
	}

	client := start(t, root, "./client", "-http", httpAddr, "-grpc", grpcAddr, "-config", cfgPath)
	client.waitForLine(t, regexp.MustCompile(`client=done`), 120*time.Second)
	// A non-OK response makes every client call return an error, which makes the
	// process exit non-zero; waitExit reports it together with the output.
	client.waitExit(t, 30*time.Second)

	assertChildSpanFrom(t, server, gormTracingScope)
}

// gormTracingScope is the instrumentation scope of gorm's own OpenTelemetry
// plugin (gorm.io/plugin/opentelemetry/tracing).
const gormTracingScope = "gorm.io/plugin/opentelemetry"

// assertChildSpanFrom waits for a span from the given instrumentation scope that
// has a parent. The startup migration and seed also emit gorm spans, but as
// roots; only a query issued with the request ctx (db.WithContext(ctx)) is
// parented, so this is what proves the plugin joins the request's trace.
func assertChildSpanFrom(t *testing.T, p *proc, scope string) {
	t.Helper()
	zero := strings.Repeat("0", 16)
	deadline := time.Now().Add(30 * time.Second)
	for {
		roots := 0
		scanner := bufio.NewScanner(strings.NewReader(p.out.String()))
		scanner.Buffer(make([]byte, 0, 1<<20), 1<<22)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.Contains(line, scope) {
				continue
			}
			var span struct {
				Name                 string
				Parent               struct{ SpanID string }
				InstrumentationScope struct{ Name string }
			}
			if json.Unmarshal([]byte(line), &span) != nil || span.InstrumentationScope.Name != scope {
				continue
			}
			if span.Parent.SpanID != "" && span.Parent.SpanID != zero {
				return
			}
			roots++
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s span with a parent (%d root spans from it): the query did not carry the request ctx\n%s",
				scope, roots, truncate(p.out.String()))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// sqlDataConfig enables the sqlite store, matching config.yaml's data section.
// The DSN names a shared in-memory database so the server's goroutines see the
// same one.
const sqlDataConfig = `
data:
  sql:
    enable: true
    driver: sqlite
    dsn: "file::memory:?cache=shared"
`

// testConfig is stdout-only so both processes can be parsed from their output.
const testConfig = `
observability:
  service_name: example-e2e
  service_version: 0.0.1
  trace:
    enable: true
    exporter: stdout
    pretty: false
    sampling_ratio: 1.0
  metric:
    enable: true
    exporter: stdout
    pretty: false
    interval_seconds: 1
    enable_runtime_metrics: false
  log:
    enable: true
    logger: slog
    exporter: stdout
    level: debug
    pretty: false
`

// traceIDs returns the non-zero trace ids in the captured output, and the log
// trace ids separately.
func traceIDs(out string) (spans, logs map[string]int) {
	spans = map[string]int{}
	logs = map[string]int{}

	zero := strings.Repeat("0", 32)
	spanRe := regexp.MustCompile(`"TraceID":"([0-9a-f]{32})"`)
	logRe := regexp.MustCompile(`"TraceID":\s*"([0-9a-f]{32})"`)

	scanner := bufio.NewScanner(strings.NewReader(out))
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, `"SpanContext"`) || strings.Contains(line, `"Parent"`) {
			for _, m := range spanRe.FindAllStringSubmatch(line, -1) {
				if m[1] != zero {
					spans[m[1]]++
				}
			}
			continue
		}
		for _, m := range logRe.FindAllStringSubmatch(line, -1) {
			if m[1] != zero {
				logs[m[1]]++
			}
		}
	}
	return spans, logs
}

// assertTraceConnected waits for the captured output to contain both spans and
// trace-linked log records, then returns that snapshot.
//
// It polls because the trace provider batches: this repo flushes at most once a
// second, so a server that is still serving has not necessarily exported the
// spans from the request under test when the client has already exited. A sleep
// in the client would paper over that once; waiting on the actual output is what
// makes the assertion stable wherever it is copied to.
func assertTraceConnected(t *testing.T, who string, p *proc) string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		out := p.out.String()
		spans, logs := traceIDs(out)
		if len(spans) > 0 && len(logs) > 0 {
			return out
		}
		if time.Now().After(deadline) {
			if len(spans) == 0 {
				t.Fatalf("%s: no span carries a non-zero trace id\n%s", who, truncate(out))
			}
			t.Fatalf("%s: no log record carries a non-zero trace id\n%s", who, truncate(out))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitForSubstring blocks until the captured output contains substr.
func waitForSubstring(t *testing.T, p *proc, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if strings.Contains(p.out.String(), substr) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q\n%s", substr, truncate(p.out.String()))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// assertSameTrace fails when the client and server do not share a trace id.
// Sharing one proves traceparent crossed the wire in both transports.
func assertSameTrace(t *testing.T, clientOut, serverOut string) {
	t.Helper()
	clientSpans, _ := traceIDs(clientOut)
	serverSpans, _ := traceIDs(serverOut)

	for id := range clientSpans {
		if serverSpans[id] > 0 {
			return
		}
	}
	t.Fatalf("client and server share no trace id\nclient:\n%s\nserver:\n%s",
		truncate(clientOut), truncate(serverOut))
}

// assertBaggageOnLogs fails when the configured baggage member never appears on
// a log record in the server output. The client sends x-request-id; the gRPC
// interceptor promotes it to baggage; slogbaggage copies it onto the record.
func assertBaggageOnLogs(t *testing.T, serverOut string) {
	t.Helper()
	if !strings.Contains(serverOut, `"x-request-id"`) {
		t.Fatalf("no log record carries x-request-id; baggage promotion or the handler is missing\n%s",
			truncate(serverOut))
	}
}

// otelSpan is the part of the stdouttrace JSON these assertions read. It is a
// separate type from the one in assertChildSpanFrom on purpose: that one decodes
// gorm spans only, and folding the two together would hide a field rename behind
// a shared struct.
type otelSpan struct {
	Name        string
	SpanContext struct {
		TraceID string
		SpanID  string
	}
	Parent struct {
		TraceID string
		SpanID  string
	}
	SpanKind             int
	InstrumentationScope struct{ Name string }
}

const (
	spanKindServer = 2
	spanKindClient = 3

	// The scope names upstream contrib registers its server spans under. Asserting
	// on them rather than on a span name keeps the test independent of the route
	// naming scheme, which changes between semconv versions.
	otelhttpScope  = "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	otelgrpcScope  = "go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	zeroSpanID     = "0000000000000000"
	zeroTraceIDHex = "00000000000000000000000000000000"
)

// parseSpans returns every span in the captured output that belongs to a real
// trace.
func parseSpans(out string) []otelSpan {
	var spans []otelSpan
	scanner := bufio.NewScanner(strings.NewReader(out))
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.Contains(line, `"SpanContext"`) {
			continue
		}
		var span otelSpan
		if json.Unmarshal([]byte(line), &span) != nil {
			continue
		}
		if span.SpanContext.TraceID == "" || span.SpanContext.TraceID == zeroTraceIDHex {
			continue
		}
		spans = append(spans, span)
	}
	return spans
}

// assertServerSpansPerTransport fails when a wired transport exported no SERVER
// span. The failure this catches is silent: a baggage helper that extracts with
// the global propagator before otelhttp hands it a non-recording span, otelhttp
// takes the tracer from the request context, and the server span is never
// created. Everything else still looks healthy — the metrics are exported, the
// trace ids match, gRPC spans are present — so only a per-transport count sees it.
func assertServerSpansPerTransport(t *testing.T, serverOut string) {
	t.Helper()
	spans := parseSpans(serverOut)

	got := map[string]int{}
	for _, span := range spans {
		if span.SpanKind != spanKindServer {
			continue
		}
		got[span.InstrumentationScope.Name]++
	}

	for _, scope := range []struct {
		name string
		why  string
	}{
		{otelhttpScope, "the HTTP server span is missing; see bshttp.WithBaggage's doc comment"},
		{otelgrpcScope, "the gRPC server span is missing; otelgrpc's stats handler must be registered"},
	} {
		if got[scope.name] == 0 {
			t.Fatalf("no SERVER span from %s: %s\n%s", scope.name, scope.why, truncate(serverOut))
		}
	}
}

// assertNoForkedSpans fails when a span this process exported hangs off a span
// the process never emitted, in a trace that also contains a SERVER span.
//
// Output through the stdout exporter is complete by definition: the export we are
// reading is the whole batch, so a parent missing from it cannot be another span
// of this process — it is the caller's remote span. A SERVER span is exempt: one
// remote parent is what a correct extract produces. Anything else with a remote
// parent is a second extract that replaced the SERVER span.
func assertNoForkedSpans(t *testing.T, serverOut string) {
	t.Helper()
	spans := parseSpans(serverOut)

	byTrace := map[string][]otelSpan{}
	emitted := map[string]bool{}
	for _, span := range spans {
		byTrace[span.SpanContext.TraceID] = append(byTrace[span.SpanContext.TraceID], span)
		emitted[span.SpanContext.SpanID] = true
	}

	var forked []string
	for _, group := range byTrace {
		hasServer := false
		for _, span := range group {
			if span.SpanKind == spanKindServer {
				hasServer = true
				break
			}
		}
		if !hasServer {
			// A trace with no server span here belongs to another process in the
			// capture; its parenting is not this assertion's subject.
			continue
		}
		for _, span := range group {
			if span.SpanKind == spanKindServer {
				continue
			}
			parent := span.Parent.SpanID
			if parent == "" || parent == zeroSpanID || emitted[parent] {
				continue
			}
			forked = append(forked, fmt.Sprintf("%s (kind %d, scope %s) -> parent %s",
				span.Name, span.SpanKind, span.InstrumentationScope.Name, parent))
		}
	}

	if len(forked) > 0 {
		t.Fatalf("%d span(s) hang off a span this process never emitted, so a second Extract replaced the SERVER span:\n  %s\n%s",
			len(forked), strings.Join(forked, "\n  "), truncate(serverOut))
	}
}

func truncate(s string) string {
	if len(s) <= 4000 {
		return s
	}
	return fmt.Sprintf("%s\n... (%d bytes total)", s[len(s)-4000:], len(s))
}
