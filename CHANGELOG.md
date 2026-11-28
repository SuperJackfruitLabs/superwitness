# Changelog

All notable changes to superwitness are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Entries go under `## Unreleased`; a
release-prep PR stamps them `## vX.Y.Z — YYYY-MM-DD` (`sh .github/release/prep-release.sh vX.Y.Z`),
and the release notes quote that section.

## Unreleased

### Security

- **Workspaces are kept apart.** Every run, verdict and rubric now belongs to one workspace, taken
  from the caller's verified token (`org` under the organization plane, `tenant` otherwise) and
  from nothing in the request. Every `/v1` route and MCP tool reads and writes the caller's own
  workspace only, in the queries themselves; what belongs to another workspace answers exactly as
  something that does not exist. Before this, any caller admitted to a deployment could read
  every workspace's runs, spans, logs and verdicts, and record verdicts on them.
- Run documents, spans, logs, transcripts and the by-attempt lookup are shown only to the
  workspace SuperWitness's own service credential belongs to, the one SuperPipeline and the hub
  answer it for. Spans and logs are now 404 `run_not_found` for a run neither of them knows
  (they were an empty page), and 503 when neither can say.
- A token or session that names no workspace is refused (401).

### Changed

- **Upgrading needs one setting when the database holds rows:** `SW_EXISTING_DATA_WORKSPACE`, the
  id of the workspace that owns everything recorded so far. The migration that adds the
  `workspace` column refuses to guess: without the setting it fails, naming it, and changes
  nothing. It is read once. A v0.0.14 binary cannot write to the migrated schema.
- `runs`, `verdicts` and `rubrics` gain a `workspace` column (NOT NULL, leading every key and
  index). An idempotency key, a rubric id and version, and a run's `source` and `external_ref`
  are unique per workspace, and a verdict can supersede only a verdict of its own workspace.
- `superwitness rubric-add` takes a required `-workspace`.
- `deploy/release.sh` passes `SW_EXISTING_DATA_WORKSPACE` from the settings file to `migrate`.
- In fake mode the development tokens and the built-in run belong to the workspace `dev`.

## v0.0.14 — 2026-11-24

### Changed

- What SuperWitness reads from SuperPipeline and AgentPod is pinned by treaty 0.0.19 (`treaty.json`,
  up from 0.0.15). Its contracts and cases for SuperPipeline's run evidence routes, AgentPod's
  evidence reads and the suite's telemetry conventions are vendored in `internal/treaty/` by
  `./scripts/treaty.sh sync` and held to the release by `./scripts/treaty.sh verify` in CI. They
  replace SuperWitness's own recorded copies (`internal/contracts/superpipeline_evidence.json`,
  `hub_evidence_*.json`, `hub_principal.json` and `internal/source/testdata/`), and the adapters'
  tests run every case: each valid body is read, each invalid one refused.
- SuperPipeline's run evidence (`/evidence`) is read as the closed shape its contract states: an
  unknown key, a missing key, a gate status or decision outside its enum, or usage whose numbers
  contradict its status makes the source unavailable for that run, where it was read before.
- The hub's run evidence and attempt reads require every key the contract names (a missing
  `dispatch` or `board_id` is no longer read as null), attempt ids `attempt_…` and session ids
  `acps_…`, and a fingerprint whose digest is a sha256 or `unknown` and whose reporter is
  `harness`, `station` or `hub`. Unknown keys are still ignored.
- Transcript pages and items are passed on only when they have the contract's shape (every item
  kind with its keys and redaction count) and are about the session asked for; anything else is
  unavailable, never shown.
- An evidence `schema_version` SuperWitness does not know is refused, never read as v1, and the
  hub's `unsupported_evidence_version` answer leaves the execution evidence unavailable. One rule
  is stricter than the contract: an execution envelope with two executions of one session is
  refused as a conflicting join.
- The trace and log queries use only attribute keys the telemetry conventions name, and a test
  holds them there. A span missing a key the conventions require is still shown.

### Fixed

