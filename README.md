# helix

Orchestrate Jenkins pipelines from declarative, repeatable YAML files.

If you run a web app made of many microservices, you probably have a build
pipeline and a deploy pipeline per service. Kicking off a full deployment — say a
rehydration across 50 services — means triggering and babysitting ~100 Jenkins
jobs by hand, feeding in parameters, watching for failures, and chasing down what
broke. Helix turns that into a single checked-in file you can run, re-run, and
share:

```bash
helix run rehydration.yaml
```

You describe **which** Jenkins jobs to run and **how they depend on each other**;
helix triggers them in dependency order with bounded concurrency, tracks each
build to completion, prompts for any inputs it needs, notifies you when the run
finishes, and — crucially — **can resume an interrupted run without
re-triggering jobs that already ran**.

## Features

- **Dependency-aware execution** — pipelines form a DAG via `needs:`; independent
  branches run in parallel up to a concurrency limit, dependents wait for their
  upstreams.
- **Resumable & idempotent** — every run writes a journal. If helix is
  interrupted (Ctrl-C, crash, network blip), `helix resume` reconnects to
  in-flight builds and finishes the rest. A given job is never triggered twice.
- **YAML-or-prompt inputs** — supply build parameters in the file, or have helix
  prompt for them at run start. `--non-interactive` turns a missing input into an
  error instead.
- **Failure policies** — `skip-dependents` (default), `abort-run`, or `continue`.
- **Completion notifications** — POST a summary to a webhook (Slack-compatible).
- **No Jenkins plugins required** — talks to the stock Jenkins REST API over
  HTTP, using an API token and CSRF crumb.

## Install

Requires Go 1.26+.

```bash
go build -o helix ./cmd/helix
# or install onto your PATH:
go install ./cmd/helix
```

## Authentication

The Jenkins URL lives in the YAML file; **credentials and secrets come from the
environment**, never the file:

| Variable               | Purpose                                              |
| ---------------------- | ---------------------------------------------------- |
| `HELIX_JENKINS_USER`   | Jenkins username                                     |
| `HELIX_JENKINS_TOKEN`  | Jenkins API token (Account → Configure → API Token)  |
| *(your `url_env`)*     | Webhook URL for a notifier, e.g. `HELIX_SLACK_WEBHOOK` |

```bash
export HELIX_JENKINS_USER=you
export HELIX_JENKINS_TOKEN=11aabb...
```

## Commands

| Command                        | What it does                                                        |
| ------------------------------ | ------------------------------------------------------------------- |
| `helix validate <file>`        | Parse and statically check the file (unique ids, resolvable `needs`, no cycles). No Jenkins calls. |
| `helix plan <file>`            | Show the execution order as topological levels. No Jenkins calls.   |
| `helix run <file>`             | Trigger the pipelines and track them to completion. Writes a journal. |
| `helix resume <journal>`       | Reconnect to an interrupted run and finish it without re-triggering. |
| `helix status <journal>`       | Show the last recorded state of a run from its journal.             |

Useful flags on `run` / `resume`:

- `--journal <path>` (run) — where to write the journal (default
  `~/.helix/runs/<run-id>.jsonl`).
- `--non-interactive` — fail instead of prompting for missing inputs (for CI).

## Example usage

```bash
export HELIX_JENKINS_USER=you HELIX_JENKINS_TOKEN=11aabb...
export HELIX_SLACK_WEBHOOK=https://hooks.slack.com/services/...

# 1. Check the file before doing anything.
helix validate examples/rehydration.yaml

# 2. See what would run, in what order.
helix plan examples/rehydration.yaml
#   level 1: build-auth, build-cart
#   level 2: deploy-auth, deploy-cart
#   level 3: smoke

# 3. Run it. Helix prints the journal path and a final results table.
helix run examples/rehydration.yaml
#   Journal: /home/you/.helix/runs/full-rehydration-20260613-...jsonl
#   ...
#   Results for "full-rehydration":
#     build-auth     succeeded   12s  https://jenkins.example.com/job/...
#     ...
#   Totals: 5 succeeded

# 4. If it was interrupted, resume exactly where it left off.
helix resume ~/.helix/runs/full-rehydration-20260613-...jsonl
#   Resuming "full-rehydration": 3 finished, 1 in-flight to reconnect
```

## File format

