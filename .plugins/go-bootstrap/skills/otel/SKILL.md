---
name: otel
description: Integrate OpenTelemetry into an existing Go service using the github.com/LinPr/go-bootstrap modules (logs, traces, metrics, plus net/http, gin, gRPC, resty, gorm, redis, Kafka and MongoDB instrumentation), then validate the emitted telemetry against the OpenTelemetry semantic conventions with weaver and write a conformance report. Use when the user asks to add tracing, structured logging or metrics, to correlate logs with traces, or says 埋点, 链路追踪, 接入 OpenTelemetry, 日志接入, otel 接入, otel 改造.
when_to_use: The repo imports or should import github.com/LinPr/go-bootstrap/otel, or the user asks for one consistent OpenTelemetry setup across Go services, or asks to check whether emitted telemetry follows the OTel semantic conventions.
---

# Integrate OpenTelemetry with go-bootstrap

You are wiring an **existing Go service** to `github.com/LinPr/go-bootstrap`. Work in
phases. Each phase ends in a gate; **passing a gate is permission to continue, not a
reason to ask**. When the only open question is "shall I do the next phase", do it — the
gate passed, so proceed in the same turn. Phase 2 is the one hard stop: write no code
until the user approves the plan, and ask for that approval with the question tool
rather than ending the turn on a sentence that waits to be answered ("Asking for a
decision").

The distinction the rest of this skill relies on:

| The open question | What to do |
| --- | --- |
| "Shall I continue to the next phase?" | **Continue.** Never ask: the gate passing is the answer |
| A scope or design decision only the user can make | Ask, as a question with options |
| A risk that needs their acceptance, or an invasive step | Ask, as a question with options |

Gates exist to catch failure, not to schedule check-ins. A phase whose gate passed and
that then prints "批准后开始 Phase 4" has turned a passing test into a prompt, and the
user pays a turn for every gate in a nine-phase run. Stop only where the answer can
change what the next phase writes.

The integration has three parts, all mandatory:

1. **Instrument** (Phases 3–7) — logs, traces and metrics, ending on a production
   exporter rather than stdout.
2. **Conform** (Phase 8) — measure the telemetry against the semantic conventions and
   hand over a written report. It will usually have findings; the point is to tell the
   user what to fix next, not to claim the work is clean.
3. **Review** (Phases 2 and 9) — Phase 2 asks the structural questions the Phase 0
   counters already answer, so the user decides them in the same sitting as the
   scope; Phase 9 adds only what the work itself revealed, plus the deferred items
   carried forward. Never a refactor inside this change unless Phase 2 approved it.

The skill is run repeatedly on the same service — logs first, traces later, metrics
after that. **Every run plans and writes only the delta** (Phase 0).

A run touches the service repository in exactly three ways outside the code: it writes
`<docs>/otel-integration-plan.md` and `<docs>/otel-conformance-report.md` under fixed
names — `docs/` or `doc/`, whichever the service already has — and appends both to
`.gitignore`, because they describe one run and are rewritten by the next. Everything
else it creates is scratch and is deleted before the hand-off. "Run artifacts" has the
resolution snippet, the ignore rule and the cleanup list.

## Phase −1 — Run the newest version of this skill

Before anything else, check whether the skill you are reading is stale. A plugin
install is a **copy** under `~/.claude/plugins/cache/<marketplace>/<plugin>/<version>/`,
pinned at a version; the copy you are executing was snapshotted when it was
installed and never updates itself. That version is whatever `plugin.json` says — this
plugin sets no `version`, so it is the git sha the marketplace was at, and the snippet
below compares against the sha. If the manifest ever gains a `version`, compare that
string instead; see "Versioning" at the end. An old copy is not a partial version of
this one — it is a different set of rules. A copy taken three commits ago can still
tell you to
write the plan to the repository root, or carry no artifact section at all, and you
will follow it faithfully because it looks like the skill.

```bash
claude plugin marketplace update go-bootstrap
claude plugin update go-bootstrap@go-bootstrap
```

**Run the first command even under time pressure — do not skip to the comparison.** It is
not a courtesy refresh: it is what makes the comparison mean anything. Auto-update is off
by default for a marketplace that is not one of Anthropic's official ones, so
`known_marketplaces.json` can hold a clone that is days behind while the cache matches it
exactly. Compare those two and both sides are equally stale, the check prints
`installed=… marketplace=…` with the same sha, and you conclude you are current when the
clone is several commits behind. The order in this section is load-bearing: update the
clone, then compare.

`version` is a commit sha (`5b6999322bc7`), not a semver, so compare it against the
marketplace checkout instead of trusting a number:

```bash
CURRENT=$(git -C ~/.claude/plugins/marketplaces/go-bootstrap rev-parse --short=12 HEAD)
INSTALLED=$(claude plugin list --json | python3 -c 'import json,sys
ps=[p for p in json.load(sys.stdin) if p["id"].startswith("go-bootstrap@")]
print(ps[0]["version"] if ps else "")')
echo "installed=$INSTALLED marketplace=$CURRENT"
```

If they differ, you are on an old skill. `update` prints "Restart to apply changes",
and that is literal: the text already loaded into this conversation does not change.
**Say so and stop** — do not finish an integration on the copy you are holding. Tell
the user to restart and run the skill again; the work so far (detection, the plan)
stays valid because Phase 0 reads the service, not this file.

If the commands fail — no network, marketplace not configured, the plugin installed
from a path rather than the marketplace — report what failed and continue. This skill
is still the best text available, but the hand-off must say the version was not
verified. Never pass `-y` to `update` to get past a prompt: a prompt means the
marketplace is asking you to accept something new, and that is a decision for the user.

### Do not delete old version directories by hand

An earlier version of this section told the agent to sweep
`~/.claude/plugins/cache/go-bootstrap/go-bootstrap/*/` and remove the stale ones. **That
was wrong, and it is worth understanding why**, because the same reasoning applies to
any cache that has an owner:

- **Claude Code already does it.** On update it writes `.orphaned_at` into the previous
  version directory and sweeps it 14 days later, so a session that already loaded the
  old text keeps working. A hand-rolled `rm -rf` skips that grace period.
- **`.in_use` marks a version a live session still has loaded** — possibly this one.
  Deleting it removes the skill file from under a running process.
- **`git rev-parse --short=12` is only the convention for a sha-derived version.** Once
  `plugin.json` sets `version`, the directory is named after that string instead, and
  a sha comparison prints every existing version as stale.

So: run the two update commands, report whether the installed version moved, and leave
the cache alone. `claude plugin prune` exists for removing auto-installed
dependencies, not version directories, and does not need to be involved.

## Hard rules

1. **Detect before you download.** Run `scripts/detect.sh` first. Add no dependency
   before you know the Go version, framework, logger and third-party clients.
2. **Never `@latest`, never an unpinned version.** go-bootstrap modules: the
   pseudo-version Go resolves for the ref. Instrumentation the service adds (gorm,
   redis, kafka, mongo, gin, grpc): **the service's own versions first** —
   `scripts/pick_version.sh` — and the `references/versions.md` pins only as fallback.
3. **Never start from `Config{}`.** Its `Enable` fields are `false` and silently
   disable every signal. Start from `bsotel.DefaultConfig()`.
4. **Never trust remembered signatures.** Check the installed API with `go doc` after
   the Phase 1 `go get`, or read the source at the `Dir` Phase 1 printed before that.
   If it disagrees with this skill, the installed code wins — say so in the hand-off.
   This applies to behaviour, not just signatures: an `Enable` flag that gates an
   `init*` function makes every side effect of that function conditional, so a
   description that says a resource is "always" created or registered is wrong
   whenever the flag can be false. Read the guard before repeating the word "always".
5. **Alias every import** — the package names collide with upstream ones:
   `bsotel`, `bshttp`, `bsgrpc`, `bsgin`, `bsresty`, `bslogbaggage`.
6. **`ctx` is the trace.** Every span and trace-linked log comes from the context
   passed in; `context.Background()` in a request path produces orphan telemetry that
   looks correct in isolation. **Exactly one `Extract` per process, in the middleware
   that creates the SERVER span** — `Extract` is `trace.ContextWithRemoteSpanContext`,
   so it *replaces* the current span rather than annotating the context, and a second
   one (a baggage helper registered after the span middleware, a defensive `Extract`
   in a dispatcher) silently turns every deeper span into a sibling of the SERVER span
   while every build, vet and test still passes. On `net/http` the same mistake is
   worse: `otelhttp` prefers a tracer from the request context, so a baggage helper
   that extracted first hands it a noop provider and the SERVER span is never created
   — no error, no span, metrics still exported. Read `references/context.md` — "One
   Extract per process", "On net/http the SERVER span can vanish instead of forking",
   and "The grep" — before Phase 5. `verify_trace.py --require-parented` catches the
   second-extract half of this and nothing else: it cannot see a span that was never
   created, so a deleted SERVER span passes it. Count server spans per transport
   yourself, or assert it in the service's test.
7. **Never instrument a library the user has not approved.** No recipe means ask in
   Phase 2; never swap in a lookalike package.
8. **Do not touch unrelated code.** No renames, no formatting sweeps, no upgrades
   beyond what the plan lists.
9. **Configuration comes from the service's config file — never from new env reads.**
   The observability block is one more section in the file the service already loads.
   Do not add `os.Getenv` for observability, not even so a test harness can redirect
   exporters: that is a second config channel production inherits silently. A tool
   that needs another endpoint (weaver, an e2e test) gets a **throwaway config file**
   via the service's own `-config` flag. Preserving an existing env-driven loader is
   fine; adding to it is not. `example/otelconf` reads no environment variable.
10. **Report in the shapes under "Reporting in the conversation".** Enumerable facts go
    in tables, gate results go in one line each, and every phase that stops says what
    it needs next. A finding the user has to reconstruct from a paragraph has not been
    reported, however accurate the paragraph is. **A phase that needs a decision asks
    for it as a question with options** — a gate that ends on "批准后开始 Phase 3" and
    waits for the user to type a reply is a stall, not a gate. **A phase that does not
    need a decision does not stop**: a passed gate is permission to run the next phase,
    so run it. Neither shape is optional — stopping to ask "shall I continue" is the
    same stall with a question wrapped around it.

## Run artifacts

Every run writes two Markdown documents into the service's **own** docs directory,
under fixed names, so a later run finds them instead of inventing a new pair:

| Document | Filename |
| --- | --- |
| the Phase 2 plan | `otel-integration-plan.md` |
| the Phase 8 report | `otel-conformance-report.md` |

Resolve the directory once, before Phase 2, and use that same answer in both phases:

```bash
for d in docs doc; do [ -d "$d" ] && { DOCDIR=$d; break; }; done
: "${DOCDIR:=docs}"
mkdir -p "$DOCDIR"
```

`docs/` wins when both exist, `doc/` is used when it is the only one, and `docs` is
created when neither does. The plan and the report always go there — never to the
repository root and never to a bare `otel-report/`, which leaves run artifacts
littered among the service's real directories.

```bash
touch .gitignore
grep -qxF "$DOCDIR/otel-integration-plan.md" .gitignore || cat >> .gitignore <<EOF

# go-bootstrap otel skill run artifacts (one pair per run, never committed)
$DOCDIR/otel-integration-plan.md
$DOCDIR/otel-conformance-report.md
.otel-report/
EOF
```

Both documents describe **one run** and are rewritten by the next one, so they are
**ignored, not committed**. Add those lines idempotently before writing the plan; the
`grep -qxF` guard means a re-run is a no-op. `.otel-report/` is the scratch directory
for the weaver files (`weaver.log`, `live_check.json`) and is never a deliverable.

Appending to a tracked `.gitignore` is expected — it is the one file this convention
changes for real, so list it under files changed in the hand-off. The two documents
themselves must never appear in `git status`; if one does, the ignore rule is wrong.

### Cleanup

Everything else the run creates is **scratch, and it is deleted before the hand-off**.
A log nobody will read is litter, and leaving it behind means the next run starts on
somebody else's leftovers:

| Path | What it holds | Disposition |
| --- | --- | --- |
| `/tmp/otel-run.log` | the service's stdout capture for the Phase 4/5/6 gates | delete at the end |
| the throwaway weaver config (`/tmp/otel-weaver.toml`) | exporter overrides for the harness | delete at the end |
| `.otel-report/` | `weaver.log`, `live_check.json`, the generated Markdown | delete once the report is copied to `<docs>` |
| every test written for this run — `*_test.go` files, scratch e2e harnesses, test servers, fixtures, golden captures | proof that the wiring works, not part of the service | delete before the hand-off, after the run passes (below) |
| `/tmp/weaver.tar.xz`, `/tmp/weaver-x86_64-unknown-linux-musl/` | installer leftovers | delete immediately after `install` |
| `~/.local/bin/weaver` | the tool itself | **keep** — it is installed, not a run artifact |
| `<docs>/otel-*.md` | the plan and the report | **keep** |

```bash
rm -rf .otel-report
rm -f /tmp/otel-run.log /tmp/otel-weaver.toml /tmp/weaver.tar.xz
rm -rf /tmp/weaver-x86_64-unknown-linux-musl
```

**The verification tests go too.** The cases that prove a span is parented, a record
carries the trace id or a metric is exported earn their place while the run is
happening; once the gates are green they are code the user never asked for, sitting in
a test suite that predates this change. Delete them before the hand-off — unless the
user asked to keep one, in which case it belongs in the service's existing suite, in
that suite's style, and the hand-off lists it. The default is to delete, and the
hand-off says what was removed.

The one exception is a run that **failed to measure** (weaver exit `1`): then
`weaver.log` is the only evidence of why, so keep `.otel-report/` and name the path in
the hand-off. A run with violations (exit `2`) still deletes it — the violations are in
the report, which is the deliverable.

`/tmp/otel-run.log` is reused by Phases 4 and 5, and again by Phase 6 when it re-proves
the gates on a throwaway stdout config, so delete it at the end rather than after the
first gate. If `-o` pointed somewhere other than `.otel-report/`, delete that path
instead. Never reach for `git clean -fd` to do this: it would take unrelated untracked
work with it.

## Reporting in the conversation

The user reads the conversation first and the files second, often not at all. A finding
that exists only in `<docs>/otel-integration-plan.md` has not been reported, and a
paragraph is the wrong shape for facts that have rows and columns. Four rules:

- **Answer in the user's language.** Whatever they wrote to you in — Chinese, English,
  either one mixed with code — is the language of your reply, including the tables,
  the gate lines, the questions, the findings and the hand-off. Do not switch to
  English because the rest of this skill is written in it: that is an artifact of where
  the rules live, not the language the user chose. Keep code, identifiers, file paths,
  commands, config keys and telemetry attribute names verbatim — translating
  `service.name` or `signal_trace` makes them unsearchable. Write the two artifacts in
  the same language, so the file and the conversation read as one report.
  **This includes the machine-generated half of the report**: pass the language to the
  generator (`weaver_check.sh -l zh`, or `conformance_report.py -l zh` when running the
  pieces by hand), because a Chinese transcript next to an English findings section is
  the same inconsistency in a place the user cannot edit. Weaver's own finding messages
  stay English either way — they have to match `weaver.log`.
- **Lead with the verdict.** One line answering "did it work" before any detail, and
  never open with process ("I ran `detect.sh`, then…").
- **Facts in tables, judgment in prose.** Anything enumerable — signals, modules, files,
  call sites, findings, decisions — is a table. Prose is for what a table cannot carry:
  why a choice was made, what it costs.
- **End with the next action.** What you need from the user, or what happens next, in
  one line. A phase that stops without it leaves them waiting. When the next action is
  a decision, it is a **question with options** ("Asking for a decision"), never a
  sentence inviting prose. When there is no decision to make, the line says which phase
  is running next — and you then run it. "Next: Phase 4" followed by the turn ending is
  the stall this rule exists to prevent.

What each phase prints:

| Phase | Shape |
| --- | --- |
| −1 | `installed=… marketplace=…`, then one line: current, stale, or unverified |
| 0 | the detection table, then the delta table with real values filled in |
| 1 | one row per module: `otel@<pseudo-version>`, and the `go` directive before → after |
| 2 | the 变更 table, the result paragraph, the 风险 table, the structure decisions, then the approval question |
| 3 | the config keys table: key, old value, new value |
| 4–6 | one gate line per signal, in the form below |
| 7 | a table of command → result, one row per command that ran |
| 8 | findings grouped by severity with their counts, the report path, then straight on to Phase 9 |
| 9 | only what Phase 2 could not see, plus the deferred items — blocks, twice: blank while asking, filled after |
| hand-off | the grouped list under "Final hand-off" |

A gate prints as one line, because someone scanning the conversation for trouble must
find it without reading around it:

```
Phase 4 gate: passed — 7 call sites migrated, 0 left on the old logger
Phase 5 gate: failed — 2 outbound calls still without a span, listed above
```

**A `passed` line is a hand-off to the next phase, not the end of the turn.** Print it,
then start the next phase in the same turn. Reading `Phase 4 gate: passed` at the top of
Phase 5's output is the whole transition the user needs; a turn boundary there buys
nothing and costs a click. Only a `failed` gate stops, and it stops to say what has to
change — the two cases that fail for want of a decision are the ones in "Asking for a
decision".

Report what the tool printed, not what you expected it to print. If `detect.sh` says
`signal_trace=partial`, the table says `partial`; do not soften it to "mostly done".

### When a table will not fit

A table is the right shape only while its cells are short. In a narrow terminal a wide
table is worse than no table: the cells are clipped mid-word and the reader gets
`Observationle` / `Proposed ch` and has to guess which column they are looking at. So
keep cells to a phrase, and when a column needs a sentence — the structure suggestions
in Phase 2 and Phase 9 are the usual offenders — print one block per item instead of a
row:

```
1. **9 个 *http.Client 各自构造**
   暴露原因：接入 trace 时 9 处重复改 Transport
   建议：抽 client.NewHTTPClient(timeout)，统一挂 otel Transport
   代价：~9 个文件
   决策：____
```

Same fields, same order, same numbering, read top to bottom needing no horizontal
space. Use the table when the answer is a word per cell and the block when it is a
sentence. Either way the report copies what you printed — one list written once, not a
second differently-worded version.

## Asking for a decision

A phase that must stop has to **ask**, not wait. Printing "批准后开始 Phase 3" and ending
the turn is a stall: the user has to invent the reply in prose, and the next phase
cannot tell a yes from a question about the plan. Every gate that needs a human answer
is a **question with options**, asked with the question tool, so the answer is one click
and arrives in a shape the next phase can act on.

**But most gates are not one of these.** A gate that passed is a statement about the
work, not a question to the user. The rule that follows from it is:

- **Continue by default.** If nothing in the phase revealed a decision only the user can
  make, run the next phase in the same turn. Do not ask "shall I proceed", and do not
  print a gate line and stop — a gate line at the top of the next phase's output is the
  whole report it needs.
- **Ask only what changes what the next phase writes.** Scope (which signals, which
  headers, which clients), an approval that unlocks code, an invasive step (a metric
  rename, raising the `go` directive), and a risk the user must accept. If the answer
  cannot change the next phase's work, it is not a question — it is a check-in, and
  check-ins are what this section exists to stop.

| Gate | What is asked | Shape |
| --- | --- | --- |
| Phase 2 scope | signals, headers, depth, exporter, structure candidates | one question per decision; multi-select when the answer is a set |
| Phase 2 approval | the plan, the risks, the structure decisions | single-select, two options |
| Phase 9 | now / follow-up / not at all, per item | one question per item |

Every other gate — Phases 0, 1, 3, 4–6, 7, 8 — has **no question**. It prints its gate
line and continues. Phase 8's read-back is not an exception: the findings were printed
in the conversation, so the user has already read them by the time Phase 9's questions
arrive, and asking them to confirm it buys a turn and answers nothing.

Rules for the approval gates:

- **Two options, never one.** `批准，开始 Phase 3` marked as the recommendation, and
  `我需要调整` with freeform input left enabled — the adjustment is the part you cannot
  enumerate. A lone `批准` option is a dead end for the user who disagrees, and they end
  up typing prose anyway.
- **Ask in the same message that prints the material.** Not the summary as prose here
  and the question later: the 变更 table, the 风险 table and the options are one
  message, so the user reads and answers in one place without scrolling back.
- **A gate with an unmet condition is not asked.** If a structure candidate still has
  no decision, ask that one instead — approving a plan with a blank in it is exactly
  what the gate exists to prevent.
- **Echo the answer.** Once the question returns, print the decisions in the shape the
  phase promised — the filled blocks, the filled `决策` lines, the gate line. The
  selected label is an input, not a report; the report still has to be written.
- **Batch them.** When the tool takes a list of questions, ask the Phase 2 set in one
  call. Five round trips for five answers the user can give in one sitting is worse
  interaction, not more careful.

If no question tool is available — a plain chat client, a scripted or non-interactive
run — print the same options as a numbered list with the same labels and wait for a
number. Do not fall back to a prose prompt: the options are the decision, and dropping
them drops what the user needs to choose.

## Phase 0 — Detect (read only)

```bash
bash scripts/detect.sh .
```

It prints `key=value` lines:

| Key | Use it for |
| --- | --- |
| `go_version`, `go_source`, `toolchain` | the ref in Phase 1; `go_version` is the `go` directive |
| `framework`, `logger`, `entrypoints` | which recipes apply, and the log migration scope |
| `dep_<lib>=<version> imported\|unused` | the third-party library table |
| `have_<module>`, `replace_<module>` | already-pinned go-bootstrap modules — reuse them |
| `instrumented` | what is already wired, per library |
| `signal_log` / `signal_trace` / `signal_metric` | the delta (below); the counts in parentheses are the evidence |
| `observability_config`, `obs_<signal>_enable` | the existing config block and each signal's flag (`unset` = no key) |
| `otel_providers_calls` | `NewOtelProviders` call sites — more than one per process is a defect |
| `http_clients_constructed`, `with_context_calls`, `slog_set_default_calls`, `metrics_handler_sites` | Phase 2 structure candidates (below) |

Also open `go.mod`, the `main` package and the existing config loader.

### Plan the delta, not the whole integration

| `signal_*` | Meaning | This run |
| --- | --- | --- |
| `absent` | nothing wired | full install: dependencies, config, wiring, call sites |
| `partial` | half there — providers but no `XxxContext` call sites, or call sites still on another logger; server spans but uninstrumented outbound calls | **finish the missing half only** |
| `present` | wired end to end | run that signal's gate, then say "already integrated" |

`obs_<signal>_enable` is what the user asked for; `signal_*` is what the code does.
Plan against the difference. Metrics are push-only: the configured exporter is the whole
delivery path, and nothing has to be added to the HTTP surface for them. A service with
`native_prometheus>0` additionally has its own scrape endpoint, and that — not the
`/metrics` handler — is what needs the Phase 2 question.

- **Never install a boundary twice.** A second `otelhttp.NewHandler` double-counts
  every request; a second `slog.SetDefault` replaces the bridge and drops wrappers
  installed after it; a second database plugin registers its callbacks twice.
- **Reuse pinned modules.** If `have_otel` is set, keep that version.
- **Config is additive.** Add or flip only the keys the new signal needs; never reset
  another signal's `enable`.
- **Reuse the existing settings type and mapping** (Phase 3). One config type, one
  mapping, one `NewOtelProviders` per process.

**Print that delta table with the real values filled in before moving on**, one row per
signal, plus a one-line verdict naming the framework, logger and Go directive. Do not
paste `detect.sh`'s `key=value` output raw: forty flat lines are unreadable and the
delta is what the user is approving. Nothing else from Phase 0 needs printing.

Gate: `go_version` is **1.23 or newer**. Older: stop, and recommend upgrading the `go`
directive as the user's decision. Never edit `go.mod` to a version the service's own
build cannot produce.

Gate: the third-party library table is ready for Phase 2, with a recipe column:

| `detect.sh` key | Library | Instrumentation (published by) | Recipe |
| --- | --- | --- | --- |
| `dep_gorm` | `gorm.io/gorm` | `gorm.io/plugin/opentelemetry/tracing` (gorm) | `recipes/gorm.md` |
| `dep_redis` | `redis/go-redis/v9` | `redis/go-redis/extra/redisotel/v9` (go-redis) | `recipes/redis.md` |
| `dep_kafka` | `twmb/franz-go` | `twmb/franz-go/plugin/kotel` (franz-go) | `recipes/kafka-franz-go.md` |
| `dep_mongo` | `go.mongodb.org/mongo-driver` v1 | `otelmongo` (OpenTelemetry contrib) | `recipes/mongo.md` |
| `dep_mongo2` | mongo-driver v2 | — the v1 monitor does not compile | **none** |
| `dep_sqlx`, `dep_pgx`, `dep_mysql`, `dep_kafka-sarama`, `dep_amqp`, `dep_elastic` | — | — | **none — the user decides** |

**Which instrumentation to use.** Two sources are official, and they rank equally:

- **the library's own instrumentation**, published by its maintainers — gorm's
  `tracing` plugin, go-redis's `redisotel`, franz-go's `kotel`;
- **OpenTelemetry's contrib packages** — `otelhttp`, `otelgin`, `otelgrpc`,
  `otelmongo`.

When both publish one for the same library, neither wins by default: keep the one the
service already uses, otherwise put both in the Phase 2 question and let the user
choose.

**No official instrumentation: the user decides.** Never pick a third-party wrapper
(a personal or vendor repository wrapping the library): its maintenance cannot be
vouched for. Ask in Phase 2 whether to leave the client uninstrumented, use a package
the team chooses and owns, or write a thin `otel.Tracer` wrapper — and name no
package. No answer means uninstrumented, and the report says so.

For a library not in this table, look in both places — the library's repository (its
`extra/` or `plugin/` directory, its docs) and OpenTelemetry contrib. The ctx rules
hold whatever is chosen (`references/context.md`).

