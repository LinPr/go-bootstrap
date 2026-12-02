# Choosing a ref

The repository keeps two long-lived branches, each pinned to a different Go release.
The `go` directive in each module's `go.mod` is the authority.

| Branch | `otel/go.mod` says | Modules present |
| --- | --- | --- |
| `main` | `go 1.26.10` | `otel`, `http`, `grpc`, `gin`, `resty`, `task` |
| `go-1.23` | `go 1.23.0` | `otel`, `http`, `grpc`, `gin`, `resty`, `task` |

`gin` is absent from `go-1.23`'s `go.work`, but that only affects local development in
this repository. The `gin` module exists on the branch and is importable.

## Decision table

| Service `go` directive | Ref | Why |
| --- | --- | --- |
| `>= 1.26.10` | `@main` | matches the module's own requirement |
| `1.23` – `1.26.9` | `@go-1.23` | module requires `go 1.23.0`, so any newer toolchain builds it |
| `< 1.23` | none | stop; do not attempt a workaround |

## Why not `@latest`

The newest tag is not the newest code. Tags are cut at specific commits and can lag
`main`. `@latest` therefore resolves to a tag, not to the branch head, and can be
missing recent fixes. Always select by branch, then pin what Go resolves.

## Why the wrong ref is a hard error, not a warning

Pulling a `go 1.26.10` module with an older toolchain fails outright:

```
requires go >= 1.26.10 (running go 1.23.0; GOTOOLCHAIN=local)
```

With the default `GOTOOLCHAIN=auto`, Go instead downloads the newer toolchain and
raises the service's own `go` directive to match. That silently changes the service's
declared minimum Go version — an invasive side effect to avoid when a `@go-1.23` module
would have worked. Detect with `GOTOOLCHAIN=local` before committing to a ref.

## Resolve before you edit

`go mod download` does not modify `go.mod`:

```bash
go mod download -json github.com/LinPr/go-bootstrap/otel@main \
  | grep -E '"(Version|Dir|Error)"'
```

A successful run prints a pseudo-version such as `v1.5.3-0.2026...` and a `Dir` in the
module cache. Pin that pseudo-version in the plan, so the service's build is
reproducible and auditable. `@main` written directly into `go.mod` is not reproducible:
the next `go mod tidy` re-resolves it to whatever the branch head is then.

## Inspecting the code that will actually be compiled

Prefer the installed source over anything cached in this skill:

```bash
go doc github.com/LinPr/go-bootstrap/otel
go doc github.com/LinPr/go-bootstrap/otel/filelog
go list -m -f '{{.Dir}}' github.com/LinPr/go-bootstrap/otel   # read the real files
```

`go list -m` only answers for a module already required. For an uninstalled module, use
`go mod download -json` and read the `Dir` it returns.

## Instrumentation libraries must be pinned too

`otelgin`, `otelgrpc` and `otelhttp` are not provided by this repository; the service
adds them directly. Their newest versions require newer Go releases, so on a 1.23
service a bare `go get` of the instrumentation fails:

```
go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin@v0.72.0
requires go >= 1.26.0 (running go 1.23.0; GOTOOLCHAIN=local)
```

Pin the versions this repository itself tests against:

| Service ref | `otelgin` / `otelgrpc` / `otelhttp` | `otelmongo` |
| --- | --- | --- |
| `@main` | `v0.72.0` | `v0.72.0` |
| `@go-1.23` | `v0.63.0` | `v0.63.0` |

`otelmongo` is not an `otelgin`-style integration, but it follows the same release
train and has the same problem: `v0.72.0` declares `go 1.26.0`, while `v0.63.0`
declares `go 1.23.0`. On a 1.23 service, a bare `go get` resolves to the newest and
fails, so pin it as well.

```bash
go get go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc@v0.63.0
go get go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin@v0.63.0
go get go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp@v0.63.0
go get go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo@v0.63.0
```

`net/http` needs no extra pin: `github.com/LinPr/go-bootstrap/http` already requires
`otelhttp` at a matching version.

If `go get` fails with a toolchain-upgrade message, do not accept the upgrade. Pin.

## Third-party client instrumentation

These are validated in `example/server` and `example/client` in this repository, on the `main` branch
(`go 1.27.x` toolchain). The versions below are what the reference service actually
builds and emits telemetry with — start from them, then confirm the imported API with
`go doc <pkg>` before generating code, because every one of these packages has changed
its option names at least once.

| Client | Instrumentation package | Version | Recipe |
| --- | --- | --- | --- |
| `gorm.io/gorm` | `github.com/uptrace/opentelemetry-go-extra/otelgorm` | **see the Go floor table below** | `recipes/gorm.md` |
| `redis/go-redis/v9` | `github.com/redis/go-redis/extra/redisotel/v9` | same version as `go-redis` | `recipes/redis.md` |
| `twmb/franz-go` | `github.com/twmb/franz-go/plugin/kotel` | `v1.7.1` | `recipes/kafka-franz-go.md` |
| `go.mongodb.org/mongo-driver` | `go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo` | `v0.72.0` | `recipes/mongo.md` |

`otelgorm`'s latest release is **not** usable on a `@go-1.23` service. Its `go.mod` is
the authority, and it has moved past 1.23:

| `otelgorm` | `go.mod` says | gorm | otel | Use it when |
| --- | --- | --- | --- | --- |
| `v0.3.0` | `go 1.22` | `v1.25.10` | `v1.27.0` | service is on `@go-1.23` **and** gorm 1.25.x |
| `v0.4.0` | `go 1.26.0` | `v1.31.2` | `v1.47.0` | service is on `@main` (Go ≥ 1.26) |

Pick the row that matches the service's **existing** gorm, not the newest tag: `go get
otelgorm@v0.4.0` on a 1.23 service asks for a toolchain upgrade and drags gorm
forward, which is the upgrade pitfall 12 forbids. The API used by the recipe
(`NewPlugin`, `WithDBName`, `WithoutQueryVariables`, `WithoutMetrics`) is identical in
both, so the generated code does not change — only the pinned version does. Record the
chosen version and why in the plan and the report.

Two constraints that are not negotiable:

- **`redisotel` is versioned with the client.** Its module path carries the major
  version (`redisotel/v9`), so `go get .../redisotel/v9` resolves to the same release
  train as the client. Do not hand-pick a different version: the two are released
  together and the hook interface is internal to the pair.
- **`otelmongo` tracks mongo-driver v1.** `go.mongodb.org/mongo-driver` v2 changed the
  event API, and the v1 monitor does not compile against it. If `detect.sh` reports a
  v2 module path, stop and ask the user; there is no drop-in replacement in this skill.

`otelgorm` pulls in `otelsql` and, through it, `db.client.connections.*` metrics. A
service that opted out of metrics in Phase 2 must add `otelgorm.WithoutMetrics()`, or
it will emit metrics it never agreed to.

## Upgrading later

Nothing upgrades automatically. To move a service to a newer ref:

```bash
go get github.com/LinPr/go-bootstrap/otel@main      # or @go-1.23
go mod tidy
```

then re-run Phase 1 and Phase 7 of the skill.
