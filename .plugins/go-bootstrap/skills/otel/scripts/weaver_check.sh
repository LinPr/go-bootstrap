#!/usr/bin/env bash
# Run a service under weaver live-check and produce a Markdown conformance report.
#
# Usage:
#   bash scripts/weaver_check.sh -c '<command that starts the service>'
#   bash scripts/weaver_check.sh -c './bin/api' -d 45 -o ./otel-report
#
# Options:
#   -c CMD    command that runs the service (required); it must honour
#             BS_OTEL_ENDPOINT or OTEL_EXPORTER_OTLP_* pointing at us
#   -d SEC    inactivity timeout for weaver (default 30)
#   -o DIR    output directory (default ./otel-report)
#   -r REG    registry reference (default: upstream semantic conventions)
#   -k        keep the raw JSON (it is always kept; -k is accepted for symmetry)
#
# Exit status:
#   0  the report was produced (findings or not)
#   1  the harness could not run (no weaver, no output, service failed to start)
#   2  weaver reported violations; the report still exists
#
# The point of the split is that a non-conformant service must not look like a
# broken tool: the caller can gate CI on 2 while still publishing the report.

set -u

CMD=""
INACTIVITY=30
OUTDIR="./otel-report"
REGISTRY=""
OTLP_PORT=14317
ADMIN_PORT=14320

while getopts "c:d:o:r:p:" opt; do
  case "$opt" in
    c) CMD="$OPTARG" ;;
    d) INACTIVITY="$OPTARG" ;;
    o) OUTDIR="$OPTARG" ;;
    r) REGISTRY="$OPTARG" ;;
    p) OTLP_PORT="$OPTARG" ;;
    *) echo "error=unknown option -$opt"; exit 1 ;;
  esac
done

[ -n "$CMD" ] || { echo "error=-c is required"; exit 1; }

if ! command -v weaver >/dev/null 2>&1; then
  cat <<'EOF'
error=weaver not found

Install it with the musl static build (the glibc build needs a newer libc
than most workstations have):

  VERSION=0.28.0
  curl -fsSL -o /tmp/weaver.tar.gz \
    "https://github.com/open-telemetry/weaver/releases/download/v${VERSION}/weaver-x86_64-unknown-linux-musl.tar.gz"
  tar -xzf /tmp/weaver.tar.gz -C /tmp
  mkdir -p ~/.local/bin && install -m 0755 /tmp/weaver ~/.local/bin/weaver
  weaver --version
EOF
  exit 1
fi

mkdir -p "$OUTDIR" || { echo "error=cannot create $OUTDIR"; exit 1; }

REGARGS=()
[ -n "$REGISTRY" ] && REGARGS=(--registry "$REGISTRY")

echo "step=starting_weaver otlp_port=$OTLP_PORT admin_port=$ADMIN_PORT"
weaver registry live-check \
  "${REGARGS[@]}" \
  --otlp-grpc-port "$OTLP_PORT" \
  --admin-port "$ADMIN_PORT" \
  --inactivity-timeout "$INACTIVITY" \
  --format json \
  --no-stream \
  --output "$OUTDIR" \
  >"$OUTDIR/weaver.log" 2>&1 &
WEAVER_PID=$!

# Wait for the admin API, not for a log line: the registry clone happens after
# the listener is up, and the log line ordering is not contractual.
ready=""
for _ in $(seq 1 90); do
  if ! kill -0 "$WEAVER_PID" 2>/dev/null; then break; fi
  if curl -fsS "http://127.0.0.1:$ADMIN_PORT/health" >/dev/null 2>&1; then
    ready=1; break
  fi
  sleep 1
done
if [ -z "$ready" ]; then
  echo "error=weaver did not become ready; see $OUTDIR/weaver.log"
  kill "$WEAVER_PID" 2>/dev/null
  exit 1
fi

# The registry is cloned on first use and takes tens of seconds. Probing health
# is not enough; wait for the log to say it is listening for OTLP.
for _ in $(seq 1 120); do
  if grep -qiE 'listening|otlp.*(start|ready)|serving' "$OUTDIR/weaver.log" 2>/dev/null; then
    break
  fi
  sleep 1
done

echo "step=service env=BS_OTEL_ENDPOINT=127.0.0.1:$OTLP_PORT"
BS_OTEL_ENDPOINT="127.0.0.1:$OTLP_PORT" \
OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:$OTLP_PORT" \
OTEL_EXPORTER_OTLP_PROTOCOL=grpc \
OTEL_EXPORTER_OTLP_INSECURE=true \
  bash -c "$CMD"
svc_status=$?
echo "step=service_finished status=$svc_status"

# Ask weaver for its report and stop it, rather than waiting out the inactivity
# timeout: that keeps the command usable in a test run.
echo "step=stopping_weaver"
curl -fsS -X POST "http://127.0.0.1:$ADMIN_PORT/stop" >/dev/null 2>&1 || true
for _ in $(seq 1 30); do
  kill -0 "$WEAVER_PID" 2>/dev/null || break
  sleep 1
done
kill "$WEAVER_PID" 2>/dev/null
wait "$WEAVER_PID" 2>/dev/null

JSON="$OUTDIR/live_check.json"
if [ ! -f "$JSON" ]; then
  echo "error=weaver produced no report; see $OUTDIR/weaver.log"
  tail -n 20 "$OUTDIR/weaver.log" 2>/dev/null
  exit 1
fi

echo "step=report json=$JSON"
RECIPE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
python3 "$RECIPE_DIR/conformance_report.py" "$JSON" -o "$OUTDIR/otel-conformance-report.md" \
  || { echo "error=report generation failed"; exit 1; }

echo "report=$OUTDIR/otel-conformance-report.md"

violations=$(python3 - "$JSON" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1]))
except Exception:
    print(0); raise SystemExit
print((d.get("statistics") or {}).get("advice_level_counts", {}).get("violation", 0))
PY
)
echo "violations=$violations"
[ "${violations:-0}" -gt 0 ] && exit 2
exit 0
