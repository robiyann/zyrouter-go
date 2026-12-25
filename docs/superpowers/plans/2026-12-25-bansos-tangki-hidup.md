# Bansos Tangki Hidup Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the public bansos page an opening sequence, reactive water, typed samples, and separate desktop and phone layouts.

**Architecture:** Only the three embedded page files change. One canvas loop in `page.js` owns the water, drops, opening, and number count. The model panel is a single element that moves into a `<dialog>` at 640px and below.

**Tech Stack:** Plain HTML, CSS, JS, canvas 2D. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-25-bansos-tangki-hidup-design.md`

**Execution:** native, in this session (the owner approved planning and building together).

## Global Constraints

- HTML + CSS + JS at most 15 KB gzipped; `/live` at most 600 bytes.
- CSP unchanged: no inline script or style in the HTML.
- API, database, JSON fields, and admin dashboard unchanged.
- Touch targets at least 44px on phones.
- `prefers-reduced-motion` shows everything at once.

## Review Focus

1. Copying a sample while it is still being typed: the full text is copied (Task 2).
2. Data arriving late or failing during the opening: the hanging drop never traps the visitor (Task 3).
3. Page reloaded while scrolled down: the opening is skipped (Task 3).
4. Bansos closing while the phone model sheet is open: the sheet closes (Task 3).
5. Search in the model list after the opening: rows do not replay their entrance (Task 3).

### Task 1: Page and water

**Files:** Modify `backend/internal/handlers/bansos/page/{index.html,page.css,page.js}`

- [ ] Water: spring surface `disturb(x, force)`, falling beads `drip(x, y)`, level spring, number count, loop paused off screen.
- [ ] Opening phases `hang`, `fall`, `rise`; `finish()` ends it from any phase; played once per tab and link.
- [ ] Layouts: desktop over 1000px, two columns from 641px, phone up to 640px with `#sheet`.
- [ ] Feed rows are rebuilt only on new data; the clock only updates their age.

### Task 2: Samples

**Files:** Modify `page.js`; create `tests/bansos_page.test.mjs`; modify `.github/workflows/ci.yml`

**Interfaces:** `samples(info)` returns `[{ name, note, code }]`, OpenCode first.

- [ ] Test: names are OpenCode, Claude Code, Cursor, Python, cURL; the OpenCode sample parses as JSON with the right `baseURL`, `apiKey`, model map, and default model; the copy button passes the sample source, not the DOM text.
- [ ] Implement, run `node tests/bansos_page.test.mjs`, add it to CI.

### Task 3: Browser check and shipping

- [ ] Mock server, widths 320, 390, 768, 844x390, 1440: no horizontal overflow, no overlap, no console errors.
- [ ] Opening: normal, skipped, slow data, failed data, second visit, reduced motion, reload while scrolled.
- [ ] States: unlimited budget, unlimited time, paused, exhausted, expired, stale, missing.
- [ ] Phone sheet: open, search, Escape, drag, focus return, closes with the bansos.
- [ ] Go tests, race, vet, Node tests; CHANGELOG; graph update; commit, push, deploy to the VPS with a database snapshot and health check.
