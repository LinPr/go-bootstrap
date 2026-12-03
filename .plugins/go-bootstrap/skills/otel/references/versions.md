# Choosing a ref and pinning versions

This file is the single source for every version the skill adds. SKILL.md and the
recipes point here instead of repeating the numbers.

## Which ref

Two long-lived branches, each pinned to a Go release. The module's `go` directive is
the authority; read it, do not remember it.

| Service `go` directive | Ref | Module declares |
| --- | --- | --- |
| `>= 1.26.10` | `@main` | `go 1.26.10` |
| `1.23` – `1.26.9` | `@go-1.23` | `go 1.23.0` |
| `< 1.23` | none — stop and recommend upgrading the directive | — |

All six modules (`otel`, `http`, `grpc`, `gin`, `resty`, `task`) exist on both
branches with the same package layout; `capability-matrix.md` lists the one API that
does not.

**Never `@latest`.** Tags are cut at specific commits and lag the branch head, so
`@latest` resolves to an old tag. Select by branch, then pin what Go resolves.

**The wrong ref is a hard error.** With `GOTOOLCHAIN=local` it fails with
`requires go >= 1.26.10`. With the default `GOTOOLCHAIN=auto`, Go downloads a newer
toolchain and **raises the service's `go` directive** — a silent, invasive change.
Probe with `GOTOOLCHAIN=local` when in doubt, and never accept the upgrade.

## Resolve, then pin

`go mod download` does not modify `go.mod`, so nothing changes if the ref is wrong:

```bash
go mod download -json github.com/LinPr/go-bootstrap/otel@<ref> | grep -E '"(Version|Dir|Error)"'
```

It prints a pseudo-version (`v0.0.0-2026...-abcdef`) and a `Dir` in the module cache.
Pin that pseudo-version: `@main` written into `go.mod` is re-resolved by the next
`go mod tidy`, so the build is not reproducible.

`Dir` is the source that will be compiled. Before `go get`, read it there; after
`go get`, `go doc <pkg>` and `go list -m -f '{{.Dir}}' <module>` answer too.

## Upstream OTel instrumentation

`otelhttp` comes in transitively through `go-bootstrap/http`. The others are added by
the service, and a bare `go get` resolves to a release that requires Go 1.26:

| Ref | `otelgin` / `otelgrpc` / `otelhttp` / `otelmongo` |
| --- | --- |
| `@main` | `v0.72.0` |
| `@go-1.23` | `v0.63.0` |

```bash
V=v0.63.0   # or v0.72.0 on @main
go get go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin@$V
go get go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc@$V
go get go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo@$V
```

Add only the ones the approved plan uses.

## Third-party client instrumentation

These are what `example/server` builds and emits telemetry with on each branch. The
Go floor is the instrumentation module's own `go` directive, read from its `go.mod`.

| Client | Instrumentation | `@main` | `@go-1.23` | Go floor of the `@main` pin |
| --- | --- | --- | --- | --- |
| `gorm.io/gorm` | `github.com/uptrace/opentelemetry-go-extra/otelgorm` | `v0.4.0` (gorm `v1.31.2`) | `v0.3.2` (gorm `v1.25.12`) | **1.26.0** |
| `redis/go-redis/v9` | `github.com/redis/go-redis/extra/redisotel/v9` | `v9.23.0` | `v9.18.0` | — same as the client |
| `twmb/franz-go` | `github.com/twmb/franz-go/plugin/kotel` | `v1.7.1` (franz-go `v1.22.3`) | `v1.6.0` (franz-go `v1.18.1`) | **1.25.0** |
| `go.mongodb.org/mongo-driver` v1 | `.../mongo-driver/mongo/otelmongo` | `v0.72.0` | `v0.63.0` | 1.26.0 |

Rules:

- **Match the service's existing client, not the newest instrumentation.** `otelgorm`
  `v0.4.0` drags gorm to 1.31 and asks for Go 1.26; `kotel` `v1.7.1` asks for Go 1.25.
  On a `@go-1.23` service take the right-hand column. The recipe API (`NewPlugin`,
  `WithDBName`, `WithoutQueryVariables`, `WithoutMetrics`; `kotel.NewKotel`) is the
  same in both columns — only the pin changes.
- **`redisotel` is released with the client.** Use exactly the service's `go-redis`
  version; the hook interface is internal to the pair.
- **`otelmongo` is mongo-driver v1 only.** A `/v2` module path in `detect.sh` means
  stop and ask; the v1 monitor does not compile against v2.
- **`otelgorm` emits metrics** (`otelsql`). A service that declined metrics adds
  `otelgorm.WithoutMetrics()`.

After each `go get`, confirm two things before generating code: `go.mod`'s `go`
directive did not move, and `go doc <pkg>` shows the options the recipe uses.

## Upgrading later

Nothing upgrades automatically. Re-run `go get github.com/LinPr/go-bootstrap/otel@<ref>`
with the same ref, `go mod tidy`, then Phase 7 of the skill.
