# Zyrouter Go

**One endpoint for your AI tools.**

Point your OpenAI- or Anthropic-compatible clients at Zyrouter once. Switch providers, change fallback order, or publish a new model behind the same alias without reconfiguring every client.

[![Go Report Card](https://goreportcard.com/badge/github.com/robiyann/zyrouter-go)](https://goreportcard.com/report/github.com/robiyann/zyrouter-go)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat&logo=go)](https://go.dev/)

[Quick start](#quick-start) · [Dashboard tour](#dashboard-tour) · [API examples](#api-examples) · [Configuration](#configuration)

![Zyrouter overview showing 24h routing SLO, 3D global traffic globe, live routes, and token trends](docs/screenshots/overview_topology.jpg)

_The dashboard in these screenshots uses demo data._

## Quick start

**You’ll need:** Linux or macOS, [Go 1.27+](backend/go.mod), and Make.

### 1. Build the gateway

```bash
git clone https://github.com/robiyann/zyrouter-go.git
cd zyrouter-go
make build
cp backend/.env.example .env
```

### 2. Configure and run

In `.env`, set a unique `INITIAL_PASSWORD` and `JWT_SECRET`. Point `DATA_DIR` to a writable directory, or remove that line to use `~/.9router`. Keep `HOST=127.0.0.1` for a local setup.

```bash
./backend/zyrouter
```

### 3. Connect a client

Open [the local dashboard](http://127.0.0.1:20128) and sign in. Add a provider, publish a model alias, and issue a scoped Zyrouter API key. Then [point your client at the gateway](#api-examples) and use that alias as the model.

## What you can do with Zyrouter

- **Keep client configs stable.** Change the upstream model or provider behind a name your clients already use.
- **Route around upstream failures.** Set up fallbacks, spread traffic with round-robin, or keep related requests on a sticky route.
- **Know who’s using what.** Scope gateway keys, set limits by account type, and review requests, tokens, and estimated cost in one place.

## Dashboard tour

Open a section to see the screen and what it’s for.

<details open>
<summary><strong>3D Sacred Timeline & Spatial Topology</strong></summary>

Inspect live traffic flows across ingress API keys, routing aliases, combos, and upstream provider regions in an interactive 3D Sacred Timeline or 3D Globe view, paired with a live trace inspector.

![3D Sacred Timeline topology showing live braided routing threads and trace details](docs/screenshots/sacred_timeline_topology.jpg)

</details>

<details>
<summary><strong>Provider Nodes</strong></summary>

Connect built-in providers or add your own OpenAI- or Anthropic-compatible endpoints. The built-in catalog follows `ENABLED_PROVIDERS`.

![Provider Nodes with the built-in catalog and demo connections](docs/screenshots/provider_nodes.jpg)

</details>

<details>
<summary><strong>Combos & Flows</strong></summary>

Put several models behind one alias. Start with a fallback route, or choose round-robin, sticky, or fusion to suit your clients.

![Combo Orchestrator showing the strategy and models in a fallback route](docs/screenshots/combo_orchestrator.jpg)

</details>

<details>
<summary><strong>Account Types & Tier Limits</strong></summary>

Define access tiers with allowed model aliases, token-saver flags, and default per-API-key request-per-minute (RPM) and daily/monthly token quotas.

![Account Types showing tiers, per-key RPM limits, and token quota controls](docs/screenshots/account_tiers.jpg)

</details>

<details>
<summary><strong>API Key Governance</strong></summary>

Issue scoped gateway keys and limit the models or providers each key can reach. Provider credentials stay separate.

![API Key Governance showing a masked demo key](docs/screenshots/api_key_governance.jpg)

</details>

<details>
<summary><strong>Usage Ledger</strong></summary>

Filter by provider or model, see individual request outcomes, and track token use and estimated cost.

![Usage Ledger showing request totals, tokens, and estimated cost](docs/screenshots/usage_ledger.jpg)

</details>

## API examples

Use the alias you published in the dashboard as the model. OpenAI clients use the base URL ending in `/v1` and a bearer key. Anthropic clients use `x-api-key` with the `/v1/messages` endpoint.

### Example cURL (Non-Streaming)

```bash
curl -X POST http://127.0.0.1:20128/v1/chat/completions \
  -H "Authorization: Bearer zy_your_api_key_here" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "your-model-alias",
    "messages": [
      {"role": "user", "content": "Hello! How does zero-copy work in Linux?"}
    ],
    "stream": false
  }'
```

### Example Python (AsyncOpenAI Streaming)

```python
import asyncio
from openai import AsyncOpenAI

client = AsyncOpenAI(
    base_url="http://127.0.0.1:20128/v1",
    api_key="zy_your_api_key_here",
    timeout=60.0
)

async def main():
    stream = await client.chat.completions.create(
        model="your-model-alias",
        messages=[
            {"role": "user", "content": "Explain asynchronous I/O in Go."}
        ],
        stream=True
    )
    async for chunk in stream:
        content = chunk.choices[0].delta.content or ""
        print(content, end="", flush=True)
    print()

if __name__ == "__main__":
    asyncio.run(main())
```

## Architecture

```text
OpenAI / Anthropic client
        ↓
Zyrouter Gateway → API key and policy checks
        ↓
Model alias or combo → selected provider connection
        ↓
Upstream model
        ↓
Response stream + SQLite usage records
```

The Go process serves both the API and the static admin dashboard. Provider connections, policies, and usage data are stored in SQLite. A reverse proxy is optional; bind the gateway to localhost when the proxy is the public entry point.

## Configuration

Environment variables can be supplied via `.env` or systemd / PM2:

| Variable | Description | Default |
| :--- | :--- | :--- |
| `HOST` | Bind address; the example configuration binds to localhost | `0.0.0.0` |
| `PORT` | HTTP Server port | `20128` |
| `DATA_DIR` | Base directory for database and runtime data on Linux/macOS | `~/.9router` |
| `DB_PATH` | Override the SQLite database file | `$DATA_DIR/db/data.sqlite` |
| `FRONTEND_DIR` | Override discovery of the dashboard assets | Auto-detected |
| `INITIAL_PASSWORD` | Set the dashboard password on first startup | No default |
| `ENABLED_PROVIDERS` | Comma-separated allowlist for built-in provider routing and the dashboard catalog | `antigravity,mistral,zcode,zcode-pass` |
| `UPSTREAM_GZIP_HOSTS` | Comma-separated HTTPS upstream hosts verified to accept gzip-compressed POST bodies (`>= 10 KiB`, retried uncompressed on HTTP `400`/`415`, auto-disables 30m when gzip was the cause). The gzip switch on a custom provider's page takes precedence | Empty (disabled) |

Custom OpenAI-compatible and Anthropic-compatible nodes have their own settings. Changing the built-in allowlist takes effect when the server restarts and preserves existing connection and alias records.

In **Providers → ZCode Pass**, add a GLM Coding Plan API key, then publish a model alias for `glm-5.4`, `glm-5.3`, or `glm-5.3-flash`. Use multiple connections and select **Round Robin** to rotate keys. The provider and account proxy settings are available in the same view. Installations with an explicit `ENABLED_PROVIDERS` list need to include `zcode-pass`. [Z.ai GLM Coding Plan quick start](https://docs.z.ai/devpack/quick-start)

For Anthropic Messages, use the published alias as the model and send a Zyrouter API key in `x-api-key`. The full endpoint is `http://127.0.0.1:20128/v1/messages` on a local instance. Use the server root for clients that append `/v1/messages` and the base URL ending in `/v1` for clients that append `/messages`.

## Run and test

For PM2, copy `ecosystem.config.cjs.example` to `ecosystem.config.cjs`, review the environment and paths, then run `pm2 start ecosystem.config.cjs`.

For the Go test suite, run `make test`.

Maintained by [@robiyann](https://github.com/robiyann).
