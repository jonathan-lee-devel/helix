# Helix Architecture

Helix orchestrates Jenkins pipelines from declarative, repeatable YAML files. You
describe which Jenkins jobs to run, their dependencies, and the parameters they
need; helix triggers them, tracks each to completion (feeding in inputs where
required), and notifies you when the whole run is done.

The motivating use-case: a web app of ~50 microservices, each with a build and a
deploy pipeline. A full deployment (e.g. a rehydration) means orchestrating ~100
Jenkins jobs by hand. Helix turns that into one `helix run` against a checked-in
YAML file.

## Core constraint: helix is a resumable distributed job tracker

A large rehydration takes hours. Helix *will* be interrupted — laptops sleep,
networks blip, someone Ctrl-C's it. The single most important design constraint:

> **Triggering a Jenkins job must be idempotent across helix restarts. If helix
> dies after firing 60 of 100 jobs, restarting must reconnect to those 60
> in-flight builds — never re-trigger them.**

This drives the need for a **persisted run journal**, written after every state
transition. Everything below assumes it. Journal/resume is a **v1** feature
because it dictates how every state transition is recorded and is hard to
retrofit.

## Package layout

```
cmd/helix/main.go            CLI entry (run / validate / plan / status / resume)
internal/
  config/                    YAML schema + parse + static validation
  dag/                       graph build, cycle detection, topo levels
  jenkins/                   REST client: crumb, trigger, queue+build polling
  engine/                    runtime: scheduler, worker pool, node state machine
  journal/                   persisted run state (resume / idempotency)
  inputs/                    resolve params: YAML value -> else interactive prompt
  notify/                    completion notifications (webhook / slack / email)
  report/                    final summary table
```

## Jenkins trigger -> track lifecycle (`jenkins/`)

A 4-step async dance per pipeline. Each step is persisted to the journal so it is
recoverable on restart.

1. **Crumb** — `GET /crumbIssuer/api/json` -> `{crumbRequestField, crumb}`, sent
   as a header. Cached per-run, refreshed on 403.
2. **Trigger** — `POST /job/<path>/buildWithParameters` with params + crumb +
   API-token auth. The **`Location` response header** returns a **queue item
   URL** (`/queue/item/<id>/`). *Persist this URL immediately — it is the
   idempotency key.*
3. **Queue -> build** — poll `<queueURL>/api/json` until `.executable` appears,
   yielding the **build number + build URL**. Also detect `.cancelled` /
   `.blocked`. *Persist the build URL.*
4. **Build -> result** — poll `<buildURL>/api/json` until `.building == false`,
   then read `.result` in `SUCCESS | FAILURE | UNSTABLE | ABORTED`.

**Auth & secrets:** the Jenkins URL lives in YAML; credentials come **only from
the environment** (`HELIX_JENKINS_USER` / `HELIX_JENKINS_TOKEN`) and are never
committed to the YAML file.

## Node state machine (`engine/`)

```
Pending -> Blocked -> Ready -> Queued -> Building -> [AwaitingInput] -> Succeeded
                                                                  \-> Failed / Aborted
   (dependency failed) -> Skipped
```

Every transition is journaled. On **resume**, helix reads the journal:

- `Succeeded` nodes are skipped.
- `Queued` / `Building` nodes reconnect to their persisted queue/build URL and
  resume polling.
- `Pending` / `Ready` nodes start fresh.

## Scheduler — bounded-concurrency DAG walk

- Build the DAG from `needs:` edges; reject cycles at validate time.
- A **worker pool** sized by `concurrency:`. The scheduler keeps a *ready set*
  (nodes whose dependencies have all succeeded). Each completed node recomputes
  the ready set and dispatches newly-unblocked work.
- A single `context.Context` for the whole run propagates timeout and Ctrl-C
  cancellation to all in-flight polls. Ctrl-C does **not** abort already-running
  Jenkins builds; it stops *tracking* and leaves a resumable journal.

## Failure policy

Per-run, overridable per-node:

- `skip-dependents` (default) — a failed build marks all transitive downstream
  nodes `Skipped`, but independent branches continue. A dependent runs only if
  all its needs *succeeded*.
- `abort-run` — stop dispatching new work on first failure.
- `continue` — `needs` is treated as *ordering only*: a dependent runs once all
  its needs are *terminal*, regardless of whether they succeeded.

## Input resolution

Two distinct kinds of input:

- **(A) Trigger-time build parameters** — a pipeline lists names under `prompt:`;
  `inputs/` uses the YAML `params:` value if present, otherwise **prompts the
  operator on the CLI**. This is the YAML-or-prompt fallback. Prompts are
  resolved **up front, before the concurrent run starts**, so the operator
  answers them all at once rather than at unpredictable moments mid-run (and so
  no two pipelines race for stdin). `--non-interactive` turns a missing input
  into an error. **v1.**
- **(B) Mid-pipeline `input` steps** (Jenkins pausing for human approval
  mid-build) — detected via `<buildURL>/wfapi/describe`, responded to via the
  input REST endpoint. Jenkins-version-sensitive and brittle. **Deferred to v2.**

## YAML schema sketch

```yaml
version: 1
name: full-rehydration
jenkins:
  url: https://jenkins.example.com   # creds via env, not here
concurrency: 10
defaults:
  poll_interval: 10s
  timeout: 30m
  on_failure: skip-dependents
notify:
  - { type: slack, webhook_env: HELIX_SLACK_WEBHOOK, on: [complete, failure] }
pipelines:
  - id: build-auth
    job: services/auth/build
    params: { BRANCH: main }
  - id: deploy-auth
    job: services/auth/deploy
    needs: [build-auth]
    params: { ENV: staging }
    prompt: [CONFIRM_TOKEN]        # no YAML value -> prompted at run start
```

## CLI surface

```
helix validate <file>     parse + DAG check + show execution levels, no calls
helix plan <file>         dry-run: what would trigger, in what order
helix run <file>          execute, writing a journal
helix resume <journal>    reconnect to an interrupted run
helix status <journal>    show current state of a run
```

## Versioning of scope

- **v1:** YAML schema, DAG execution with bounded concurrency, REST + crumb
  Jenkins client, trigger-time parameter resolution (YAML-or-prompt), persisted
  journal with resume, completion notifications, summary report.
- **v2:** mid-pipeline Jenkins `input` step detection and response.