See [`examples/minimal.yaml`](examples/minimal.yaml) for the smallest case and
[`examples/rehydration.yaml`](examples/rehydration.yaml) for a fuller one.

```yaml
version: 1
name: full-rehydration

jenkins:
  url: https://jenkins.example.com   # credentials via env, never here

concurrency: 6                       # max pipelines running at once (default 4)

defaults:
  poll_interval: 10s                 # how often to poll Jenkins (default 10s)
  timeout: 30m
  on_failure: skip-dependents        # skip-dependents | abort-run | continue

notify:
  - type: webhook                    # only "webhook" in v1
    url_env: HELIX_SLACK_WEBHOOK     # env var holding the destination URL
    on: [complete]                   # complete | success | failure

pipelines:
  - id: build-auth                   # unique handle, referenced by `needs`
    job: services/auth/build         # Jenkins job path (folders become /job/ segments)
    params: { BRANCH: main }         # trigger-time build parameters

  - id: deploy-auth
    job: services/auth/deploy
    needs: [build-auth]              # runs after build-auth succeeds
    params: { ENV: staging }
    prompt: [CONFIRM_TOKEN]          # no YAML value -> prompted at run start
```

### Field reference

| Field                  | Meaning                                                                 |
| ---------------------- | ----------------------------------------------------------------------- |
| `version`              | Schema version (`1`).                                                    |
| `name`                 | Human-readable run name (used in output, journal, notifications).        |
| `jenkins.url`          | Base URL of the Jenkins instance.                                       |
| `concurrency`          | Max pipelines running simultaneously (default `4`).                      |
| `defaults.poll_interval` | Polling cadence for build status (Go duration, e.g. `10s`).           |
| `defaults.timeout`     | Per-run timeout (Go duration).                                          |
| `defaults.on_failure`  | `skip-dependents` (default), `abort-run`, or `continue`.                |
| `notify[].type`        | `webhook`.                                                              |
| `notify[].url_env`     | Name of the env var holding the webhook URL.                            |
| `notify[].on`          | Any of `complete`, `success`, `failure`.                               |
| `pipelines[].id`       | Unique id within the run.                                               |
| `pipelines[].job`      | Jenkins job path; `a/b/c` maps to `/job/a/job/b/job/c`.                 |
| `pipelines[].params`   | Build parameters passed to `buildWithParameters`.                       |
| `pipelines[].prompt`   | Parameter names to resolve at run start (YAML value wins, else prompt). |
| `pipelines[].needs`    | Ids that must finish before this pipeline runs.                         |

### Failure policies

- **`skip-dependents`** (default) — a failed build skips all its transitive
  dependents, but independent branches keep running. A dependent runs only if all
  its `needs` *succeeded*.
- **`abort-run`** — stop dispatching new work after the first failure.
- **`continue`** — `needs` is treated as *ordering only*: a dependent runs once
  its needs are finished, regardless of whether they succeeded.

## How resume works

Helix writes an append-only journal recording only **Jenkins-confirmed facts**: a
build was triggered (with its queue URL), started (with its build URL), or
finished (with a result). A Ctrl-C abort writes no "finished" record. On
`resume`, helix replays the journal and:

- skips pipelines that already **finished**;
- **reconnects** to pipelines that were triggered/building but never finished,
  using their stored URLs — no new trigger is sent;
- **runs fresh** anything that never started.

Because skips are recomputed (never journaled), a build that was actually still
running when you interrupted helix correctly un-skips its dependents on resume.

## Project layout

```
cmd/helix/      CLI (validate, plan, run, resume, status)
internal/
  config/       YAML schema, parsing, static validation
  dag/          dependency graph: cycle detection, levels, dependents
  jenkins/      Jenkins REST client (crumb, trigger, polling)
  engine/       state machine + bounded-concurrency scheduler + resume
  journal/      append-only run journal and replay
  inputs/       YAML-or-prompt parameter resolution
  notify/       completion notifications
  report/       run summary rendering
examples/       sample YAML files
```

See [`ARCHITECTURE.md`](ARCHITECTURE.md) for the design and the v1/v2 scope split
(mid-pipeline Jenkins `input`-step handling is planned for v2).

## Development

```bash
go test ./...          # unit + integration tests (mock Jenkins via httptest)
go test -race ./...    # the scheduler and journal are concurrency-sensitive
go vet ./...
```
