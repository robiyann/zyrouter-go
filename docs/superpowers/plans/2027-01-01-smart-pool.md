# Smart Pool Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stop sending traffic to accounts and providers that cannot answer, limit Bansos per IP, and remove wasted database work.

**Architecture:** An in-memory pool (`accountPool`) in the chat handler tracks health per account+model and pauses per provider+model. Direct requests, combos, and fusion all report outcomes to it. Cooldowns stay in SQLite. A middleware limits Bansos traffic per IP before the body is read.

**Tech Stack:** Go 1.27, chi, modernc SQLite, plain ES modules.

**Spec:** `docs/superpowers/specs/2027-01-01-smart-pool-design.md` (approved 2027-01-01; execution is inline, straight through to the VPS).

## Global Constraints

- At most 10 accounts per request. Pause steps: 5, 10, 20, 40, then 60 seconds. Outage: 3 distinct accounts (or all, if fewer) with no success in 30 seconds.
- Bansos IP defaults for a new bansos: 20 requests per minute, 3 concurrent. Existing rows stay 0 (unlimited). 30 rejections in a minute block the IP for 10 minutes on that bansos.
- No stored row is changed or deleted. Schema: two new `bansos` columns, one dropped index.
- Tests use mock upstreams and temporary databases only.

## Review Focus

1. A long stream is the recovery probe: the pause must end at its first byte, not its last. (Task 2)
2. A stream that started before a cooldown finishes afterwards: it must not clear that cooldown. (Task 1)
3. The client disconnects during the recovery probe: the next request must be able to probe. (Task 1)
4. A gzip body from a blocked IP: rejected without being decompressed. (Task 3)
5. An old dashboard tab saves settings without the background image: the image must survive. (Task 5)

### Task 1: Pool state

**Files:** Create `backend/internal/handlers/chat/pool.go`, `pool_test.go`.

**Produces:** `accountPool` with `admit(provider, model) (release func(), err error)`, `startTrial(connID, model) bool`, `endTrial`, `succeeded(provider, model, connID, started) (unlock bool)`, `rested`, `doubt`, `failedRoute(provider, model, connID, threshold, status, started)`, `preferRecent(model, conns)`, `reset(provider, model, ids)`; `pausedError{Until, Status}`.

- [ ] Tests with a fake clock: pause after 3 accounts, no pause after a success within 30 seconds, steps 5/10/20/40/60/60, one probe at a time, released probe can be retried, stale success ignored, trial is single-flight.
- [ ] Implement, run `go test ./internal/handlers/chat -run TestPool`, commit.

### Task 2: Wire the pool into every path

**Files:** Modify `fallback.go`, `combo.go`, `combo_fusion.go`, `connections.go`, `account_slots.go` (chat), `internal/db/accounts.go`, `repos.go`. Test: `pool_flow_test.go`.

**Produces:** `providerAttempt.fail(connID, connData, err) bool` (true: try another account), `Repo.ProviderReadyAt(provider, model) (time.Time, bool)`.

- [ ] Tests, one per row of the fault table, plus: combo skips a paused model, retry prefers the latest success, stable round-robin, no write on a clean success, 429/503 with `Retry-After` in both formats, recovery at first byte.
- [ ] Implement, run the package, commit.

### Task 3: Bansos IP limits

**Files:** Create `internal/bansos/iplimit.go`, `iplimit_test.go`; modify `schema.go`, `db/bansos.go`, `db/repos.go`, `models/types.go`, `handlers/router.go`, `frontend/ui/bansos.js`, `tests/frontend_contract.test.mjs`.

- [ ] Tests: per-minute, concurrency released on finish and disconnect, separate IPs, forged header, IPv6 /64, block after 30, both error formats, body unread, gzip unread, upgrade keeps old rows at 0.
- [ ] Implement, run, commit.

### Task 4: Database work

**Files:** Modify `db/client.go`, `db/schema.go`, `handlers/chat/usage.go`, `handlers/chat/connections.go`, `db/proxyPools.go`.

- [ ] Tests: pragmas on several simultaneous connections, `idx_uh_ts` dropped and `idx_uh_timestamp` kept, no `usageDaily` write, no detail row for a successful Bansos request, one proxy query per pick.
- [ ] Implement, run, commit.

### Task 5: Background image out of `/api/settings`

**Files:** Modify `handlers/admin/admin.go`, `handlers/router.go`, `frontend/app.js`.

- [ ] Tests: GET omits the image, PUT without it keeps it, PUT with it replaces it, image endpoint sends an ETag and answers 304.
- [ ] Implement, run, commit.

### Task 6: Dashboard status

**Files:** Modify `handlers/admin/connections.go`, `handlers/router.go`, `frontend/app.js`, CSS. Screenshots on desktop and mobile.

- [ ] Show status, last success, and rest time per account; show pauses with "Try now"; manual reset returns accounts to New.

### Task 7: Release

- [ ] Docs, CHANGELOG, every CI check, the load tests in the spec, push, VPS install, nginx, row counts.
