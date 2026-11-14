# go-bootstrap

A collection of independent Go modules providing OpenTelemetry-instrumented
building blocks and utilities for common frameworks.

## Modules

| Module | Description | README |
| ------ | ----------- | ------ |
| `otel` | OpenTelemetry initialization for Log, Trace, and Metric | [otel/README.md](otel/README.md) |
| `gin` | Gin middleware for OpenTelemetry baggage propagation | [gin/README.md](gin/README.md) |
| `grpc` | gRPC interceptors and stats handlers (baggage, logging, metrics) | [grpc/README.md](grpc/README.md) |
| `http` | `net/http` middleware and instrumented client/server helpers | [http/README.md](http/README.md) |
| `resty` | Resty v3 middleware for OpenTelemetry propagation | [resty/README.md](resty/README.md) |
| `task` | Generic concurrent task pool | [task/README.md](task/README.md) |

Each module is versioned and importable independently:

```bash
go get github.com/LinPr/go-bootstrap/<module>
```

## Agent skills

A Claude Code plugin in this repository teaches an agent how to adopt these modules in
an existing Go service, so integrations stay consistent across teams. Install it
without cloning the repository:

```
/plugin install go-bootstrap --marketplace LinPr/go-bootstrap
```

Add `--sparse .claude-plugin .plugins` when adding the marketplace to skip the Go
sources. The plugin provides two skills:

| Skill | Purpose |
| --- | --- |
| `/go-bootstrap:otel` | Wire logs, traces and metrics into a service, then instrument net/http, gin, gRPC or resty |
| `/go-bootstrap:taskpool` | Use the generic worker pool for bounded parallel fan-out |

The skills resolve the correct module ref from the service's Go version, pin exact
versions, and verify the API against the installed source rather than a snapshot.

## Examples

[`example/`](example/README.md) holds runnable end states for the agent skills: an
OpenTelemetry-instrumented net/http + gRPC service, and a task-pool fan-out with
context cancellation.

```bash
go run github.com/LinPr/go-bootstrap/example/otel
go run github.com/LinPr/go-bootstrap/example/taskpool
```

## Development

This is a Go workspace (`go.work`) holding several independent modules, so
package patterns like `./...` do not work from the repository root. Use the
`Taskfile.yml` tasks, which pick the Go toolchain matching the checked-out
branch's `go.work`:

```bash
task env        # branch, required Go version, actual toolchain
task build      # build every workspace module
task vet        # vet every workspace module
task test       # all tests, including the integration module
task test:unit  # library modules only
task tidy       # go mod tidy in each module
task ci         # vet + test
```

Do not run `go work sync` here: it rewrites every module's `go.mod` and
silently upgrades dependencies.