## Phase 1 — Pick a ref and resolve it

Pick the ref from `references/versions.md` (`>= 1.26.10` → `@main`, `1.23`–`1.26.9` →
`@go-1.23`). Resolve before touching `go.mod`:

```bash
go mod download -json github.com/LinPr/go-bootstrap/otel@<ref> | grep -E '"(Version|Dir|Error)"'
```

Gate: a `Dir` and no `Error`. Record `Version` — that pseudo-version is what you pin.
`requires go >= ...` means the wrong ref; go back to the table, never raise the
service's Go version.

Then require the modules. `go mod download` only fills the cache, and `go doc` fails on
a module that is not required:

```bash
go get github.com/LinPr/go-bootstrap/otel@<pseudo-version>
go get github.com/LinPr/go-bootstrap/http@<pseudo-version>    # only what Phase 2 uses
go mod tidy
go doc github.com/LinPr/go-bootstrap/otel
```

Then choose each instrumentation module the plan needs against the service's own
dependencies — after the `go get` above, since the OTel version it brings in is one of
the constraints:

```bash
bash scripts/pick_version.sh github.com/twmb/franz-go/plugin/kotel github.com/twmb/franz-go
```

Pass the package the code imports (`gorm.io/plugin/opentelemetry/tracing`), not only
the module. `source=service` keeps the version already in `go.mod`;
`source=compatible` is the newest release whose simulated `go get` moves neither the
Go directive, nor a direct requirement, nor OTel;
`source=none` falls back to the `references/versions.md` pin, and the upgrade that pin
implies goes into the plan's risks. The invocation for every library is in
`references/versions.md`.