- Span attributes are served in the types the suite's telemetry conventions give them. A trace
  store's Jaeger API may send every tag as a string (VictoriaTraces does, numbers included), so
  `run.epoch`, `acp.seq_from` and `acp.seq_to` reached `/spans` and the run report as text and
  failed the conventions' `int`. Each tag the store types `int64`, `float64` or `bool` is now read
  as that type, and any other tag whose key the conventions name as the conventions' type
  (`int`, `double`, `boolean`, `string`). A value that does not read as its type, and a key the
  conventions do not name, is served as the store sent it; a span is never dropped over one.
  Span `attributes` values are therefore strings, numbers or booleans, no longer only strings.

## v0.0.13 — 2026-11-23

### Added

- A run report may carry two optional fields, `stage_key` and `card_id` (1 to 128 characters
  each): the source's stage the run belongs to and the work item it is for. Both are stored, follow
  the run's newest report, appear on every listed run (`null` when absent), and `GET /v1/runs` and
  `list_runs` take a `stage_key` filter, so one stage's history can be listed. The published run
  report schema gains both fields; a source that vendors it should take the new copy. Migration
  `00005_run_stage_and_card` adds the two columns and an index; the existing grant on `runs`
  covers them.

### Changed

- Under the organization plane, access tokens are verified by the suite's token rules and tested
  against treaty's signed token vectors (treaty 0.0.15, `treaty.json`). Tokens that were accepted
  before are now refused when they lack `jti`, `mayDispatch` or `mayGrantReach`; when
  `mayDispatch` holds anything but `prn_` ids or `mayGrantReach` is not a boolean; when `sub` or
  `org` is not the prefix and 20 lowercase hex characters; when they live longer than 300 seconds;
  or when an optional claim such as `email_verified` has the wrong type. JWKS keys whose `alg` is
  not EdDSA or whose `use` is not `sig` are ignored, under either issuer. The hub's tokens are
  checked as before.

## v0.0.12 — 2026-11-02

v0.0.9 to v0.0.12 were released before this file was stamped; their notes are on the GitHub
releases. This entry was under Unreleased when v0.0.12 was tagged.

### Changed

- Code-quality checks for contributors, with no change to what superwitness does:
  golangci-lint (pinned) in `make lint` and type-aware oxlint (pinned) for the web app, each with a
  per-rule ratchet, and an architecture test that holds file and package size limits and the
  direction of imports between packages. See `docs/code-quality.md`.

## v0.0.8 — 2026-10-19

### Changed

- The console is rebuilt on SvelteKit and vibekit: four vibes (Daylight, Paper, Studio, Quiet) in
  light and dark, phone layouts, the same behaviour and URLs. The server's Content-Security-Policy
  now carries the hash of the one inline script SvelteKit emits, computed at start-up.
- The old light or dark choice is read once to seed the new Appearance setting, so a person's choice
  may reset once.

### Fixed

- A completed run is shown in the success colour, not grey.
- A gate with no decision shows "pending", "no decision yet" or "cancelled" instead of the raw
  `{"decision":null}`.
- A very long agent id no longer overflows the screen at phone widths.
- The span pane is a clearly bounded panel (beside the page, or floating with an edge and shadow, by vibe) and no longer clips the Attributes table.
- Signing in again after a session ends mid-visit returns to the page you were on, including its query.
- Tabs now work with the arrow keys, Home and End, as their role promises.
- Times show as readable local time, with the exact ISO time on hover.
- A missing rubric says "Rubric not found" with a link back, not "Something went wrong".

## v0.0.7 — 2026-10-15

### Added

- `scripts/install.sh`, published with each release: a curl installer that verifies the tarball
  against `SHA256SUMS` and installs `superwitness` plus the alias `suwi` into `~/.local/bin`
  (no sudo, no service, never overwrites a different program).
- `superwitness skill` prints an embedded agent skill (`superwitness-ops`); `skill install [--dir DIR]` writes it
  atomically to `~/.claude/skills`; the installer does so when `SKILL_DIR` is set.
