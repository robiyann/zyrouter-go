# Zyrouter SQLite Database Schema

Dokumentasi skema database SQLite untuk **Zyrouter** (`zyrouter.db`).

---

## 1. Konfigurasi Database Engine

- **Database File:** `zyrouter.db`
- **Engine Pragmas:**
  ```sql
  PRAGMA journal_mode = WAL;
  PRAGMA busy_timeout = 5000;
  PRAGMA synchronous = NORMAL;
  PRAGMA foreign_keys = ON;
  ```

### API key storage and migration

- New gateway, user, and client API keys use the `zy_` prefix. The full key is returned only by the create response; SQLite stores a display prefix plus `keyHash`.
- High-volume admin lists use bounded server-side queries. User governance is ordered by `(createdAt DESC, id DESC)` and active-key metadata is joined in the same query; no unbounded user list or per-row key lookup is permitted.
- On startup, `_meta` key `migration.api_keys_hash.v1` guards the transactional legacy migration. Legacy rows with `userId IS NULL` and no `clientId` are assigned `accountTypeId = administrator`.
- Rows with `clientId` are hashed but are not promoted; their existing account type and ownership fields are preserved. Verified user-owned rows are not changed.
- The reveal endpoint cannot recover a stored secret and returns an explicit error; rotate a lost key.

---

## 2. Entity-Relationship Diagram

```mermaid
erDiagram
    apiKeys ||--o{ usageHistory : "logs"
    clients ||--o{ apiKeys : "owns"
    clientPolicies ||--o{ clients : "assigns"
    providerConnections ||--o{ usageHistory : "processed"
    providerConnections }o--|| providerNodes : "node-type"
    combos ||--o{ usageHistory : "routes"
    settings ||--|| providerConnections : "strategies"

    apiKeys {
        string id PK
        string key UK
        string name
        string machineId
        int isActive
        string restrictions "JSON: allowedModels, allowedPrefixes, allowedProviders"
        string clientId FK "optional client owner"
        string policyId FK "optional inherited policy"
        string createdAt
    }

    clients {
        string id PK
        string name
        string email
        string accessTokenHash UK
        string policyId FK
        int isActive
        string createdAt
        string updatedAt
    }

    clientPolicies {
        string id PK
        string name
        int isActive
        string data "JSON: prefix/model/provider restrictions and quotas"
        string createdAt
        string updatedAt
    }

    providerConnections {
        string id PK
        string provider
        string authType
        string name
        string email
        int priority
        int isActive
        string data "JSON: credentials, locks, backoff"
        string lastUsedAt
        int consecutiveUseCount
        string createdAt
        string updatedAt
    }

    combos {
        string id PK
        string name UK
        string kind
        string models "JSON: array of model IDs"
        string strategy "fallback, round-robin, sticky, fusion"
        string createdAt
        string updatedAt
    }

    providerNodes {
        string id PK
        string type
        string name
        string data
        string createdAt
        string updatedAt
    }

    proxyPools {
        string id PK
        int isActive
        string testStatus
        string data
        string createdAt
        string updatedAt
    }

    settings {
        int id PK
        string data "JSON: tokenSavers, comboStrategies, proxyStrategies"
    }

    kv {
        string scope PK
        string key PK
        string value
    }

    modelAliases {
        string id PK
        string alias UK "bare client-visible ID"
        string provider "internal target provider"
        string upstreamModel "internal upstream model ID"
        string connectionId "optional pinned account"
        int isActive
        string capabilities "JSON array"
        string createdAt
        string updatedAt
    }

    usageHistory {
        int id PK
        string timestamp
        string provider
        string model
        string connectionId
        string apiKey
        string endpoint
        int promptTokens
        int completionTokens
        float cost
        string status
        string tokens
        string meta
    }

    usageDaily {
        string dateKey PK
        string data
    }

    requestDetails {
        string id PK
        string timestamp
        string provider
        string model
        string connectionId
        string status
        string data
    }
```

---

## 3. Detail Definisi Tabel

### 3.1. `apiKeys` (Dengan Ekstensi Restriksi)
```sql
CREATE TABLE IF NOT EXISTS apiKeys (
    id           TEXT PRIMARY KEY,
    key          TEXT UNIQUE NOT NULL,
    name         TEXT,
    machineId    TEXT,
    isActive     INTEGER DEFAULT 1,
    restrictions TEXT,                     -- JSON blob restriksi akses (Fitur Baru)
    createdAt    TEXT NOT NULL,
    clientId     TEXT,
    policyId     TEXT
);

CREATE INDEX IF NOT EXISTS idx_ak_key ON apiKeys(key);
CREATE INDEX IF NOT EXISTS idx_ak_active ON apiKeys(isActive);
CREATE INDEX IF NOT EXISTS idx_api_keys_user_active_created ON apiKeys(userId, isActive, createdAt DESC);
CREATE INDEX IF NOT EXISTS idx_ak_client ON apiKeys(clientId);

CREATE TABLE IF NOT EXISTS clientPolicies (
    id        TEXT PRIMARY KEY,
    name      TEXT NOT NULL,
    isActive  INTEGER DEFAULT 1,
    data      TEXT NOT NULL,
    createdAt TEXT NOT NULL,
    updatedAt TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS clients (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    email           TEXT,
    accessTokenHash TEXT UNIQUE NOT NULL,
    policyId        TEXT,
    isActive        INTEGER DEFAULT 1,
    createdAt       TEXT NOT NULL,
    updatedAt       TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_clients_token ON clients(accessTokenHash);
CREATE INDEX IF NOT EXISTS idx_clients_policy ON clients(policyId);

-- Verified Telegram user governance / bounded admin listing
CREATE INDEX IF NOT EXISTS idx_users_created_id ON users(createdAt DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_users_active_type_created ON users(isActive, accountTypeId, createdAt DESC, id DESC);
```

