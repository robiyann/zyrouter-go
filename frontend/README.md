# Zyrouter Dashboard

The dashboard is served by the Go engine from the same origin as its REST and SSE routes.

## Local fixture run

From `zyrouter/backend` (use the same `DB_PATH` for both commands):

```powershell
$env:DB_PATH = [System.IO.Path]::GetFullPath((Join-Path (Get-Location) "..\tests\dashboard_fixture.sqlite"))
go run ./cmd/seed-dashboard
$env:PORT = "20128"
go run ./cmd/zyrouter
```

Open `http://127.0.0.1:20128/`, then use the profile control to enter the API key created by the fixture. This is a development-only API-key bootstrap, not a dashboard user login. The browser stores it only in `localStorage` under `zyrouter.apiKey`; all API calls use an Authorization Bearer header.

When `DB_PATH` is omitted, the 9router-compatible default remains `%APPDATA%\9router\db\data.sqlite`. The fixture path is intentionally isolated under `zyrouter/tests` so sample records never touch the operator database.

Set `FRONTEND_DIR` when the dashboard assets live outside the default `../frontend` path.

## Route Explorer prototype

Open **Topology Map** in the sidebar. **Route** is the default view: pick a recorded request to inspect its client, selected upstream, outcome, latency, and token counts when available. The request list can be filtered by model or result.

Use **Geo** to see the selected request’s approximate locations. Provider regions are estimates and the dashed arc is not a measured network path. Local and unresolved clients are not assigned pins. Auto-orbit is off on first open, and dragging or focusing a selection stops it. The [basemap](assets/README.md) is bundled with the dashboard.
