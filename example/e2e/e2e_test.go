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
	"fmt"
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
	// what this test parses. The shipped config.yaml uses stdout as well; the
	// override keeps the test independent of that file.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(testConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("BS_OTEL_CONFIG", cfgPath)

	server := start(t, root, "./server", "-http", "127.0.0.1:0", "-grpc", "127.0.0.1:0", "-config", cfgPath)
	httpAddr := server.waitForLine(t, regexp.MustCompile(`http_addr=(\S+)`), 90*time.Second)
	grpcAddr := server.waitForLine(t, regexp.MustCompile(`grpc_addr=(\S+)`), 30*time.Second)

	client := start(t, root, "./client", "-http", httpAddr, "-grpc", grpcAddr, "-config", cfgPath)
	// The client prints its final line and exits; waitForLine tolerates the exit
	// arriving first, and waitExit collects the exit status.
	client.waitForLine(t, regexp.MustCompile(`client=done`), 120*time.Second)
	client.waitExit(t, 30*time.Second)

	serverOut := server.out.String()
	clientOut := client.out.String()

	assertTraceConnected(t, "client", clientOut)
	assertTraceConnected(t, "server", serverOut)
	assertSameTrace(t, clientOut, serverOut)
	assertBaggageOnLogs(t, serverOut)
}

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
    baggage_members:
      - x-request-id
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

// assertTraceConnected fails when the output has no spans or no trace-linked
// log record.
func assertTraceConnected(t *testing.T, who, out string) {
	t.Helper()
	spans, logs := traceIDs(out)
	if len(spans) == 0 {
		t.Fatalf("%s: no span carries a non-zero trace id\n%s", who, truncate(out))
	}
	if len(logs) == 0 {
		t.Fatalf("%s: no log record carries a non-zero trace id\n%s", who, truncate(out))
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

func truncate(s string) string {
	if len(s) <= 4000 {
		return s
	}
	return fmt.Sprintf("%s\n... (%d bytes total)", s[len(s)-4000:], len(s))
}