#### Struktur `restrictions` JSON:
```json
{
  "allowedModels": ["gpt-4o", "claude-3-5-sonnet-20241022"],
  "allowedPrefixes": ["claude-*", "deepseek-*"],
  "allowedProviders": ["conn-openai-main"],
  "blockedModels": [],
  "rateLimit": {
    "requestsPerMinute": 60,
    "tokensPerDay": 10000000
  },
  "expiresAt": "2026-12-31T23:59:59Z"
}
```

---

### 3.2. `providerConnections`
```sql
CREATE TABLE IF NOT EXISTS providerConnections (
    id                  TEXT PRIMARY KEY,
    provider            TEXT NOT NULL,
    authType            TEXT NOT NULL,
    name                TEXT,
    email               TEXT,
    priority            INTEGER DEFAULT 10,
    isActive            INTEGER DEFAULT 1,
    data                TEXT NOT NULL,
    lastUsedAt          TEXT,
    consecutiveUseCount INTEGER DEFAULT 0,
    createdAt           TEXT NOT NULL,
    updatedAt           TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_pc_provider ON providerConnections(provider);
CREATE INDEX IF NOT EXISTS idx_pc_provider_active ON providerConnections(provider, isActive);
CREATE INDEX IF NOT EXISTS idx_pc_priority ON providerConnections(provider, priority);
```

---

### 3.3. `combos`
```sql
CREATE TABLE IF NOT EXISTS combos (
    id        TEXT PRIMARY KEY,
    name      TEXT UNIQUE NOT NULL,
    kind      TEXT,
    models    TEXT NOT NULL,
    strategy  TEXT DEFAULT 'fallback',
    createdAt TEXT NOT NULL,
    updatedAt TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_combo_name ON combos(name);
```

---

### 3.4. `providerNodes` & `proxyPools`
```sql
CREATE TABLE IF NOT EXISTS providerNodes (
    id        TEXT PRIMARY KEY,
    type      TEXT,
    name      TEXT,
    data      TEXT NOT NULL,
    createdAt TEXT NOT NULL,
    updatedAt TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS proxyPools (
    id         TEXT PRIMARY KEY,
    isActive   INTEGER DEFAULT 1,
    testStatus TEXT,
    data       TEXT NOT NULL,
    createdAt  TEXT NOT NULL,
    updatedAt  TEXT NOT NULL
);
```

---

### 3.5. `kv` (Key-Value Generic Store)
```sql
CREATE TABLE IF NOT EXISTS kv (
    scope TEXT NOT NULL,
    key   TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (scope, key)
);

CREATE INDEX IF NOT EXISTS idx_kv_scope ON kv(scope);
```

---

### 3.6. `settings`, `usageHistory`, `usageDaily`, `requestDetails`
```sql
CREATE TABLE IF NOT EXISTS settings (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS usageHistory (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp        TEXT NOT NULL,
    provider         TEXT,
    model            TEXT,
    connectionId     TEXT,
    apiKey           TEXT,
    endpoint         TEXT,
    promptTokens     INTEGER DEFAULT 0,
    completionTokens INTEGER DEFAULT 0,
    cost             REAL DEFAULT 0,
    status           TEXT,
    tokens           TEXT,
    meta             TEXT
);

CREATE INDEX IF NOT EXISTS idx_uh_timestamp ON usageHistory(timestamp);
CREATE INDEX IF NOT EXISTS idx_uh_apikey ON usageHistory(apiKey);

-- Tidak ditulis lagi; isi lama dibiarkan.
CREATE TABLE IF NOT EXISTS usageDaily (
    dateKey TEXT PRIMARY KEY,
    data    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS requestDetails (
    id           TEXT PRIMARY KEY,
    timestamp    TEXT NOT NULL,
    provider     TEXT,
    model        TEXT,
    connectionId TEXT,
    status       TEXT,
    data         TEXT NOT NULL
);
```

### 3.7. `apiKeyCounters` & `bansos`
- `apiKeyCounters` menyimpan total dan pemakaian hari ini per API key, sehingga cek budget cukup membaca satu baris. Baris dibuat saat key mendapat budget.
- `bansos` menyimpan judul, pesan, alamat publik, status jeda, serta limit per IP (`ipPerMinute`, `ipConcurrent`; hitungannya di memori) dan aturan auto ban (`autoBan`, `autoBanPercent`, `autoBanHours`). Budget, waktu, dan limit ada di baris `apiKeys` yang ditunjuk `apiKeyId`.
- `bansosBans` menyimpan IP yang diblokir dari bansos. `expiresAt` kosong berarti sampai dicabut; yang sudah lewat dihapus saat daftar dibaca.
- `mcpKeys` menyimpan hash key MCP. Key aslinya hanya tampil sekali saat dibuat.
- `bansosStats` menyimpan hitungan per bansos, model, dan 10 menit, ditulis sekali per menit. Baris `slot = 0` adalah total sejak dibuka; slot lain dihapus setelah 48 jam.
- Semuanya terhapus bersama API key-nya. Bansos tidak ikut backup.
