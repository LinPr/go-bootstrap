#!/usr/bin/env bash
# Read-only reconnaissance for the go-bootstrap otel skill.
# Prints key=value lines. Changes nothing.
#
# Usage: bash scripts/detect.sh [service-root]

set -u

ROOT="${1:-.}"
cd "$ROOT" 2>/dev/null || { echo "error=cannot cd to $ROOT"; exit 1; }

# --- Go module and version ---------------------------------------------------
# Walk up to the filesystem root rather than a fixed number of levels: services
# often live at cmd/api/internal/... and a 3-level probe silently reports
# go_version=unknown, which then gets resolved "from memory" — the exact thing
# the skill forbids. The first go.mod wins; go.work only matters when no go.mod
# is in an ancestor at all.
gomod=""
here=$PWD
while :; do
  if [ -f "$here/go.mod" ]; then gomod="$here/go.mod"; break; fi
  if [ "$here" = "/" ]; then break; fi
  here=$(dirname "$here")
done
# Report it relative when it is under the probed root, absolute otherwise.
case "$gomod" in "$PWD"/*) gomod="${gomod#"$PWD"/}" ;; esac

# A Go workspace has no go.mod at its root. Fall back to go.work for the
# version, but keep go_source distinct so the caller knows to look at the
# individual module.
gowork=""
if [ -z "$gomod" ] && [ -f go.work ]; then
  gowork="go.work"
fi

if [ -z "$gomod" ] && [ -z "$gowork" ]; then
  echo "go_version=unknown"
  echo "module=unknown"
  echo "go_source=none"
elif [ -z "$gomod" ]; then
  echo "go_source=$gowork (workspace root; no go.mod here)"
  gover=$(sed -n 's/^go[[:space:]]\{1,\}\([0-9][0-9.]*\).*/\1/p' "$gowork" | head -n 1)
  echo "go_version=${gover:-unknown}"
  echo "module=workspace"
else
  echo "go_source=$gomod"
  gover=$(sed -n 's/^go[[:space:]]\{1,\}\([0-9][0-9.]*\).*/\1/p' "$gomod" | head -n 1)
  echo "go_version=${gover:-unknown}"
  mod=$(sed -n 's/^module[[:space:]]\{1,\}//p' "$gomod" | head -n 1)
  echo "module=${mod:-unknown}"
fi

# Toolchain actually on PATH.
if command -v go >/dev/null 2>&1; then
  echo "toolchain=$(go env GOVERSION 2>/dev/null | sed 's/^go//')"
  # GOTOOLCHAIN=auto can silently raise the service's go directive.
  echo "gotoolchain=$(go env GOTOOLCHAIN 2>/dev/null)"
  echo "gosumdb=$(go env GOSUMDB 2>/dev/null)"
else
  echo "toolchain=none"
  echo "gotoolchain=unknown"
  echo "gosumdb=unknown"
fi

# --- Existing OpenTelemetry --------------------------------------------------
if [ -n "$gomod" ] && grep -q 'LinPr/go-bootstrap' "$gomod"; then
  echo "otel_existing=go-bootstrap"
elif [ -n "$gomod" ] && grep -q 'go.opentelemetry.io/otel' "$gomod"; then
  echo "otel_existing=upstream"
else
  echo "otel_existing=none"
fi

if [ -n "$gomod" ]; then
  # Require lines carry a version; replace lines carry "=>" and are reported
  # separately, because a replace means local development, not a fetched module.
  for m in otel http grpc gin resty task; do
    v=$(grep -E "github.com/LinPr/go-bootstrap/$m v" "$gomod" 2>/dev/null \
        | grep -v '=>' | awk '{print $2}' | head -n 1)
    [ -n "$v" ] && echo "have_$m=$v"
    if grep -qE "github.com/LinPr/go-bootstrap/$m => " "$gomod" 2>/dev/null; then
      echo "replace_$m=$(grep -E "github.com/LinPr/go-bootstrap/$m => " "$gomod" | head -n 1 | sed 's/.*=> //')"
    fi
  done
fi

# --- Frameworks and logging --------------------------------------------------
# Frameworks are detected from real imports, not from go.mod: gin and grpc are
# extremely common indirect dependencies, and go.mod alone would report a gin
# service to every caller that merely pulls gin in transitively.
#
# The match is on the quoted import path *without* the closing quote, so a
# service that imports only a subpackage (`google.golang.org/grpc/credentials`,
# `github.com/gin-gonic/gin/binding`) is still detected. Matching the full
# `"pkg"` would miss those, which is the common case for a gRPC client.
detect_import() { # detect_import <import-substring>
  grep -rqs --include='*.go' -- "\"$1" . 2>/dev/null
}

framework=""
detect_import 'github.com/gin-gonic/gin' && framework="$framework gin"
detect_import 'google.golang.org/grpc' && framework="$framework grpc"
detect_import 'github.com/labstack/echo' && framework="$framework echo"
detect_import 'github.com/gofiber/fiber' && framework="$framework fiber"
detect_import 'github.com/go-chi/chi' && framework="$framework chi"
if [ -z "$framework" ] && detect_import 'net/http'; then
  framework="net/http"
