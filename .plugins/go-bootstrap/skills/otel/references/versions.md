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

## Instrumentation the service adds: the service's versions first

Everything not from this repository — gorm's `tracing` plugin, `redisotel`, `kotel`,
`otelgin`, `otelgrpc`, `otelmongo` — is chosen **against the service's own dependencies**. The
service already picked its gorm, franz-go, go-redis, mongo-driver and Go version; the
instrumentation must fit those, not drag them forward. The versions in the tables
below are what this repository tested, and are **only the fallback**.

Order of preference:

1. **The service already requires it** → keep that version.
2. **The newest release that upgrades nothing the service pins** — its `go` directive
   is at or below the service's, and it requires the client library and
   `go.opentelemetry.io/otel` at or below the versions the service has.
3. **Neither can be determined** (offline, proxy off) or **no release fits** → the
   fallback pin below, with the upgrade it implies listed in the plan's risks.

`scripts/pick_version.sh` does 1 and 2 and says which one applied. Pass the **import
path** the code will use: step 2 simulates `go get` of that package on a scratch copy of
`go.mod`, because Go only loads a dependency's requirements for packages actually
imported — checking the release's own `go.mod` misses transitive upgrades. Run it in the
service module **after** the Phase 1 `go get` of `go-bootstrap/otel`, because the
OTel version that module brings in is one of the constraints:

```bash
bash scripts/pick_version.sh gorm.io/plugin/opentelemetry/tracing gorm.io/gorm
bash scripts/pick_version.sh github.com/twmb/franz-go/plugin/kotel github.com/twmb/franz-go
bash scripts/pick_version.sh github.com/redis/go-redis/extra/redisotel/v9 github.com/redis/go-redis/v9
bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo go.mongodb.org/mongo-driver
bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin github.com/gin-gonic/gin
bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc google.golang.org/grpc
```

It prints `source=service|compatible|none` and `version=`. Record the `source` in the
plan's module list, so a reviewer sees whether a version was the service's, derived
from it, or the fallback. Measured: for a Go 1.23 service on franz-go 1.18.1, go-redis
9.18.0, mongo-driver 1.17.10 and grpc 1.75.0 it picks kotel v1.6.0, redisotel v9.18.0,
otelmongo v0.63.0 and otelgrpc v0.63.0 — the versions `go-1.23` tests; for a Go 1.21
service on franz-go 1.15.0 it picks kotel v1.4.0 instead of upgrading franz-go. For
gorm it keeps v0.1.16 on the `@main` example (gorm 1.31.2), and picks v0.1.14 for a
Go 1.23 service on gorm 1.25.12: v0.1.15/v0.1.16 pass the cheap check but the
simulation shows them raising gorm to v1.30.0 through the clickhouse dialector.

For a client without a recipe, the package is the library's own instrumentation or
the user's choice (SKILL.md Phase 0); run the script on it the same way.

A version other than the fallback pin has not been run by this repository, so
**always `go doc <pkg>` it** and check that the options the recipe uses exist.
`otelhttp` needs none of this: `go-bootstrap/http` already requires it.

### Fallback pins

Upstream OTel contrib (`otelgin`, `otelgrpc`, `otelhttp`, `otelmongo`):

| Ref | Version | Go floor |
| --- | --- | --- |
| `@main` | `v0.72.0` | 1.26 |
| `@go-1.23` | `v0.63.0` | 1.23 |

Third-party clients, as `example/server` builds them on each branch:

| Client | Instrumentation | `@main` | `@go-1.23` | Go floor of the `@main` pin |
| --- | --- | --- | --- | --- |
| `gorm.io/gorm` | `gorm.io/plugin/opentelemetry` | `v0.1.16` (gorm `v1.31.2`) | `v0.1.14` (gorm `v1.25.12`) | 1.22 |
| `redis/go-redis/v9` | `github.com/redis/go-redis/extra/redisotel/v9` | `v9.23.0` | `v9.18.0` | — same as the client |
| `twmb/franz-go` | `github.com/twmb/franz-go/plugin/kotel` | `v1.7.1` (franz-go `v1.22.3`) | `v1.6.0` (franz-go `v1.18.1`) | **1.25.0** |
| `go.mongodb.org/mongo-driver` v1 | `.../mongo-driver/mongo/otelmongo` | `v0.72.0` | `v0.63.0` | 1.26.0 |

### Constraints that hold whatever the version

- **`redisotel` is released with the client.** It must equal the service's `go-redis`
  version; the hook interface is internal to the pair. `pick_version.sh` lands there
  by itself.
- **gorm's `tracing` plugin compiles in the mysql, postgres and clickhouse
  dialectors.** Expect new indirect requirements; with gin and plugin v0.1.13/v0.1.14,
  add `github.com/ugorji/go@v1.2.14` (`recipes/gorm.md`). `WithoutMetrics()` unless
  the user wants `go.sql.connections_*`.
- **`otelmongo` is mongo-driver v1 only.** A `/v2` path in `detect.sh` means stop and
  ask; the v1 monitor does not compile against v2.

After each `go get`: `go.mod`'s `go` directive did not move, the client library's
version did not move, and `go doc <pkg>` shows the options the recipe uses.

## Upgrading later

Nothing upgrades automatically. Re-run `go get github.com/LinPr/go-bootstrap/otel@<ref>`
with the same ref, `go mod tidy`, then Phase 7 of the skill.