Gate: `go doc` prints the package, and the `go` directive in `go.mod` did not move.
**Do not continue until this passes**: every later API check (hard rule 4) runs
against what `go get` installed.

## Phase 2 — Decide with the user, write the plan, then stop

### Questions

Use the question tool, **one decision per question**, multi-select when the answer is
a set. Give every member of a set its own option and never merge two into one line
("logs + traces"): a bundled option hides the trade-off and cannot be half-accepted.
Ask them all in one call — see "Asking for a decision" for the gate shape and for what
to do when no question tool exists.

Mark a recommendation on the individual option it applies to — `(推荐)` after that
option's label — never on a combined row. Preselect exactly the recommended options
and leave an option with no recommendation unselected, so the default answer is the
plan's advice and the user only unticks what they disagree with. The reason for each
recommendation goes in that option's description.

- **Signals** — multi-select, exactly three options, one per signal: `logs`, `traces`,
  `metrics`. No combined options; any subset is valid. `metrics` needs no route: the
  provided meters are pushed to the collector through the same exporter as the other
  signals, so choosing it never adds `/metrics` to the service.
- **Go directive** — only when it must change; name the current value.
- **Request headers on logs** — which headers (request id, tenant id, correlation id)
  go onto every record. Never guess: the name depends on the gateway. Empty is valid.
  The answer becomes a **literal in the code** (the `WithBaggageMembers(...)` call
  site), never a config key — see "Baggage is code, not configuration" below.
