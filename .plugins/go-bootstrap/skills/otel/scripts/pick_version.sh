#!/usr/bin/env bash
# Pick the instrumentation version that fits the service as it is.
#
# Usage (run in the service module):
#   bash scripts/pick_version.sh <import-path> [<client-module> ...]
#
# <import-path> is the package the code will import, not just its module: Go
# only loads a dependency's requirements for packages that are imported, so a
# transitive upgrade is visible only when that package is fetched. The module
# is found by walking up the path.
#
#   bash scripts/pick_version.sh gorm.io/plugin/opentelemetry/tracing gorm.io/gorm
#   bash scripts/pick_version.sh github.com/twmb/franz-go/plugin/kotel github.com/twmb/franz-go
#   bash scripts/pick_version.sh github.com/redis/go-redis/extra/redisotel/v9 github.com/redis/go-redis/v9
#
# Order of preference — the service's own choices come first, the versions in
# references/versions.md are only the fallback:
#   1. the instrumentation is already in go.mod     -> keep that version
#   2. the newest release that changes nothing the service already pins.
#      A cheap pre-filter reads the release's own go.mod (go directive, the
#      client modules named on the command line, go.opentelemetry.io/otel).
#      A release that passes is then *simulated*: `go get` runs in a scratch
#      copy of the service's go.mod, and the release is accepted only if the
#      go directive, every direct requirement and the OTel API keep their
#      versions. The simulation is what catches a transitive upgrade — e.g.
#      gorm.io/plugin/opentelemetry v0.1.16 itself needs gorm 1.25.10, but the
#      clickhouse dialector it imports raises gorm to 1.30.0.
#   3. nothing fits, or the module proxy is unreachable -> exit 1; use the
#      versions.md table and say so in the plan
#
# Prints key=value lines. Changes nothing in the service: the simulation works
# on a copy in a temporary directory.
#
# Exit status: 0 a version was chosen (source=service|compatible), 1 none.

set -u

PKG="${1:-}"
[ -n "$PKG" ] || { echo "error=usage: pick_version.sh <import-path> [<client-module> ...]"; exit 1; }
shift
[ -f go.mod ] || { echo "error=run this in the service module (no go.mod here)"; exit 1; }

