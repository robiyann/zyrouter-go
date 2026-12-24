# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Repo rules in `AGENTS.md` (commit style, test expectations, secrets, dashboard design) also apply. This file covers what is not obvious from reading the tree.

## Commands

Go module root is `backend/` (module path `zyrouter/backend`, Go 1.27).

```bash
# Build / run (from repo root)
make build                      # builds backend/zyrouter
make run                        # build + run on 127.0.0.1:20128

# Build / run (from backend/)
make dev                        # go run, dev loop
make test                       # go test ./... -v
make vet

# Go tests — single package / single test
cd backend
go test ./internal/translator -count=1
go test ./internal/translator -run TestName -count=1 -v

# Race + vet + build, as CI runs them
CGO_ENABLED=1 go test -race ./... -count=1
go vet ./... && go build -trimpath ./cmd/zyrouter

# Frontend and E2E checks (from repo root)
node --check frontend/app.js
node tests/frontend_contract.test.mjs
node tests/e2e_proxy_test.mjs
node tests/bento_helpers.test.mjs
node tests/multiverse_scale.test.mjs
```

CI (`.github/workflows/ci.yml`) runs the Go tests, race tests, vet/build, frontend checks, bash syntax of `backend/benchmark/*.sh`, and a Docker build. Run the Go and Node tests before submitting.

Tests must not call paid upstream providers. Use mock HTTP upstreams and isolated SQLite fixtures (`:memory:` or a temp file, see `tests/dashboard_fixture.sql`).

## Runtime configuration

- Configuration is read from env vars (`backend/.env.example` lists them). Important ones: `INITIAL_PASSWORD`, `JWT_SECRET`, `DATA_DIR` (default `~/.9router`), `HOST`, `PORT` (20128).
- CLI flags on the binary (`backend/cmd/zyrouter/main.go`) override the matching env vars: `--rtk`, `--caveman`, `--ponytail`, `--auto-update`, `--no-injection-guard`.
- `make dev` / `make run` in `backend/` pass these through from `RTK`, `CAVEMAN`, `PONYTAIL`, `AUTO_UPDATE` make variables.

## Architecture

Zyrouter is a single Go binary that acts as an OpenAI- and Anthropic-compatible proxy in front of many upstream AI providers, plus an admin REST API and a static dashboard served by the same process. The data flow is what requires reading several files together:

**Request path** (`POST /v1/chat/completions`, `/v1/messages`):
1. `cmd/zyrouter/main.go` builds the chi router; `internal/handlers/router.go` wires route groups (chat, admin, oauth, deployment, SSE telemetry).
2. `internal/middleware` runs first (request ID, max body, decompression, CORS, CSRF, logging).
3. `internal/auth` validates the gateway API key (stored hashed) and applies restrictions (`restrictions.go`: allowed model, model prefix, provider). Failures are 401/403 and must stay fail-closed.
4. `internal/handlers/chat` resolves the requested name: an alias, a combo, or a direct model (`resolution.go`, `combo.go`). Combos implement fallback, round-robin, sticky, and fusion (`combo_fusion.go`, which fans out to several panel models and synthesizes with a judge). `fallback.go` moves to the next target on upstream failure, and health/cooldown state gates which targets are tried.
5. `internal/tokensaver` (RTK compression, Caveman/Ponytail style injection, prompt-injection guard) can rewrite the request before forwarding.
6. The provider-specific executor in `internal/proxy/executor` (registry in `providers.go`; one file per provider, e.g. `openai.go`, `claude_messages.go`, `deepseek_web*.go`, `zcode.go`) sends the upstream request. Shared transport, SSE handling, and stall detection live in `internal/proxy` (`transport.go`, `sse*.go`, `stall.go`, which cuts off an upstream stream that stops producing chunks). OAuth refresh for provider accounts is in `internal/proxy/oauth`.
7. `internal/translator` converts between OpenAI, Claude, and Gemini request/response/stream shapes. Streaming translation is incremental, not buffered. Stream session keys must stay collision-free (see recent commit `eef1791`).
8. Usage and cost are recorded (`internal/pricing`, `internal/usagetracker`, `internal/db/usage.go`) and emitted on the `/usage/stream` SSE endpoint for the dashboard.

**Admin side**: `internal/handlers/admin` and `internal/handlers/*` (`auth_handlers.go`, `topology_map.go`, `system_overview.go`, `deployment/`) serve the REST API the dashboard uses. Dashboard login is in `internal/auth/dashboard.go`.

**Persistence**: `internal/db` is `database/sql` over SQLite in WAL mode. `schema.go` holds the schema; `repos.go` and per-domain files (`accounts.go`, `users.go`, `sessions.go`, `usage.go`, `proxyPools.go`, `settings.go`, …) hold queries. Provider secrets are encrypted at rest through `secret_box.go`. Rate-limit queries are index-seek based (see `a8ff6e0`). `internal/dbtest` provides test DB helpers.

**Frontend**: `frontend/` is plain ES modules and static HTML/CSS, not a build-step SPA. `app.js` is the entry; `ui/` holds shell and chart modules, `topology-map.js` the traffic visualization, `vendor/` bundled three.js. It hydrates from the admin REST API and listens on the SSE endpoints. `tests/frontend_contract.test.mjs` reads `frontend/app.js` and `index.html` directly and asserts contract details, so frontend and backend changes often need to be checked together.

**Docs that matter for design**: `docs/ARCHITECTURE.md` (request lifecycle, component responsibilities), `docs/API_SPEC.md`, `docs/DATABASE.md`. Note that `ARCHITECTURE.md` still describes retired media/MITM/CLI components and an aspirational `frontend/src/` tree; trust the code over those sections.

**Code graph**: `graphify-out/` (gitignored) holds a knowledge graph of the repo. `graphify query`, `graphify explain`, and `graphify path` are faster than reading files cold; run `graphify update .` after code changes.
