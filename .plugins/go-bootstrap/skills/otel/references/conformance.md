# Conformance check with weaver

`weaver` (OpenTelemetry's semantic-convention toolchain) listens as an OTLP
receiver, compares every span, metric and log it receives against the semantic
conventions registry, and reports each deviation. Read this file in Phase 8.

## Install weaver

Use the musl static build. The glibc build needs a newer libc than most
workstations have and fails with `GLIBC_2.39 not found`.

```bash
VERSION=0.28.0
curl -fsSL -o /tmp/weaver.tar.xz \
  "https://github.com/open-telemetry/weaver/releases/download/v${VERSION}/weaver-x86_64-unknown-linux-musl.tar.xz"
tar -xJf /tmp/weaver.tar.xz -C /tmp
mkdir -p ~/.local/bin
install -m 0755 "/tmp/weaver-x86_64-unknown-linux-musl/weaver" ~/.local/bin/weaver
rm -f /tmp/weaver.tar.xz && rm -rf /tmp/weaver-x86_64-unknown-linux-musl
weaver --version
```

The last `rm` is not optional: the archive and the extracted directory are installer
leftovers, not a working copy. Keep the installed binary under `~/.local/bin`, delete
the rest as soon as `install` has run.

The archive is `.tar.xz`, not `.tar.gz`, and it unpacks into a directory named
after the target triple, so the binary is not at `/tmp/weaver`. Verified against
the v0.28.0 release assets. Do not leave the binary in `/tmp`: it is cleaned and
disappears mid-run.

## Run the check

`scripts/weaver_check.sh` does the whole sequence — start weaver, wait for
readiness, run the service against it, stop, convert to Markdown:

```bash
bash scripts/weaver_check.sh -c '<command that starts the service>' -o ./.otel-report
```

The `-o` directory is **scratch**: `weaver.log`, `live_check.json` and the generated
Markdown all land there. Copy the Markdown to its fixed name under the service's docs
directory — `<docs>/otel-conformance-report.md`, with `<docs>` resolved per "Run
artifacts" in `SKILL.md` — before handing it over. Never leave the report only in the
scratch directory, and never point `-o` at the docs directory itself: the by-products
are diagnostics, not deliverables.

Once the Markdown is copied, **delete the scratch directory** (`rm -rf .otel-report`).
The report already carries the entity and violation counts the log held, so nothing is
lost — except when the run failed with exit `1`, where `weaver.log` is the only account
of what went wrong and must be kept and named in the hand-off.

It exports **nothing** to the service (hard rule 9), so the `-c` command must
point the service at a **throwaway config** whose observability block uses
`exporter = "grpc"` and `remote_addr = "127.0.0.1:<port>"` for all three signals.
Generate it for the run. A `sed` that rewrites existing keys is fragile — the key may
not be present yet (it is a comment until the collector is wired). Append the block
after the file's `[observability]` section instead, since a later key wins with the
service's loader, or write a dedicated minimal config:

```bash
PORT=14317
cfg=/tmp/otel-weaver.toml
# Drop any existing per-signal exporter/remote_addr keys (BurntSushi/toml rejects
# duplicate keys), then append the override block after [observability].
grep -vE '^(log|trace|metric)\.(exporter|remote_addr) *=' configs/dev.toml > "$cfg"
cat >> "$cfg" <<EOF

# weaver harness: point all signals at the local OTLP/gRPC listener.
log.exporter = "grpc"
log.remote_addr = "127.0.0.1:$PORT"
trace.exporter = "grpc"
trace.remote_addr = "127.0.0.1:$PORT"
metric.exporter = "grpc"
metric.remote_addr = "127.0.0.1:$PORT"
EOF
bash scripts/weaver_check.sh -c "MYAPP -config $cfg" -o ./.otel-report
```

Adapt the key names to the service's own schema; the point is a copy with the
exporter set to `grpc` and the endpoint pointing at the harness port.

If the `-c` command does not pass the throwaway config, the service keeps its own
exporters, sends weaver nothing, and the harness correctly reports that it measured
nothing. Pass `-d` to change the
inactivity timeout, `-p` to move the OTLP port (the admin port follows at `-p + 3`).

Exit status: `0` report produced, `1` the harness failed **or the service exited
non-zero or emitted no telemetry**, `2` violations found and the report still
exists. Treat `2` as data, not failure — a non-conformant service still gets a
report. Treat `1` as "the measurement did not happen": weaver renders zero
telemetry as "No findings", which is why the script checks the entity count.

If the script cannot be used (the service needs a database, several processes, or
a container), run the pieces by hand:

```bash
weaver registry live-check --otlp-grpc-port 14317 --admin-port 14320 \
  --inactivity-timeout 30 --format json --no-stream --output ./.otel-report
# in another terminal, run the service with the OTLP endpoint pointing at 14317
curl -X POST http://127.0.0.1:14320/stop
python3 scripts/conformance_report.py ./.otel-report/live_check.json \
  -o "<docs>/otel-conformance-report.md" -l zh
```

Pass `-l` (or `weaver_check.sh -l`) with the language the user held the conversation
in — `en` or `zh`. It localizes the generated half of the report; weaver's own finding
messages stay verbatim, because they have to match `weaver.log`.

## When weaver cannot run at all

Some environments cannot download a binary, cannot clone the registry from
GitHub, or cannot run the service long enough to be measured. That is a real
outcome, and the honest response is to say so — **never invent a conformance
result.** Report exactly which precondition failed:

| Precondition | If it is missing |
| --- | --- |
| no network to fetch the weaver release | say so; do not claim a check was run |
| registry clone fails or times out | retry once with a local `--registry`, then report |
| the service needs infrastructure you do not have | fall back to the capture below |
| the service cannot be driven to produce traffic | say so; a check with no traffic measures nothing |

The fallback is the capture plus `verify_trace.py`, which proves the wiring
rather than the convention conformance. It answers a different question and the
report must say which question it answered:

```bash
go run ./cmd/api > /tmp/otel-run.log 2>&1
python3 scripts/verify_trace.py /tmp/otel-run.log \
  --require-log --require-server-span --require-client-span --require-parented
rm -f /tmp/otel-run.log
```

Run `--require-parented` here even though the wiring gates in Phase 5 are the
usual home for it: this fallback is what a service gets when weaver cannot run,
so it is the only tree check that service will see. Without it the capture proves
the spans are connected but not that they hang where the code says they do.

What the script can and cannot answer, because the report has to be honest about
it. It checks **causality within one process**: every span this process emitted
must be parented by a span this process emitted (a SERVER span is the one
exception — its remote parent is the correct result of a single extract). That
holds for any topology, which is why the same command works on every service. It
does **not** know the service's call graph: it cannot tell that a request should
have produced an HTTP SERVER span *and* a gRPC one, and it cannot see a span that
was never created. So it proves "nothing was re-parented", not "everything that
should exist exists" — the latter is Phase 5's per-transport count, and only a
test that knows the topologies can assert it.

Delete the capture once `verify_trace.py` has read it — the counts are printed to the
terminal and belong in the report, so the file is dead weight afterwards. Keep it only
if the verification **failed**, where it is the only record of what the service emitted.

Write the report from `templates/otel_conformance_report.md.tmpl` either way, with
the "Conformance checked on" row reading `not run — <reason>` instead of a weaver
version. A report that admits it did not measure is useful; one that fabricates a
clean result is worse than no report.

## Notes that cost time if rediscovered

- The default registry is cloned from GitHub on first use and takes ~30–40 s. A
  slow start is not a hang.
- `weaver` exits non-zero when any finding is a `violation`; `--fail-on none`
  makes it report-only. The script handles this so the report is always written.
- The raw `live_check.json` is large (hundreds of KB — 849 KB for the example
  service). Keep it next to the Markdown report so findings can be re-grouped.
- Most advisories hang off a metric's `data_points`, not off the entity. Any tool
  that walks the JSON must descend into `data_points[].attributes` too, or it
  silently reports a fraction of the findings. `scripts/conformance_report.py`
  does this and its group totals match `statistics.total_advisories`.
- A metric the registry does not know is reported as `missing_metric` ("Metric
  does not exist in the registry"), not as "missing required metric". Custom
  metrics hit this by design; they are not defects.

## Write the report

Start from `templates/otel_conformance_report.md.tmpl`, then append the generated
findings. `scripts/conformance_report.py` produces the findings half from the
JSON; the template covers the scope, versions and triage a script cannot know.

Fill in by hand:

- **this run's delta**: for each signal, the `signal_*` state at start
  (`absent`/`partial`/`present`) and what this run did (installed / finished /
  verify-only). A staged integration is normal; recording the delta keeps a later run
  from redoing work and from claiming credit for what an earlier run did.
- which signals and clients were **in scope** (from Phase 2), so an out-of-scope
  signal is not read as a defect
- the **library table**: every third-party client, its version, and whether it was
  instrumented by this skill, by team code, or left alone
- the exact module versions added, and the Go version the integration was built
  and validated on
- the ctx-propagation changes, including any `context.Background()` left on purpose
- the **production exporter** block and where it lives, and that no env vars were
  added to business code
- the Phase 2 structure decisions and the Phase 9 review table, each copied from the
  conversation with every decision filled
- for each finding group: fix now, defer, or accept with a reason

Do not delete findings you disagree with. If the team deliberately uses a name the
registry does not know, say "custom attribute, intentional" against it — the next
person needs to see the disagreement, not a clean-looking report.

Report location: `<docs>/otel-conformance-report.md` in the service — `<docs>` is
`docs/` or `doc/`, whichever the service already had — so it lives with the code and
can be regenerated. The name is fixed, not per-run: a second integration overwrites the
first rather than accumulating files nobody reads. The file is gitignored, because it
describes one run and is not a source asset.

Gate: the report exists and the findings were printed in the conversation. **Do not ask
the user to confirm they read them** — print the groups and continue to Phase 9 in the
same turn, because Phase 9 is where the decisions about them are made. The integration
is unlikely to be fully conformant on the first pass, so the final step is always
to hand over the list of deferred findings; the decisions are the user's, the
turn is not.
