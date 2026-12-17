# Zyrouter Dashboard

The dashboard is served natively by the Go engine from the same origin as its REST and SSE routes.

## Architecture

- **Entry & Shell:** `index.html`, `styles.css` (modular layers in `css/tokens.css`, `css/views-base.css`, `css/shell.css`, `css/overview.css`, `css/topology.css`, `css/views-polish.css`).
- **UI Modules:** `ui/nav-shell.js` (HIG floating top bar, segmented sub-tabs, `< Providers` push-detail back bar, mobile floating bottom tab bar & sheet), `ui/telemetry-charts.js` (interactive cubic-Bezier crosshair trend chart, proportional model share bar, floating live routes ticker), `ui/multiverse-timeline.js` (dynamic Three.js WebGL 3D Sacred Timeline multiverse engine auto-discovering live routes, configured providers, custom compatible nodes, combos, and real-time SSE photons).
- **3D Globe:** `topology-map.js` (60fps Three.js obsidian & silver dot-matrix atmospheric globe mounted in both the Overview Command Stage and Topology).

## Local fixture run

From `backend/` (use the same `DB_PATH` for both commands):

```bash
DB_PATH="$(pwd)/../tests/dashboard_fixture.sqlite" go run ./cmd/seed-dashboard
DB_PATH="$(pwd)/../tests/dashboard_fixture.sqlite" PORT=20128 go run ./cmd/zyrouter
```

Open `http://127.0.0.1:20128/`, then enter the seeded API key or sign in with the dashboard password. Set `FRONTEND_DIR` when static dashboard assets live outside the default `../frontend` path.

## Topology & Overview Globe

- **Overview** opens directly with the full-width **3D Dot-Matrix Globe** command stage, floating Liquid Glass KPI HUD, live routes ticker, interactive crosshair trend chart, provider health rail, proportional model share bar, and live SSE stream.
- **Topology** provides a panoramic full-width **Spatial Route Inspector**: the dynamic Three.js **3D Sacred Timeline** (with orbit/pan/zoom and auto-discovered standby/live provider branches) plus a 1-click **3D Dot-Matrix Globe** lens, paired above a 2-column Live Request Feed and Selected Request Trace Detail deck.