- Release tarballs for macOS (`darwin_arm64`, `darwin_amd64`).

## v0.0.6 — 2026-10-07

### Changed

- Under the organization plane, browser sign-in asks for `offline_access` and the session keeps
  the plane's refresh token server side, encrypted with a key derived from the session cookie.
  The app then appears among the person's connected apps at the plane, and the session follows
  the grant: a stale access token is refreshed (rotating, one refresh per session at a time), a
  refused refresh ends the session, and an unreachable plane is tolerated for 10 minutes. Sign
  out revokes the refresh token at the plane. Migration 4 adds the grant's columns to `sessions`;
  the runtime role needs no new grant. Sessions signed in before the upgrade end at their next
  request. Hub mode is unchanged.

### Fixed

- The app has a favicon: the product mark, served at `/favicon.svg` and linked from the page.
  `/favicon.ico` redirects to it instead of answering 404.
- On a phone, the top bar keeps its own height on short pages instead of stretching to fill the
  spare screen.
- On phones, tablets and touch screens, buttons, menu links, run tabs, status chips and the span
  cite box are at least 44px tall.
- The run tab strip scrolls the selected tab into view and fades the edge that has more tabs past
  it.
- On wide screens a run card is one line, its facts on the right; the sidebar's theme and sign-out
  controls line up with the rest of the menu.

## v0.0.5 — 2026-10-07

### Added

- **Organization plane.** `SW_ORG_PLANE_ISSUER`, `SW_ORG_PLANE_JWKS_URL`, `SW_ORG_PLANE_URL` and
  `SW_ORG_PLANE_SERVICE_CREDENTIAL_FILE`. Unset, nothing changes.
- Under the organization plane, caller tokens are verified against the plane's keys and their
  `sub` is used as the `prn_` id with no hub lookup. Grant scopes are read only from agent and
  service tokens. A token whose workspace has not enabled superwitness is answered
  `403 {"error":"product_not_enabled","org":"org_…"}`.
- Under the organization plane, browser sign-in goes through the plane's OAuth 2.1 authorization
  code flow with PKCE as a public client, with `resource` set to `SW_PUBLIC_URL`. The `sub` is
  trusted as the `prn_` id. New sign-in refusal reasons: `product_not_enabled` and
  `issuer_unavailable`.
- Under the organization plane, superwitness gets its service tokens from the plane, one for each
  product it reads, with that product's URL as the audience.
- The canary (`superwitness canary run`) gets its tokens from the organization plane when
  `SW_ORG_PLANE_URL` is set, one for superpipeline and one for superwitness
  (`SWC_ORG_PLANE_SERVICE_CREDENTIAL_FILE`, `SWC_SUPERWITNESS_AUDIENCE`).

### Changed

- The 401 message for a missing token reads `a bearer token is required`.
- The app's sign-in link reads "Sign in".

## v0.0.4 — 2026-10-06

Transcripts: what an agent was asked, what it sent to each tool and what came back, read live
from AgentPod for one attempt, redacted there, and never stored, logged or cached here.

### Added

- `GET /v1/runs/superpipeline/{board}/{run}/transcript` (one page of an attempt's transcript, 200
  steps) and `GET /v1/runs/superpipeline/{board}/{run}/transcript/items/{seq_from}` (one step
  whole, with an optional `seq_from`/`seq_to` range the step was shown in). A signed-in person may
  read them; a bearer token needs `transcripts:read`. Answers pass AgentPod's body through with
  `attempt_id` added and carry `Cache-Control: no-store`. New codes: `transcripts_forbidden`,
  `attempt_required`, `range_outside_attempt`, `invalid_seq`, `session_not_found`,
  `item_too_large`, `hub_refused`, `source_unavailable`.
- The MCP tool `get_transcript`.
- In the app: a span's details in a pane (timing, status, attributes, log lines, and the request
  and response where the span maps to the session); a Transcript tab between Trace and Logs;
  links between the two; citing a step as verdict evidence, and a verdict's link back to it. The
  address keeps the tab, span, attempt and seq.
