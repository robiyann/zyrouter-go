# Zyrouter Dashboard Design Reference

Zyrouter uses a **VisionOS / macOS Liquid Glass + Cloudflare Radar** visual language served natively as static HTML, modular CSS (`frontend/css/`), and ES modules (`frontend/ui/`) by the Go gateway—without heavy UI frameworks or React islands.

## Visual & Token Laws

- **Dark Flagship + Cool Pearl Light Mode:** True obsidian canvas (`#07080B`) with neutral frosted glass surfaces (`rgba(18,20,26,0.58)`) and pure specular highlights; Light mode uses cool pearl (`#F1F3F7`) with frosted white glass.
- **Achromatic Luxury Restraint:** Pearl-white primary CTAs (`#EDF1F7` dark / `#14171F` light) and translucent frosted glass active pills replace loud blue saturation. Chart strokes use a restrained desaturated steel tone (`#A6BDDB`). Semantic status tokens (`#34C78A` emerald, `#E6A23C` amber, `#E56B6F` red) are strictly reserved for live health/outcomes.
- **Shape Lock (4 Radii Only):** `999px` (floating nav pills, segmented tracks, status chips), `20px` (primary cards & modals), `14px` (nested tiles & drawers), `10px` (buttons, inputs, native glass select, rows).
- **Typography:** `Plus Jakarta Sans` (sentence case, `tabular-nums` for metrics, minimum `12px` floor) + `JetBrains Mono` strictly for model IDs, code, and live log streams. Zero ALL-CAPS eyebrow labels, zero emoji UI chrome, single `Material Symbols Outlined` icon library.
- **Optical Restraint:** Layered CSS radial depth replaces heavy ambient WebGL backgrounds (`liquid-scene.js` removed), reserving GPU budget for 60fps rendering of the **3D Dot-Matrix Atmospheric Globe**. Nested `.card .card` surfaces disable extra backdrop filters.

## Navigation Grammar (HIG-Aligned)

- **Desktop (`>= 960px`):** Floating Liquid Glass Top Navigation Bar (`60px` pill) with 7 always-labelled peer sections (`Overview`, `Topology`, `Routing`, `Access`, `Telemetry`, `Labs`, `System`) + right utility cluster (`⌘K`, live `tok/s` pill, Theme toggle, Sync, single Account button).
- **In-Page Segmented Sub-Tabs:** `Routing` (`Providers` · `Combos` · `Aliases`), `Access` (`API Keys` · `Account Types` · `Auth Log`), `Telemetry` (`Usage Ledger` · `Console Stream`), `System` (`Proxy Pools` · `Settings`).
- **Push Detail Stack:** `#provider/<id>` presents an explicit `< Providers` back button.
- **Mobile (`< 960px`):** Floating Glass Bottom Tab Bar (5 peer targets `>= 44×44px` + safe-area inset) with a `More` sheet covering remaining destinations.

## Dense Lists

Lists that can grow past about 20 items (accounts, models) use `.dense-row`: one hairline-separated line of 38px, 28px controls, 12-13px text. Do not wrap rows in cards. Show a label only when it differs from the common case, keep one or two actions visible and put the rest in the `⋯` menu, and show bulk actions only while something is selected. Truncate IDs in the middle so their endings stay readable.

## Tables, Controls, and Phones

- Controls have two heights: 38px on a page and 30px inside tables and toolbars. Do not set `font-size` or `padding` inline on a button or badge.
- IDs in a table use `.id-text` (plain mono text). Give each fact its own column instead of stacking badges in one cell.
- Below 960px every `.data-table` row becomes a card (`frontend/css/mobile.css`). `labelTableCells()` copies the column names into the cells, so new tables need no extra work.
- On phones, controls are at least 40px high and fields use 16px text, which stops iOS from zooming in.

## Visualizations

- **Overview Command Stage:** Full-width Obsidian & Silver **3D Dot-Matrix Globe** (`frontend/topology-map.js`, subtle monochrome atmospheric rim, no toy satellite) with floating glass telemetry HUD and live routes ticker, paired with interactive cubic-Bezier crosshair trend chart (`frontend/ui/telemetry-charts.js`), proportional model share bar, provider health rail, and live SSE stream.
- **Topology (Panoramic 3D Sacred Timeline + 3D Globe):** Full-width panoramic Spatial Route Inspector defaulting to a dynamic Three.js WebGL **3D Sacred Timeline** engine (`frontend/ui/multiverse-timeline.js`) that auto-discovers N live branches from `/api/topology/map`, `/api/providers?summary=1`, `/api/provider-nodes`, `/api/combos`, and live SSE photons (with full 3D orbit/pan/zoom and click-to-focus camera fly-to), paired with a 1-click **3D Globe** lens switch and a balanced 2-column Request Feed + Selected Trace Detail deck below.
- **Native Liquid Glass Select:** Unified keyboard-navigable portal select replacing the removed 533KB React `glass-select` bundle.

Respect `prefers-reduced-motion` and `prefers-reduced-transparency` across all surfaces and 3D animations.