- **Instrumentation depth** — multi-select, one option per boundary with a recipe
  (`server span`, each outbound client family, redis, kafka, mongo).
- **Clients without a recipe** (sqlx, sarama, ...) — one question per client. Offer every
  official instrumentation that exists — the library's own and/or OpenTelemetry
  contrib, each named with who publishes it — as equal options. Otherwise: leave it uninstrumented, a package the team picks and maintains, or
  a thin `otel.Tracer` wrapper — and suggest no third-party package. Whatever the
  user names, confirm its API with `go doc` before using it.
- **Existing Prometheus metrics** (only when `native_prometheus>0` or the service
  already registers a `/metrics` handler) — one yes/no: migrate the existing
  instruments to OTel under their current names?
  - **yes** — replace each instrument with the matching `otel.Meter` call, keep the
    name, keep `metric.enable: true`. The values then push to the collector like every
    other metric.
  - **no (recommended when dashboards and alerts are live)** — leave the Prometheus
    instruments, their registration and their `/metrics` handler exactly as they are,
    and set `metric.enable: false`, so `NewOtelProviders` builds no second reader and
    the exporter ships no duplicate series.

  A service with no Prometheus instruments is not asked: it gets the push setup by
  default. Never add or ask about a `/metrics` route for a service that has none, and
  never fold a rename into this question — see `references/migration.md`.