fi
echo "framework=$(echo "$framework" | xargs)"

# Detect by actual imports, not by go.mod entries: logging libraries are very
# often present only as indirect dependencies.
logger=""
grep -rqs '"log/slog"' --include='*.go' . && logger="$logger slog"
grep -rqs '"go.uber.org/zap"' --include='*.go' . && logger="$logger zap"
grep -rqs '"github.com/sirupsen/logrus"' --include='*.go' . && logger="$logger logrus"
grep -rqs '"github.com/go-logr/logr"' --include='*.go' . && logger="$logger logr"
echo "logger=$(echo "$logger" | xargs)"

# --- Entry points ------------------------------------------------------------
mains=$(grep -rls '^package main' --include='*.go' . 2>/dev/null | grep -v '_test.go' | head -n 5 | tr '\n' ' ')
echo "entrypoints=$(echo "$mains" | xargs)"

# --- Third-party clients -----------------------------------------------------
# These are the libraries with a documented recipe. Each line is
# <library>=<version>, or "none" when the dependency is absent, so the caller
# can tell "not used" apart from "used but uninstrumented".
# The version always comes from the go.mod require line: a replace line means
# local development and is reported separately.
dep_version() { # dep_version <module-path>
  [ -n "$gomod" ] || { echo none; return; }
  v=$(grep -E "^[[:space:]]*$1 v[^[:space:]]*" "$gomod" 2>/dev/null \
      | grep -v '=>' | awk '{print $2}' | head -n 1)
  [ -n "$v" ] && echo "$v" || echo none
}

dep_imported() { # dep_imported <import-substring>
  # --include must come before --, otherwise grep treats it as a filename and
  # ends up matching go.mod instead of the sources.
  grep -rqs --include='*.go' -- "$1" . 2>/dev/null
}

for entry in \
  "gorm:gorm.io/gorm" \
  "redis:github.com/redis/go-redis/v9" \
  "mongo:go.mongodb.org/mongo-driver" \
  "mongo2:go.mongodb.org/mongo-driver/v2" \
  "kafka:github.com/twmb/franz-go" \
  "sqlx:github.com/jmoiron/sqlx" \
  "pgx:github.com/jackc/pgx/v5" \
  "mysql:github.com/go-sql-driver/mysql" \
  "kafka-sarama:github.com/IBM/sarama" \
  "amqp:github.com/rabbitmq/amqp091-go" \
  "elastic:github.com/elastic/go-elasticsearch/v8"
do
  name=${entry%%:*}
  path=${entry#*:}
  v=$(dep_version "$path")
  if [ "$v" != "none" ]; then
    if dep_imported "$path"; then
      echo "dep_$name=$v imported"
    else
      echo "dep_$name=$v unused"
    fi
  fi
done

# --- Existing instrumentation ------------------------------------------------
inst=""
grep -rqs 'otelhttp' --include='*.go' . && inst="$inst otelhttp"
grep -rqs 'otelgrpc' --include='*.go' . && inst="$inst otelgrpc"
grep -rqs 'otelgin' --include='*.go' . && inst="$inst otelgin"
grep -rqs 'bsotel\|go-bootstrap/otel' --include='*.go' . && inst="$inst go-bootstrap"

# Per-library instrumentation, so a second run shows what is already done.
grep -rqs 'otelgorm\|otelsql' --include='*.go' . && inst="$inst otelgorm"
grep -rqs 'redisotel' --include='*.go' . && inst="$inst redisotel"
grep -rqs 'otelmongo' --include='*.go' . && inst="$inst otelmongo"
grep -rqs 'kotel\|kotelkafka' --include='*.go' . && inst="$inst kotel"
echo "instrumented=$(echo "$inst" | xargs)"

# --- Review hints for Phase 9 ------------------------------------------------
# These feed the "what should the code change next" review. They are counts, not
# verdicts: a count above one usually means a shared constructor is worth asking
# about, but the integrator decides.
clients=$(grep -rh --include='*.go' -E '&http\.Client\{' . 2>/dev/null | wc -l | xargs)
echo "http_clients_constructed=$clients"

# Per-call WithContext versus repo-level helpers: high WithContext count with a
# scoped(ctx, ...) helper already present suggests the helper could carry it.
withctx=$(grep -rh --include='*.go' 'WithContext(ctx)' . 2>/dev/null | wc -l | xargs)
echo "with_context_calls=$withctx"

setdefault=$(grep -rh --include='*.go' 'slog\.SetDefault' . 2>/dev/null | wc -l | xargs)
echo "slog_set_default_calls=$setdefault"

metrics_handlers=$(grep -rh --include='*.go' -E 'promhttp\.Handler\(\)|/metrics' . 2>/dev/null | wc -l | xargs)
echo "metrics_handler_sites=$metrics_handlers"

echo "done=1"