- Every transcript read sends `X-On-Behalf-Of` with the caller's principal, and leaves one
  `transcript.read` log line without content.

### Upgrading

- superwitness's service credential at AgentPod needs `transcripts:read` beside `evidence:read`.
  Without it transcript reads answer 502 `hub_refused`; everything else works as before.
- An AgentPod hub without the transcript routes answers 503 `source_unavailable` for them.
- No migration and no new setting.

## v0.0.3 — 2026-10-05

superwitness has a web app. People on an allowlist sign in with AgentPod, browse the runs
sources report, read a run and record verdicts against rubrics.

### Added

- **The app**, served from the binary: runs grouped by day with Needs verdict, Failed, Waiting
  and per-board views; a run view with a span waterfall, logs, errors, verdict history and
  attempts; a drawer that records and revises verdicts for each rubric scale; rubric pages;
  light and dark themes; a phone layout. Fraunces, IBM Plex Sans and IBM Plex Mono are bundled,
  and their SIL Open Font License 1.1 texts ship in `licenses/fonts/` in the repository and in
  every release tarball.
- **Sign-in with AgentPod** (`/auth/login`, `/auth/callback`, `/auth/logout`): PKCE, a signed
  ten-minute login cookie (`__Host-sw_login`), and superwitness's own sessions
  (`__Host-sw_session`; 12 hours at most, 2 hours idle) in a new `sessions` table. Only
  principals on `SW_ALLOWED_PRINCIPALS` may sign in. Settings: `SW_APP_CLIENT_ID`,
  `SW_ALLOWED_PRINCIPALS`, `SW_SESSION_SECRET_FILE`, `SW_TRUSTED_PROXIES`. `SW_PUBLIC_URL` must be
  https when sign-in is on. Refusals are logged as `auth.signin_refused` with a reason
  (including `login_missing` and `no_code`). `POST /auth/logout` can answer 503
  `store_unavailable`, with the cookie cleared.
- Changes made with a session must carry the app's own `Origin` (403 `origin_mismatch`).
- **Rate limits**: `/auth/*` per client address, session changes and run reports per principal;
  429 `rate_limited` with `Retry-After`.
- `/mcp` answers 404 to requests that arrive through the public edge (from a trusted proxy,
  with `CF-Connecting-IP`), so the MCP tools stay private when the app is published.