- **Production exporter** per signal — `http` or `grpc`, and the collector address. If
  unknown, plan `http` with a placeholder that must be filled before deploy.

Count the log call sites to convert when the service is not on `slog.XxxContext`; it
is usually the largest part of the diff.

### Structure, asked now rather than at the end

Phase 0 already counted the shapes that make instrumentation awkward. Those counts are
cheap to read **before** the plan is written and expensive to report afterwards: a user
who approves a plan and then, six gates later, is handed "nine `http.Client` values
could be one factory" has to re-decide the scope of work they thought was settled. Ask
now, put the answers in the plan, and implement them inside this change — they are part
of the approved work, not a follow-up.

**Scope: the shape of the otel integration, and nothing else.** A candidate qualifies
only if leaving it alone makes the instrumentation worse — more copies of the same
wiring, a `ctx` that cannot reach a span, telemetry that a later change will silently
drop. Functional refactors, performance work, error-handling cleanups and things a
linter would catch are **not** candidates here: this change instruments a service, it
does not improve it (hard rule 8).

The four `detect.sh` counters map to one candidate each; ask about the ones above 1:

| Counter | Candidate |
| --- | --- |
| `http_clients_constructed` | N clients built the same way → one shared constructor that installs the otel `Transport` |
| `with_context_calls` | `WithContext(ctx)` repeated at each call site → a scoped helper carrying the `ctx` |
| `slog_set_default_calls` | More than one process-wide logger → one `SetDefault`, so the bridge survives the baggage handler |
| `metrics_handler_sites` | More than one `/metrics` registration → one handler, no double registration. A count of 0 is normal and needs no work: OTel metrics push, they do not need a handler |

The counters are hints, not verdicts: a count of 2 may be deliberate. Form the
candidate and let the user decide; do not present a counter as a defect.

Print them in the **same message as the scope questions**, as blocks in the form under
"When a table will not fit" — the user is making one set of decisions, not two:

```
1. **相互独立的 9 个 *http.Client**
   暴露原因：接入 trace 时，9 处各改一遍 Transport
   建议：抽 client.NewHTTPClient(timeout)，统一挂载 otel Transport
   代价：~9 个文件
   决策：____
```

Ask `现在做` / `后续跟进` / `不做，因为…` per item, and carry every answer into the
plan — `现在做` becomes a row of the 变更 table and the files it touches, so the
estimate is honest. Anything the user defers is still open, and Phase 9 has to list it.

A structure candidate **not** in the four counters can appear here too, if Phase 0 read
the code and saw one — but it must pass the scope test above. Say what it costs. Do not
batch it into Phase 9 as a surprise.

### Baggage is code, not configuration

The set of baggage keys written onto log records is **fixed per service**: it is decided
once, when the service's gateway and header names are known, and it does not vary by
environment. Hard-code it at the single `WithBaggageMembers(...)` call site instead of
exposing a `baggage_members` setting:

- it is not a `bsotel.Config` field, so a config key for it would invent schema the
  library does not own — the exact mistake the schema section above forbids
- an environment-varying list invites production to differ from staging on which
  request ids appear in logs, and nothing validates that the names still match the
  gateway
- whether baggage is propagated over HTTP/gRPC at all is also a fixed property of the
  boundary middlewares (`bsgin`, `bsgrpc`, `bsresty`), not a runtime toggle

**It goes on the log record, never on the resource.** `slogbaggage` calls
`record.AddAttrs`, which is the only correct place for it. Baggage values are
per-request — a request id, a user id, a tenant id — and that is unbounded, so a
resource attribute would put a different `resource` on every export batch. Backends that
index resource attributes (most do, because a resource is supposed to be low-cardinality
and constant for the process lifetime) would then create one series or index entry per
request. Never move these values into `Config.ResourceAttributes`, and never work around
a missing attribute by stuffing it into `ServiceName`, `ServiceVersion` or a resource
key. If a record does not carry the member, the fix is on the producer side — the header
never reached baggage — not a relocation to the resource.

So: ask the Phase 2 question, then write the answer as a literal. Do not add a field to
the service's config struct for it, and do not add one to `bsotel.Config`.

### The plan

Write **`<docs>/otel-integration-plan.md`** — `<docs>` resolved under "Run artifacts"
above — and **print the summary in the same message**, so the user can approve without
opening the file. "Short" is about length, not shape: it is three blocks, in this
order, and a wall of prose is not one of them.

**变更** — a table, one row per area, so the shape of the change is visible before any
sentence is read. Keep `Area` and `Files` to a phrase; the other two can run to a short
clause but not a sentence:

| Area | Now | After | Files |
| --- | --- | --- | --- |

**结果** — two or three sentences: what a request looks like once this lands, and what
the user will see in the collector afterwards.

**风险** — the table from "Risks" below, with every row that needs an answer marked.

The file states:

- **the delta table** first: signal → `signal_*` state → install / finish / verify-only
- **the structure decisions**: every candidate from "Structure, asked now", its
  decision, and — for `现在做` — the files it touches. A deferred one stays listed
  with its reason, because Phase 9 restates it rather than rediscovering it
- signals enabled, with the debug and production exporter for each
- modules to add with exact versions and each one's `source` (`service` /
  `compatible` / fallback pin), and pinned modules reused as-is
- the third-party library table: version, recipe yes/no, decision
- every file that changes, every config key added or flipped
- the log migration: logger, call-site count, baggage members
- the metrics decision (`references/migration.md`): push by default; for a service
  that already has Prometheus metrics, the answer to the one migration question and
  the `metric.enable` it implies. No `/metrics` route is added either way
- ctx-propagation changes: functions gaining a `ctx`, `context.Background()` removed
- what the operator supplies (endpoint, headers) and what is out of scope

### Risks

Put a **风险** section in the plan and the summary, as a table rather than a bullet
list — the question it has to answer is "which of these needs me?", and that is a
column:

| Risk | Impact | Needs your answer? |
| --- | --- | --- |

At least these rows, omitting none that applies:

- changing the `go` directive (the service's CI must produce that toolchain)
- new dependencies and the transitive upgrades they drag in
- ctx gaps: functions that need a `ctx` parameter, and how many callers change
- instrumentation that emits more than asked (a client plugin that also registers
  metrics when metrics were declined)
- the stdout → collector switch, the change most likely to drop telemetry silently
- dashboards and alerts affected by any metric rename

`Needs your answer?` is `yes` or `no — proceeds by default`. Never decide an invasive
one silently, and never leave the column blank. If `Impact` will not fit in a phrase for
some row, use the block form from "When a table will not fit" rather than letting the
table wrap — the point of the column is that it can be scanned.

### Approving the plan

After the summary is printed, ask for approval **as a question in that same message**:

```
question: 这份计划可以执行吗？（变更 4 项，风险 2 项需要你确认）
options:
  ✓ 批准，开始 Phase 3        (recommended)
    我需要调整
```

`我需要调整` keeps freeform input enabled — what needs adjusting is the one thing the
skill cannot enumerate. Resolve the adjustment, rewrite the plan, ask again; do not
start Phase 3 on a partial yes.

A row of the 风险 table marked `Needs your answer? = yes` is a **separate question per
row**, asked in the same call, before this one. The plan approval is not a place to
sweep up undecided risks.

Gate: the plan file exists, the summary, risks and structure decisions were printed,
the approval was **asked as a question** (`批准，开始 Phase 3` / `我需要调整`), and the
answer was to approve. Do not end the message on "批准后开始 Phase 3" and wait for prose.
A structure candidate left with no decision blocks the gate — `后续跟进` is a decision,
silence is not, and a plan approved with a blank in it does not pass.

**Once the answer is to approve, Phase 3 runs immediately in the same turn.** This is
the only gate whose passing produces a code-writing run, so it is also the one place the
user expects the work to start without being asked a second time. Phases 3 to 9 then run
gate to gate without further check-ins — the questions in Phase 9 are the next ones the
user sees.

## Phase 3 — Configure and initialize, without a wrapper

`main` calls `bsotel.NewOtelProviders` directly, once. **Do not generate an
`internal/observability` package with `func Init(ctx) (func() error, error)`**: it hides
the mapping and adds a second schema to keep in sync. If `observability_config` already
names a settings type and mapping, extend them instead of generating new ones.

### The service owns the schema; the library does no deserialization

`bsotel.Config` and its sub-structs have **no struct tags**, by design. Decoding a file
straight into them leaves every multi-word field at zero with no error — measured:
`service.name = "go-bootstrap"`, `sampling_ratio = 0`. The service decodes with
**whatever loader it already uses** and maps field by field:

- an existing `conf` package / `LoadConfig` → add an `observability` block there
- env-only service → map from its existing env loader (hard rule 9: add no new reads)
- no config layer → take the values as parameters
- never add a config library to `go.mod` for this integration

Read `references/config.md`'s "Merge semantics" before writing the mapping: `bool`
fields are assigned directly, zero numerics keep the default, an empty `ServiceName`
silently becomes `go-bootstrap`. Keep the mapping one line per field, with no defaults
of its own — defaults belong to `DefaultConfig()`.

Two references share the same shape and method names — `Validate()`, `ToOtel()`,
`InitLogging()` — so code from either reads the same:

| | `templates/otel_config.go.tmpl` | `example/otelconf` |
| --- | --- | --- |
| use when | the service has no config layer yet; copy it | you want to see it wired to a real file |
| input | a `Settings` struct the caller fills | `config.yaml` + `Load` (yaml.v3, only because the example has no other loader) |
| tags | none | `yaml`, because it parses a file |

### Schema

A **top-level** `observability:` section, sibling of the service's others:

```yaml
observability:
  service_name: orders-api
  service_version: 1.0.0
  trace:
    enable: true
    exporter: http                    # stdout | http | grpc
    remote_addr: http://collector:4318/v1/traces
    sampling_ratio: 1.0
  metric:
    enable: true
    exporter: http
    remote_addr: http://collector:4318/v1/metrics
    interval_seconds: 30
    enable_runtime_metrics: true
  log:
    enable: true
    logger: slog
    exporter: http                    # also file | file_json | file_otlp_json
    remote_addr: http://collector:4318/v1/logs
    level: info                       # debug | info | warn | error
```

**Every key above is a field of `bsotel.Config`, and the list is closed.** If the
library has no field for something, it is a code decision — not a new config key in the
service's file. Do not widen the schema with invented switches.

When the integration genuinely needs a value the library does not model, **finish the
integration first** and raise the extra field in Phase 9, saying why it could not be
known in Phase 2; the user decides whether the codebase takes a new setting. Never add
one silently, and never
route a fixed per-service behaviour through configuration just because it happens to be
a list — see "Baggage is code, not configuration" under Questions.

- one `enable` per signal, so a declined signal is off on purpose
- `Validate()` rejects an empty `service_name`, an unknown `exporter`, and any `logger`
  other than `slog` — the library accepts all three and misbehaves later
- `http` takes a full per-signal URL, `grpc` takes `host:port`; **both are plaintext**
  (`WithInsecure()` is hard-coded)
- full field list, rotation and headers: `references/config.md`

### Wire it into `main`

```go
settings := loadSettings(path)      // the service's own loader
if err := settings.Validate(); err != nil {
    return fmt.Errorf("config: %w", err)
}
if _, err := bsotel.NewOtelProviders(settings.ToOtel()); err != nil {
    return fmt.Errorf("initialize otel: %w", err)
}
settings.InitLogging()              // baggage wrapper; must run after NewOtelProviders
defer func() {
    ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
    defer cancel()
    if err := bsotel.ShutdownOtelProvider(ctx); err != nil {
        fmt.Fprintf(os.Stderr, "observability shutdown: %v\n", err) // slog is gone here
    }
}()
```

Once, before the server starts, with the shutdown deferred first so it runs last.
Startup and shutdown failures go to `os.Stderr`: after shutdown slog writes nowhere.

Show the wiring as a **small diff, not the whole function** — the reader needs to see
where the four calls sit relative to the server start, and a fifty-line `main` hides
that. Then a table of the config keys you added or flipped, `key | old | new`.

Gate: `go build ./...` passes, and changing `service_name` in the file changes the
exported resource.

## Phase 4 — Route logs into OTel

`signal_log=present`: no logging work. Do not call `slog.SetDefault` again or rewrap
the handler; run the gate and move on. `partial`: finish only what is missing.

**`slog` is the bridge.** `NewOtelProviders` installs it and calls `slog.SetDefault`.
`zap` works but is never offered as an equal option — only when the service is on zap
everywhere and converting is out of scope, stated in the plan. `logrus` and `logr` are
accepted by the config and install nothing: refuse them, and offer migration to slog.

**The call sites are the work.** A record without a request `ctx` carries no trace id,
whatever the handler. Converting to `slog.XxxContext(ctx, ...)` — the rules, the sweep
order, the leftover grep, and the request-header (`slogbaggage`) setup — is in
`references/migration.md`.

Gate: `go build ./...`, then capture one real request:

```bash
go run ./cmd/api > /tmp/otel-run.log 2>&1     # trigger one request, then stop it
python3 scripts/verify_trace.py /tmp/otel-run.log --require-log
```

Non-zero exit means no record carries a trace id.

## Phase 5 — Instrument the boundaries

Load the recipes that match Phase 0 **and** the approved table, only for boundaries
`signal_trace` reports missing. Wrapping an instrumented boundary again is a defect.

| Detected | Recipe |
| --- | --- |
| `net/http` server or client | `recipes/net-http.md` |
| gin | `recipes/gin.md` |
| gRPC | `recipes/grpc.md` |
| resty v3 | `recipes/resty.md` |
| `dep_gorm` / `dep_redis` / `dep_kafka` / `dep_mongo` imported | `recipes/gorm.md` / `redis.md` / `kafka-franz-go.md` / `mongo.md` |

The modules are independent; do not invent glue between them. A client with no recipe
(`sqlx`, raw `pgx`, `sarama`, `amqp`, Elasticsearch) gets official instrumentation (the library's own or OpenTelemetry contrib) if one
exists and the user approved it, otherwise exactly what the
user chose in Phase 2, reported as team-chosen — or stays uninstrumented.

**The service's own metrics** follow the Phase 2 decision; the two cases and the exact
`metric.enable` each one implies are in `references/migration.md`. OTel metrics cost
nothing here: they are exported by the provider and never need a handler. A service
that keeps its Prometheus metrics keeps its `/metrics` handler too — with
`metric.enable: false` and nothing else changed.

Gate: no `context.Background()` / `context.TODO()` left in non-`main` packages except
shutdown paths, **and one `Extract` per inbound path** — both greps are in
`references/context.md`. Then one request end to end:

```bash
python3 scripts/verify_trace.py /tmp/otel-run.log \
  --require-log --require-server-span --require-client-span --require-parented
```

Exit 0: a server and a client span share a trace, spans are linked, a log carries
the trace id, and no span is a sibling of the SERVER span it should hang under.
`shared_server_client_traces=0` means an outbound call dropped the ctx;
`forked_spans=1` means something extracted the traceparent a second time
(`references/context.md` "One Extract per process").

Know what the script is proving before you report it. It checks **causality within
one process** — a span this process emitted is parented by a span this process
emitted, SERVER spans excepted — which is a rule that holds for any topology, so
the same command works on every service. It does **not** know the call graph. It
cannot say that a request should have produced both an HTTP and a gRPC SERVER
span, and it cannot see a span that was never created. So "the trace has the right
shape" is not what exit 0 means; it means **nothing was re-parented**.

The missing-span half is yours to check, and it is not optional:

The script cannot see a span that was never created, so read `server_spans=` against
the transports you wired: a `net/http` service whose baggage helper extracted before
`otelhttp` loses its SERVER span outright while `spans=` still looks healthy. Every
transport you instrumented must contribute a server span; if one did not, see
`references/context.md` "On net/http the SERVER span can vanish instead of forking".
When the service has a test harness, that count belongs in it rather than in one
person's reading of a log — assert a SERVER span per transport and "no span hangs
off a parent the capture never emitted". `example/e2e` in `go-bootstrap` is the
worked version. Write that assertion as a temporary test for this run and delete it
with the other scratch files, unless the user asked to keep it — the cleanup rules
are under "Run artifacts".

Print the gate line and the script's own counters — `spans=… shared_server_client_traces=… forked_spans=…`
— as they printed. When a gate fails, lead with the failing line and list the offending
call sites as rows, `file:line | what is missing`; do not describe them in a paragraph
the user has to parse into locations.

## Phase 6 — Production exporter

stdout is for the wiring gates, not a deployment. Write a **production config block**
for the enabled signals with the Phase 2 exporter:

- `http`: per-signal URLs `http://<collector>:4318/v1/{logs,traces,metrics}`
- `grpc`: one `<collector>:4317` for every signal
- `headers` per signal if the collector needs auth; `log.pretty: false`; a real level
- put it in the service's config file (or its existing `*.prod.*` variant), keep the
  stdout block as a commented local-development variant, and show it in the hand-off
- say out loud that the exporters are plaintext even with `https://`
- metrics push through the configured exporter like every other signal; nothing is
  added to the HTTP surface. A Prometheus reader is registered whenever
  `metric.enable` is true — it has no switch of its own, and it is harmless while
  nothing serves it. Only a service that already serves `/metrics` exposes it, and
  only after the Phase 2 question; there, say which handler now owns the route

Gate: telemetry arrives at the collector, and an existing `/metrics` answers exactly
as it did before this change.

Name the check you used and what it showed in one line — "collector query UI: 3 traces
for the smoke request", or "re-ran `verify_trace.py` on a throwaway stdout config:
exit 0". "Verified" on its own is not a result.

**Then re-prove Phases 4 and 5.** Switching exporters is the change that drops
telemetry silently: a wrong address, a `host:port` given to the HTTP exporter, a
collector that accepts and discards. `verify_trace.py` parses **stdout-exporter JSON
only** — an OTLP/JSON collector dump nests spans under `resourceSpans` and reports
`spans=0`. So either re-run the gates on a throwaway stdout config, or check in the
collector's query UI, or point a throwaway config at a local OTLP receiver (the
Phase 8 weaver listener works) — and say in the hand-off which one you used.

## Phase 7 — Build and vet

```bash
go build ./... && go vet ./...
go test ./...          # if the service has tests
go test -race ./...    # services with concurrent handlers
```

Gate: all green, **and the temporary OTel tests are gone**. Delete the run's test files
after the suite passes, then re-run `go build ./... && go vet ./...`, `go test ./...`
and `git status --short` — the existing suite must still pass without them, and no
scratch test may remain as an untracked or staged file. A test the user asked to keep
is the exception; it lives in the service's suite and appears in the hand-off. A
staged run still re-runs the Phase 4/5 gate for signals that were `present` at the
start — adding one signal must not have changed another.

Report the commands as a table, `command | result`, one row each, passing or failing.
A run where everything passes is four short rows and reads in a glance; a paragraph
saying "build and tests pass" leaves the reader unsure what actually ran.

## Phase 8 — Conformance check with weaver

Follow `references/conformance.md`: install (musl `.tar.xz`), run
`scripts/weaver_check.sh -l <en|zh>` against a throwaway config, read the exit code, write
the report from `templates/otel_conformance_report.md.tmpl`. Pass the language the user
held the conversation in, so the generated half of the report matches the half you write
by hand. If weaver cannot run, report it as not run with the reason. **Never write a
conformance result you did not measure.**

Gate: `<docs>/otel-conformance-report.md` exists under its fixed name, says honestly
whether weaver ran, and the findings were printed in the conversation grouped by
severity. **Then continue to Phase 9 in the same turn** — the findings are in front of
the user, and Phase 9 is where they decide about them, so a "did you read it?" prompt
here only adds a turn. Run the cleanup block from "Run artifacts" — except on weaver
exit `1`, where the log is the evidence.

Print the findings in the conversation, grouped by severity, as counts first and rows
second — the user is deciding whether this run is good enough, and that is a question
about proportions, not about any single finding:

```
weaver: ran, exit 2 — 3 error(s), 9 warning(s), 41 informational
```

Then a table of the error and warning groups, one row per group, with a representative
attribute and the count. Informational findings stay in the report; say how many there
are and do not list them. If the run could not be measured, the first line says so and
the reason takes the place of the counts.

## Phase 9 — Review what the code should change next

Structural suggestions belong in Phase 2 ("Structure, asked now rather than at the
end"), where the user decides them alongside the scope, and where the accepted ones
were implemented as part of this change. This phase is **not** a second pass over the
same question. It carries exactly two things:

1. **What Phase 2 could not see** — a shape that only became visible once the work was
   done. The usual cases: a `ctx` gap found while instrumenting a call site, a
   duplicate wiring point discovered during Phase 3, a setting the library does not
   model (see "Schema"), a log call site that had no `ctx` within reach. These are
   real surprises, not the counters Phase 0 already printed. If a candidate was in the
   Phase 0 counters and the user already answered it, **it does not appear here**
   unless the answer was `后续跟进` — then it reappears as carried-forward, with the
   decision it already has.
2. **The deferred list** — every Phase 2 item the user marked `后续跟进`, restated with
   the same `决策` value, so a later run finds it instead of rediscovering it.

Nothing else. In particular, do not use this phase to reopen a request the user
declined, and do not add a candidate whose value is "the code would be cleaner" — the
test is whether the otel integration is worse without it.

**Scope guard.** A suggestion here must be about the telemetry's organisation: where a
`ctx` comes from, where a `Transport` is installed, where a logger is built, whether one
construction site should serve several. A finding about business logic, query
performance, naming, or a utility function is out of scope even when the
instrumentation work made it obvious — note it is out of scope, or say nothing. Hard
rule 8 applies until the end.

For each: the current shape, why instrumentation exposed it, the proposed change, its
cost. Then **ask** it — one question per item, `现在做` / `后续跟进` / `不做，因为…`,
freeform enabled for the third so the reason is captured — rather than listing the
items and waiting for a prose reply.

**Print every suggestion in the conversation itself**, as its own block in the reply
that also asks the questions — the user must see the list without opening the report,
because these are decisions only they can make. Six fields with a sentence among them
will not fit a terminal (see "When a table will not fit"), so one block per item:

```
1. **相互独立的 9 个 *http.Client**
   暴露原因：接入 trace 时，9 处各改一遍 Transport
   建议：抽 client.NewHTTPClient(timeout)，统一挂载 otel Transport
   代价：~9 个文件
   决策：____
```

Keep `#`, `观察`, `暴露原因`, `建议`, `代价`, `决策` in that order whatever the width —
the fields are what make two runs comparable. A table is acceptable only when every
cell is a short phrase and the whole row fits in about 100 columns; when in doubt use
the blocks, which never break.

When Phase 9 has nothing new, **say so in one line** and print the carried-forward
deferred list. An empty phase that says "no new findings" is a result; padding it with
restatements of settled decisions teaches the user to skim it.

Leave `决策` as `____` while asking. After the answers, print the same list again with
`决策` filled — `现在做` / `后续跟进` / `不做，因为…` — so the last thing in the
conversation is the agreed list. The report carries the same items and the same
`决策` values, as a table: one list written once, not a second differently-worded
version.

Gate: every numbered item carries a decision — `now`, `follow-up`, or `no` with the
reason — no item duplicates a settled Phase 2 decision, and the filled list was printed
in the conversation. Each decision was **asked as a question** in the message that
printed the blocks, not collected from prose.

## Final hand-off

Close with a **grouped** list, not one flat run of twelve bullets — the user skims this
looking for the two or three items that need them, and a single list buries those
evenly among the rest.

**What changed**

- modules and exact versions added; the Go version validated on
- the delta this run applied, per signal
- files changed; config keys added or flipped — and confirm **no** env read was added
- signals enabled with debug and production exporter; signals declined
- third-party clients: version, instrumented or not, why
- ctx changes, and any `context.Background()` kept on purpose

**What to read**

- the conformance report path and the three or four finding groups that matter most
- both run artifacts by their fixed names under `<docs>`, and that they are gitignored
  rather than committed — say which directory was used when it is `doc/`, not `docs/`
- the Phase 2 structure decisions and the Phase 9 list, with every decision filled

**Housekeeping**

- that the scratch files were removed (`.otel-report/`, the run log, the throwaway
  config, and every test file written for the run), or where `weaver.log` was kept and
  why the run could not be measured
- that `go test ./...` still passes after those test files were deleted

**Still open**

- what the collector or platform team must confirm
- any place the installed API differed from this skill

## References

| File | Read it when |
| --- | --- |
| `references/versions.md` | Phase 1 — the ref, the version policy, and the fallback pins |
| `references/capability-matrix.md` | the service is on `@go-1.23` |
| `references/config.md` | Phase 3 — merge semantics, defaults, every field |
| `references/context.md` | before Phase 5 — ctx per layer, and the grep |
| `references/migration.md` | Phases 4–5 — log call sites, request headers, metrics |
| `references/conformance.md` | Phase 8 |
| `references/pitfalls.md` | before the hand-off — the silent-failure checklist |
| `references/api-surface.md` | only when neither `go doc` nor the module source is readable |
| `recipes/*.md` | Phase 5, one per detected boundary; `recipes/logging.md` for bridge internals |
| `templates/otel_config.go.tmpl` + `_test.go.tmpl` | Phase 3 — the settings type, mapping, and the test that the values arrive |
| `templates/otel_conformance_report.md.tmpl` | Phase 8 |
| `scripts/detect.sh` · `pick_version.sh` · `verify_trace.py` · `weaver_check.sh` · `conformance_report.py` | Phase 0 · 1 · 4–6 · 8 · 8 |
| `example/server` + `example/client` + `example/e2e` | the reference end state, with an e2e test asserting the traces connect |

## Versioning — why `plugin.json` carries no `version`

This is deliberate, not an oversight; `claude plugin validate` warns about it and the
warning is expected. What a `version` field does is **pin**, not label:

> a manifest that pins `"version": "1.0.0"` keeps every user on the cached copy until
> its author changes the string, however many commits they push

Claude Code computes a version to decide whether to update: manifest `version`, then
the marketplace entry's `version`, then a value derived from the source. With neither
set and a `github` source, the derived version is the commit sha (12 chars), so **every
push reaches an install on `claude plugin update`**. Set `"version": "1.0.0"` and the
same command answers `already at the latest version (1.0.0)` until someone edits the
string — which for a skill corrected by small documentation commits means shipping the
old rules indefinitely.

So this plugin keeps sha tracking. Adopt semver when releases become meaningful
(`claude plugin tag` creates `{name}--v{version}` tags and checks that the manifest and
the marketplace entry agree), and when you do:

- **Set it in `plugin.json`, not only in `marketplace.json`** — the manifest wins.
- **Rewrite the Phase −1 comparison.** The cache directory and `claude plugin list`
  report the manifest string, so `installed=1.0.0` against a marketplace sha is a
  permanent false mismatch. Compare `installed.version` with the `version` in the
  marketplace clone's `plugin.json`, and bump it in the same commit as any skill edit
  or the check cannot see the change.
- **Expect the old versions not to disappear.** Claude Code writes `.orphaned_at` into
  the previous directory and sweeps it 14 days later; nothing in this skill should
  delete them sooner (see "Do not delete old version directories by hand").
- **`--strict` in CI** turns the missing-version warning into a failure, so validate
  without it, or add the field first.