# ver_le A B: true when version A <= B. Leading "v" and "+incompatible" are
# ignored; GNU sort -V orders the numeric parts.
ver_le() {
  a=${1#v}; b=${2#v}; a=${a%+incompatible}; b=${b%+incompatible}
  [ "$(printf '%s\n%s\n' "$a" "$b" | sort -V | head -n 1)" = "$a" ]
}

# The service's own version of a module, or empty when it does not require it.
svc_version() {
  go list -m -f '{{if not .Main}}{{.Version}}{{end}}' "$1" 2>/dev/null
}

# Version listings and .mod files come from the module proxy. Query them from an
# empty directory so the service's go.sum (or a go.work around it) cannot get in
# the way; only the service's own versions are read in the service module.
NEUTRAL=$(mktemp -d)
trap 'rmdir "$NEUTRAL" 2>/dev/null' EXIT
proxy() { (cd "$NEUTRAL" && GOWORK=off GOFLAGS= go "$@"); }

SVC_DIR=$PWD

# simulate <version>: run `go get` on a scratch copy of the service's go.mod and
# print every direct requirement (plus the go directive and the OTel API) whose
# version moved. Empty output means nothing moved. Non-zero exit means `go get`
# itself failed (for example it needs a newer toolchain).
simulate() {
  scratch=$(mktemp -d)
  # Relative replace targets must stay pointing at the service's tree.
  awk -v dir="$SVC_DIR" '
    /=>/ { for (i = 1; i <= NF; i++) if ($i == "=>" && $(i+1) ~ /^\.\.?\//) $(i+1) = dir "/" $(i+1) }
    { print }' "$SVC_DIR/go.mod" > "$scratch/go.mod"
  [ -f "$SVC_DIR/go.sum" ] && cp "$SVC_DIR/go.sum" "$scratch/go.sum"
  direct_before=$(cd "$scratch" && GOWORK=off go list -m -f '{{if not .Indirect}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}' all 2>/dev/null)
  if ! out=$(cd "$scratch" && GOWORK=off GOFLAGS=-mod=mod GOTOOLCHAIN=local go get "$PKG@$1" 2>&1); then
    rm -rf "$scratch"
    printf '%s\n' "$out" | head -n 1
    return 1
  fi
  {
    before_go=$(awk '$1 == "go" { print $2; exit }' "$SVC_DIR/go.mod")
    after_go=$(awk '$1 == "go" { print $2; exit }' "$scratch/go.mod")
    [ "$before_go" = "$after_go" ] || echo "go $before_go -> $after_go"
    printf '%s\n' "$direct_before" | while read -r mod ver; do
      [ -n "$mod" ] || continue
      now=$(cd "$scratch" && GOWORK=off go list -m -f '{{.Version}}' "$mod" 2>/dev/null)
      [ -n "$now" ] && [ "$now" != "$ver" ] && echo "$mod $ver -> $now"
    done
    otel_before=$(svc_version go.opentelemetry.io/otel)
    if [ -n "$otel_before" ]; then
      otel_after=$(cd "$scratch" && GOWORK=off go list -m -f '{{.Version}}' go.opentelemetry.io/otel 2>/dev/null)
      [ "$otel_before" = "$otel_after" ] || echo "go.opentelemetry.io/otel $otel_before -> $otel_after"
    fi
  } | sort -u
  rm -rf "$scratch"
}

# The module that provides PKG: the longest prefix the proxy lists versions for.
INSTR=$PKG
listing=""
versions=""
first_error=""
while :; do
  if listing=$(proxy list -m -versions "$INSTR" 2>&1); then
    versions=$(printf '%s\n' "$listing" | head -n 1 | cut -s -d' ' -f2-)
    [ -n "$versions" ] && break
  else
    [ -n "$first_error" ] || first_error=$(printf '%s' "$listing" | head -n 1)
  fi
  case "$INSTR" in */*) INSTR=${INSTR%/*} ;; *) INSTR=$PKG; break ;; esac
done
echo "module=$INSTR"
[ "$INSTR" = "$PKG" ] || echo "package=$PKG"

svc_go=$(go list -m -f '{{.GoVersion}}' 2>/dev/null | head -n 1)
echo "service_go=${svc_go:-unknown}"

# 1. Already chosen by the service.
have=$(svc_version "$INSTR")
if [ -n "$have" ]; then
  echo "source=service"
  echo "version=$have"
  echo "reason=already required by the service's go.mod; keep it"
  exit 0
fi

# Constraints: the client modules the caller named, plus the OTel API, each at
# the version the service already has. A module the service does not require
# is not a constraint (it will be added, not upgraded).
constraints=""
for mod in "$@" go.opentelemetry.io/otel; do
  v=$(svc_version "$mod")
  if [ -n "$v" ]; then
    constraints="$constraints $mod=$v"
    echo "constraint=$mod<=$v"
  else
    echo "constraint_skipped=$mod (not in the service's go.mod)"
  fi
done

if [ -z "$versions" ]; then
  echo "source=none"
  echo "reason=cannot list versions of $PKG: ${first_error:-no module on its path has releases}"
  echo "fallback=use the references/versions.md pin and state it in the plan"
  exit 1
fi

# Newest first; pre-releases are never picked automatically.
failed=0
for v in $(printf '%s\n' $versions | grep -v -- '-' | sort -rV); do
  if ! info=$(proxy list -m -f '{{.GoVersion}}|{{.GoMod}}' "$INSTR@$v" 2>&1); then
    # A lookup that failed is not an incompatible release: say so, and do not
    # let it fall through to "nothing fits".
    echo "lookup_failed=$v $(printf '%s' "$info" | head -n 1)"
    failed=$((failed + 1))
    continue
  fi
  gov=${info%%|*}; modfile=${info#*|}
  if [ -n "$svc_go" ] && [ -n "$gov" ] && ! ver_le "$gov" "$svc_go"; then
    echo "skip=$v needs go $gov"
    continue
  fi
  ok=1
  for c in $constraints; do
    mod=${c%%=*}; mine=${c#*=}
    # The require line in either form: `require mod v` or inside a block.
    need=$(awk -v m="$mod" '
      $1 == "require" && $2 == m { print $3; exit }
      $1 == m && $2 ~ /^v/ { print $2; exit }' "$modfile" 2>/dev/null)
    if [ -n "$need" ] && ! ver_le "$need" "$mine"; then
      echo "skip=$v requires $mod $need (service has $mine)"
      ok=0
      break
    fi
  done
  [ "$ok" -eq 1 ] || continue
  if ! moved=$(simulate "$v"); then
    echo "lookup_failed=$v go get in a scratch copy failed: $moved"
    failed=$((failed + 1))
    continue
  fi
  if [ -n "$moved" ]; then
    echo "skip=$v go get would upgrade: $(printf '%s' "$moved" | tr '\n' ';' | sed 's/;$//')"
    continue
  fi
  echo "source=compatible"
  echo "version=$v"
  echo "reason=newest release that, simulated with go get, upgrades neither the go directive, a direct requirement, nor the OTel API"
  exit 0
done

echo "source=none"
if [ "$failed" -gt 0 ]; then
  echo "reason=$failed version lookups failed (offline or proxy error); the result is not a compatibility verdict"
else
  echo "reason=no release of $INSTR fits the service's go directive and client versions"
fi
echo "fallback=use the references/versions.md pin, and put the upgrade it implies in the plan's risks"
exit 1