- `GET /v1/me`, `GET /v1/verdicts` (one subject's verdict history) and `GET /v1/scopes`.
- An end-to-end test (`make e2e`, Playwright against Chromium) and its CI job. Playwright
  (Apache-2.0) and jsdom (MIT) are test-only npm dependencies and are never bundled.

### Changed

- A person's bearer token is now resolved through AgentPod to their `prn_` principal id, so a
  person is the same judge whether they use the app or a token. When the hub cannot be reached
  and the principal is not already cached, such a request answers 503 `principal_unresolved`
  (retryable), even with sign-in off. Agent and service tokens are not looked up. Verdicts
  recorded with a person's token before 0.0.3 keep the account id as their judge.
- `/mcp` and `POST /v1/runs` refuse session cookies.
- The token-paste run page is gone; the app replaces it.

### Upgrading

- Migration `00003` adds the `sessions` table. After `superwitness migrate`, grant the runtime
  role as the owner: `GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE sessions TO superwitness_app;`.
  Upgrading straight from 0.0.1, also run 0.0.2's
  `GRANT SELECT, INSERT, UPDATE ON TABLE runs TO superwitness_app;`.
- The app is off until `SW_ALLOWED_PRINCIPALS` names someone; it then needs an https
  `SW_PUBLIC_URL`, `SW_APP_CLIENT_ID` and `SW_SESSION_SECRET_FILE`.

## v0.0.2 — 2026-10-05

superwitness keeps its own list of runs. Sources report runs to a published contract, and
people and agents list them with filters, counts and each run's latest verdict.

### Added

- **Run registry.** `POST /v1/runs` takes one run report or a batch of up to 100 from a service
  principal whose token carries `runs:write`, bound to its source by `SW_RUN_SOURCES`. A report
  updates its run only when its `reported_at` is newer than the stored one. The body is described
  by a JSON Schema, `internal/contracts/run-report.schema.json`, also published on the docs site.
- **`GET /v1/runs`** lists runs newest first, filtered by source, scope, status, executor, time
  and `needs_verdict`, with per-status counts, cursor paging and each run's latest verdict.
- **`list_runs`** MCP tool, with the same filters.
- **Rubric reads:** `GET /v1/rubrics` and `GET /v1/rubrics/{id}/{version}`, each with the scale
  recognised as `decision`, `score`, `label` or `text` (or `null`).
- `superwitness rubric-add` warns when a scale has none of the recognised shapes.
- Tokens' `scope` claim is read; development tokens take an optional fourth segment of scopes.

### Upgrading

- Migration `00002` adds the `runs` table. After `superwitness migrate`, grant the runtime role
  as the owner: `GRANT SELECT, INSERT, UPDATE ON TABLE runs TO superwitness_app;`. Until then
  the run registry answers 503 `store_unavailable`; verdicts are unaffected.
- Set `SW_RUN_SOURCES` for each reporter. Unset, nobody may report.

## v0.0.1 — 2026-10-05

First public release. superwitness builds run documents that join superpipeline runs with AgentPod
attempts, traces and logs, and keeps grader and eval verdicts in its own database.

### Added

- **Run API (HTTP, `/v1`).** `GET /v1/runs/superpipeline/{board}/{run}` returns a run document;
  `…/spans` and `…/logs` page through its spans and log lines (cursor, `limit`, and a `level`
  filter for logs); `GET /v1/runs/by-attempt/{attempt}` redirects an attempt to its run (302);
  `POST /v1/verdicts` records a verdict. `GET /health` needs no auth, stays 200 while the process
  is alive, and reports the status of each source in its body.
- **MCP server** (streamable HTTP at `/mcp`) with four tools: `get_run`, `list_run_spans`,
  `list_run_logs` and `record_verdict`. The by-attempt lookup is HTTP-only.
- **Verdict store.** Verdicts and rubrics live in superwitness's own Postgres database and are
  append-only: triggers refuse `UPDATE`, `DELETE` and `TRUNCATE`, so a rubric change is a new
  version. `superwitness rubric-add` records a rubric version.
- **Evidence join** over superpipeline (runs), AgentPod (attempts), VictoriaTraces (spans, through
  the Jaeger API) and VictoriaLogs (log lines, through LogsQL), matched on the run id and the
  run's trace ids. An unavailable source shows as such in the run document and in `/health`
  instead of failing the request.
- **Embedded run page** at `/runs/superpipeline/{board}/{run}`, served from the binary.
- **Separate database roles.** A `superwitness migrate` subcommand runs migrations as the table
  owner (`SW_MIGRATE_DATABASE_URL`); the running service connects as a runtime role
  (`SW_DATABASE_URL`) that can insert and read verdicts and rubrics and nothing else.
- **Fake mode** (`SW_FAKE_SOURCES=1`) serves one development run on loopback, with `dev:` tokens,
  for trying superwitness without the other products.
- **Release tarballs** for linux/amd64 and linux/arm64, each with the binary, `LICENSE`, `NOTICE`,
  a systemd unit and an example env file, plus a `SHA256SUMS` file. Tag-triggered, and the
  binary's `--version` reports the tag.
- **Canary** (`superwitness canary`) that checks the acceptance flows against a running
  deployment.
- **Websites.** [superwitness.dev](https://superwitness.dev) (`landing/`) and the documentation
  site, [docs.superwitness.dev](https://docs.superwitness.dev) (`docs-site/`), with CI builds
  and Worker configs. Docs-claims tests check the pages against the code's own registries of
  `SW_*` variables, `/v1` routes and MCP tools.
- A guard test that fails when a tracked file contains internal identifiers.
