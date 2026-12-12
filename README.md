# Zyrouter Go

<div align="center">

[![Go Report Card](https://goreportcard.com/badge/github.com/robiyann/zyrouter-go)](https://goreportcard.com/report/github.com/robiyann/zyrouter-go)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat&logo=go)](https://go.dev/)

**A self-hosted AI gateway for OpenAI and Anthropic clients.**

Run the Go gateway and its admin dashboard from one process. Publish stable model aliases, route requests across providers, and manage gateway keys, quotas, and usage from the dashboard.

[Key Features](#-key-features) • [Architecture](#-architecture) • [Dashboard Tour](#-dashboard--ui-walkthrough) • [Quick Start](#-quick-start) • [API Usage](#-api-usage--examples) • [Configuration](#-configuration)

</div>

---

## ⚡ Key Features

- **One gateway for multiple clients.** Serve OpenAI-compatible Chat Completions and Anthropic-compatible Messages, including streaming.
- **Provider connections and model aliases.** Manage supported built-in providers and custom OpenAI- or Anthropic-compatible nodes. Give clients a stable alias instead of an upstream model ID.
- **Combos and flows.** Group routes behind one alias and choose a fallback, round-robin, sticky, or fusion strategy.
- **Access and quotas.** Manage scoped gateway keys, account types, model permissions, token caps, and request limits.
- **Operational visibility.** Follow live routing activity and inspect request counts, token usage, and estimated costs in the dashboard.

---

## 🏗️ Architecture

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

---

## 🖥️ Dashboard & UI Walkthrough

These screenshots show the current dashboard with synthetic demo data.

### 1. Overview & Live Topology

See gateway health, request activity, token usage, and the live routing graph. Open **Topology Map** for a dedicated view of client origins and routes.

![Zyrouter overview showing gateway health, usage, and routing topology](docs/screenshots/overview_topology.jpg)

### 2. Provider Nodes

Browse the provider catalog and manage the connections used by your routes. The built-in catalog follows `ENABLED_PROVIDERS`; custom compatible nodes are configured separately.

![Provider nodes dashboard with built-in integrations and demo connections](docs/screenshots/provider_nodes.jpg)

### 3. Combos & Flows

Compose groups of models, select a routing strategy, and expose the result through one alias.

![Combo orchestrator showing the routing strategy and models for a demo combo](docs/screenshots/combo_orchestrator.jpg)

### 4. Account Types & Users

Review account types and verified users, then manage the model permissions and quotas applied to each tier.

![Account Types and Users dashboard with tier permissions and quota controls](docs/screenshots/account_tiers.jpg)

### 5. API Key Governance

Create and manage scoped Zyrouter API keys separately from upstream provider credentials. Use restrictions to control which models or providers a key can access.

![API key governance dashboard with a masked demo key](docs/screenshots/api_key_governance.jpg)

### 6. Usage Ledger

Filter requests and review status, model, token usage, and estimated cost over time.

![Usage ledger showing demo request totals and token usage](docs/screenshots/usage_ledger.jpg)

---

## 🚀 Quick Start

### Prerequisites

* Linux or macOS
* **Go 1.27+**, as declared in [backend/go.mod](backend/go.mod)
* **Make** for the commands below; **PM2** is optional

### 1. Clone & Build

```bash
git clone https://github.com/robiyann/zyrouter-go.git
cd zyrouter-go

# Build single binary with root Makefile
make build
```

The compiled binary will be placed at `backend/zyrouter`.

### 2. Run Tests

```bash
make test
```

### 3. Start the gateway

Copy the example environment file, then set a strong unique `INITIAL_PASSWORD` and `JWT_SECRET` before starting. Set `DATA_DIR` to a location your user can write to, or remove that line to use the default.

```bash
cp backend/.env.example .env
./backend/zyrouter
```

Open **http://127.0.0.1:20128** and sign in with `INITIAL_PASSWORD`. To run under PM2, copy `ecosystem.config.cjs.example` to `ecosystem.config.cjs`, review its environment and paths, and run `pm2 start ecosystem.config.cjs`.

---

## 📡 API Usage & Examples

Zyrouter serves OpenAI-compatible Chat Completions at `/v1/chat/completions` and Anthropic-compatible Messages at `/v1/messages`. Use the alias you published in the dashboard.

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

---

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

---

## ⚙️ Configuration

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

Custom OpenAI-compatible and Anthropic-compatible nodes have their own settings. Changing the built-in allowlist takes effect when the server restarts and preserves existing connection and alias records.

In **Providers → ZCode Pass**, add a GLM Coding Plan API key, then publish a model alias for `glm-5.4`, `glm-5.3`, or `glm-5.3-flash`. Use multiple connections and select **Round Robin** to rotate keys. The provider and account proxy settings are available in the same view. Installations with an explicit `ENABLED_PROVIDERS` list need to include `zcode-pass`. [Z.ai GLM Coding Plan quick start](https://docs.z.ai/devpack/quick-start)

For Anthropic Messages, use the published alias as the model and send a Zyrouter API key in `x-api-key`. The full endpoint is `http://127.0.0.1:20128/v1/messages` on a local instance. Use the server root for clients that append `/v1/messages` and the base URL ending in `/v1` for clients that append `/messages`. OpenAI Chat Completions clients use the base URL ending in `/v1` and a bearer key.

---

Maintained by [@robiyann](https://github.com/robiyann).
