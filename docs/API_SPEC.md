# Zyrouter REST & Proxy API Specification

Spesifikasi lengkap seluruh endpoint API yang disediakan oleh **Zyrouter Go Engine**.

---

## 1. AI Proxy & Chat Endpoints

### 1.1. `POST /v1/chat/completions` / `POST /chat/completions`
- **Format:** OpenAI Compatible
- **Headers:** `Authorization: Bearer <API_KEY>`
- **Payload:** Standard OpenAI Chat Payload (`model`, `messages`, `temperature`, `stream`, etc.)
- **Response:** JSON response atau SSE Stream (`text/event-stream`).

### 1.2. `POST /v1/messages` / `POST /messages`
- **Format:** Anthropic Claude Compatible
- **Headers:** `x-api-key: <API_KEY>` atau `Authorization: Bearer <API_KEY>`, `anthropic-version: 2023-06-01`
- **Payload:** Standard Claude Payload (`model`, `messages`, `system`, `max_tokens`, `stream`, etc.)
- **Response:** JSON response atau SSE Stream format Claude.

### 1.2.1. Public model naming policy

- Client model IDs are admin-published aliases only. Raw upstream model IDs are not public.
- Any client model value containing `/` is rejected with `403 provider_prefix_forbidden`.
- A non-alias upstream model is rejected with `403 model_alias_required`.
- A public alias maps to exactly one provider and one upstream model. Duplicate aliases are rejected during admin configuration; runtime never guesses between providers.

### 1.3. `POST /messages/count_tokens` / `POST /v1/messages/count_tokens`
- **Tujuan:** Menghitung estimasi token untuk request payload Claude.

### 1.4. `POST /api/chat`
- **Format:** Ollama Compatible Chat Endpoint.

### 1.5. Model Discovery
- `GET /models` — Daftar semua model aktif, alias, dan combo.
- `GET /v1/models` — Alias OpenAI-compatible untuk daftar model aktif.
- `GET /models/info` — Metadata detail kapabilitas model (vision, tool-calling, pdf, max context).
- `GET /v1/models/info` — Alias OpenAI-compatible metadata model.
- `GET /models/{kind}` — Filter model berdasarkan kategori (`chat`, `embedding`, `media`).

---

## 2. Retired Extended APIs

Media, Headroom, MITM, CLI tools, search, dan scrape endpoints tidak termasuk runtime proxy-first Zyrouter dan tidak lagi dimount oleh Go router.

---

## 3. Admin & Dashboard Management Endpoints

Semua endpoint berikut memerlukan admin session atau API key non-client.

### 3.1. Provider Connections (`/api/providers`)
- `GET /api/providers?limit=25&offset=0` — Bounded server-side provider connection page. The response includes `page`, `pageSize`, `total`, `totalPages`, and aggregate `providerStats`; `limit` is clamped to 100.
- `POST /api/providers` — Tambah koneksi provider baru (API key / OAuth).

### 3.1.1. OAuth Account Flows

- `GET /api/oauth/cline/authorize` — Generate Cline/ClinePass authorization URL.
- `POST /api/oauth/cline/exchange` — Exchange Cline callback code/token and save an OAuth connection. Use the same path with `clinepass` for the ClinePass connection.
- `GET /api/oauth/grok-cli/device-code` — Start Grok CLI/Grok Build xAI device-code login.
- `POST /api/oauth/grok-cli/poll` — Poll the Grok CLI device code and save the account after approval.
- `POST /api/oauth/{provider}/import` — Import an OAuth access token and optional refresh/expiry metadata; imported credentials are stored as OAuth connections.

Cline access tokens are normalized with the upstream-required `workos:` prefix at request time. Grok CLI profile metadata is fetched best-effort after successful device authorization; failure to fetch profile metadata does not invalidate the token.
- `GET /api/providers/{id}` — Detail satu provider connection.
- `PUT /api/providers/{id}` — Update prioritas, credential, atau status aktif.
- `DELETE /api/providers/{id}` — Hapus koneksi provider.
- `POST /admin/health/reset` — Reset cooldown / lock status provider & model, dan status akunnya kembali baru.
- `GET /api/providers/{id}/connections` — Tiap akun membawa `status` (`new`, `healthy`, `resting`, `trial`), `lastSuccess`, `restUntil`, dan `restModels`. `pauses` berisi model yang sedang dijeda: `model`, `until`, `cause` (`limit` atau `outage`).
- `POST /api/providers/{id}/pauses/retry` — Body `{"model": "..."}`. Mengakhiri jeda satu model sekarang juga.

### 3.2. Combos (`/api/combos`)
- `GET /api/combos` — List semua combo model & strateginya.
- `POST /api/combos` — Buat combo baru (nama, daftar model, strategi: fallback/round-robin/sticky/fusion).
- `PUT /api/combos/{id}` — Edit konfigurasi combo.
- `DELETE /api/combos/{id}` — Hapus combo.

### 3.3. API Keys & Restrictions (`/api/keys`)
- `GET /api/keys` — List semua API Key yang aktif dan terdaftar.
- `GET /api/keys?page=1&pageSize=25` — Bounded server-side page; `pageSize` is clamped to 100 and the response includes `page`, `pageSize`, `total`, and `totalPages`.
- `POST /api/keys` — Buat API Key baru beserta restriksi (`allowedModels`, `allowedPrefixes`, `allowedProviders`, `rateLimit`).
- `PUT /api/keys/{id}` — Update nama, status aktif/non-aktif, atau ubah restriksi.
- `DELETE /api/keys/{id}` — Hapus / revoke API Key.
- `tokenBudget` (0 = tanpa batas) dan `restrictions.expiresAt` (RFC 3339) bisa diisi saat membuat atau mengubah key. `expiresAt` yang tidak dikirim tidak mengubah nilai lama; string kosong menghapusnya.
- Key milik bansos hanya bisa diubah lewat endpoint bansos; endpoint di atas menjawab `409`.
- Kode penolakan: `403 key_expired`, `403 key_paused`, `403 budget_exhausted`, `429 accounts_busy`.
- `429` karena semua akun kena limit dan `503 upstream_paused` karena provider tidak merespons selalu membawa `Retry-After`.
- Bila provider menjawab `429` ke beberapa akun berturut-turut padahal dalam semenit terakhir masih menjawab request lain, router mencurigai request-nya. Kalau ada effort yang belum pernah terbukti diterima, setelah dua akun router mencoba effort lain sekali. Tanpa effort yang bisa diganti, request berhenti setelah empat akun. Aturan error yang memakai teks tetap mencoba akun berikutnya.
- `400` bila provider menolak isi request. Mengulang request yang sama tidak akan berhasil.
- Header `X-Zyrouter-Effort: medium -> high` muncul bila router mengganti effort. Router mempelajarinya dari penolakan provider, hanya untuk provider dan model itu, dan memeriksanya lagi setelah 7 hari.
- `GET /api/providers/{id}/effort-rules` menampilkan aturannya. `PUT` dengan `{"model","from","to"}` membuat aturan manual yang tidak kedaluwarsa (`model` `*` untuk semua model); `to` kosong menghapusnya.

### 3.3.0. Bansos (`/api/admin/bansos`)
- `GET /api/admin/bansos` — Daftar bansos beserta pemakaian dan status (`active`, `paused`, `expired`, `exhausted`).
- `POST /api/admin/bansos` — Buat bansos dan key-nya. Field: `title`, `message`, `publicBaseUrl`, `accountTypeId`, `tokenBudget`, `expiresAt`, `ipPerMinute` dan `ipConcurrent` (per alamat IP, `0` = tanpa batas), `requestsPerMinute`, `tokensPerDay`, `isPaused`. Budget dan waktu tidak boleh dua-duanya kosong.
- `PUT /api/admin/bansos/{id}` — Ubah pengaturan; link, key, dan pemakaian tetap.
- `POST /api/admin/bansos/{id}/rotate` — Ganti key.
- `DELETE /api/admin/bansos/{id}` — Hapus halaman dan key-nya.
- Publik tanpa login: `GET /bansos/{id}` (halaman yang sama untuk semua bansos), `/bansos/{id}/data` (isi lengkap, key hanya ada saat aktif), `/bansos/{id}/live` (angka saja, dipanggil tiap 15 detik).
- Auto ban per bansos: `autoBan`, `autoBanPercent` (1-99), `autoBanHours` (0 = sampai dicabut). IP yang sudah mengirim lebih dari 100 request diban bila persentase request yang mematuhi limit per IP, dari 100 terakhir, tidak di atas `autoBanPercent`. Error dari provider tidak dihitung. Catatannya di memori dan mulai dari nol setelah restart.
- `GET /api/admin/bansos-visitors` — 500 IP paling aktif dalam 24 jam (`requests` yang dijawab, `failed` yang gagal di semua akun, `attempts` jumlah panggilan ke provider untuk yang gagal, `tokens`, `refused` yang dihentikan limit atau ban, `lastAt`) dan semua `bans`. `refusedWhy` merinci `refused`: `fast` (per menit), `parallel` (bersamaan), `blocked` (selama blokir 10 menit), `resting` (jeda 5 menit setelah 3 request beruntun gagal padahal model yang sama menjawab orang lain), `banned`. `refused` dihitung sejak `refusedSince` karena disimpan di memori. Satu jaringan IPv6 /64 dihitung sebagai satu alamat.
- `POST /api/admin/bansos-bans` — `{"ip","hours","reason"}` memblokir IP dari semua bansos dengan `403`. `hours` 0 berarti sampai dicabut, paling lama 8760. `DELETE /api/admin/bansos-bans?ip=` mencabutnya.
- `GET /bansos/{id}/stats` — Statistik 24 jam untuk halaman publik, disimpan 30 detik: `hours` (24 angka, yang terakhir masih berjalan), `requests`, `success` (persen dari `successOf` request terakhir, paling banyak 100), `firstMs`, `speed`, `people`, `models` (`state`: `good`, `shaky`, `bad`, atau kosong), serta total `input`, `output`, `cache`. Bansos yang tutup menjawab `{}`.

### 3.3.1. Verified Telegram User Governance (`/api/admin/users`)
- `GET /api/admin/users?page=1&pageSize=25&q=&status=&accountTypeId=` — Bounded server-side user page with database-side search and filters. The response includes `users`, `page`, `pageSize`, `total`, and `totalPages`.
- The user projection contains only masked key metadata (`hasActiveKey`, `keyPrefix`, `keyCreatedAt`); active-key metadata is joined in one query to avoid N+1 lookups.
- `PUT /api/admin/users/telegram/{telegramUserId}/ban` — Ban/unban all access owned by one Telegram identity with body `{"banned":true|false}`.

### 3.4. Admin model inventory and aliases

- `GET /api/providers/{id}/models` — Admin-only upstream discovery helper. It is never used as the public model catalog and does not publish models automatically.
- `GET /api/model-aliases?page=1&pageSize=25&q=&provider=` — Bounded server-side alias page with `records`, active `aliases`, `total`, and `totalPages`.
- `GET /api/model-aliases` — Legacy full alias map retained for internal compatibility consumers; admin UI uses the bounded page form.
- `POST /api/model-aliases` — Publish/update one bare alias mapped to one provider/upstream model.
- `DELETE /api/model-aliases/{alias}` — Remove a published alias.
- `GET /models` and `GET /v1/models` — Return active published aliases only.

### 3.4. Settings & Token Savers (`/api/settings`)
- `GET /api/settings` — Ambil seluruh setting global (RTK, Caveman, Ponytail, Fusion tuning).
- `PUT /api/settings` — Update setting global.

### 3.5. Proxy Pools (`/api/proxy-pools`)
- `GET /api/proxy-pools` — List proxy pool yang terkonfigurasi.
- `POST /api/proxy-pools` — Tambah proxy baru.
- `POST /proxy-pools/cloudflare-deploy` — Deploy proxy ke Cloudflare Worker.
- `POST /proxy-pools/deno-deploy` — Deploy proxy ke Deno Deploy.
- `POST /proxy-pools/vercel-deploy` — Deploy proxy ke Vercel Edge.
- `POST /api/proxy-pools/vercel-deploy/jobs` — Membuat single/bulk Vercel deployment job. Token hanya hidup di memory selama job.
- `GET /api/proxy-pools/vercel-deploy/jobs` — Daftar job deployment aktif/terakhir di memory proses.
- `GET /api/proxy-pools/vercel-deploy/jobs/{id}` — Status progress job.
- `GET /api/proxy-pools/vercel-deploy/jobs/{id}/stream` — SSE progress job.
- `POST /api/proxy-pools/vercel-deploy/jobs/{id}/cancel` — Membatalkan job berjalan.

Bulk job berjalan sequential dengan batas maksimal 50 project. Delay dapat berupa fixed atau random range. Metadata job tidak menyimpan token Vercel; restart proses akan menghentikan job yang masih berjalan.

### 3.6. Telegram User Dashboard API (`/api/user/*`)
Flow ini adalah flow utama untuk user yang diverifikasi melalui Telegram. Session dibuat
setelah verification challenge selesai; `clientId` tidak pernah diterima dari request
sebagai sumber otorisasi.

Public verification flow:

- `POST /api/user/verification/start` — Mulai challenge verifikasi Telegram dan menerima binding cookie HttpOnly browser.
- `GET /api/user/verification/{id}` — Cek status challenge dari browser yang membuat challenge; browser lain ditolak.
- `POST /api/telegram/webhook` — Webhook bot Telegram yang dikunci dengan secret token.

Session-protected dashboard flow:

- `GET /api/user/profile` — Telegram ID, username, display name, active state, dan account type.
- `GET /api/user/usage` — Usage agregat user tersebut.
- `GET /api/user/logs?limit=50&offset=0` — Ledger request milik user, hanya alias publik dan metrik tersanitasi.
- `GET /api/user/logs?limit=50&cursor=<opaque>` — Recommended keyset pagination for high-volume user history; response includes `hasMore` and `nextCursor`. Offset remains available for backward compatibility.
- `GET /api/user/logs/stream` — SSE lifecycle request milik user (`snapshot`, `request.started`, `request.completed`, `request.failed`).
- `GET /api/user/features` — Feature flags yang diizinkan tier.
- `PUT /api/user/features` — Update feature preferences dalam batas tier.
- `GET /api/user/key` — Metadata key aktif, tanpa full secret.
- `POST /api/user/key` — Generate API key pertama. Jika user sudah memiliki key aktif, response `409`.
- `POST /api/user/key/rotate` — Revoke key lama dan generate satu key baru secara atomik.
- `DELETE /api/user/key` — Revoke key aktif.

Invariant Telegram key:

- Satu verified Telegram user hanya boleh memiliki satu API key aktif.
- Constraint database `idx_api_keys_one_active_user` menjadi guard terakhir.
- Full secret hanya dikembalikan saat generate/rotate dan tidak pernah bisa di-reveal ulang.
- Username Telegram boleh kosong; Telegram numeric ID tetap menjadi identity utama.
- Stream logs tidak pernah mengembalikan provider, connection ID, raw upstream model, prompt, response, header, atau stack trace.

### 3.7. Machine Client Dashboard API (`/api/client/*`)
Semua endpoint berikut memakai client access token terbitan admin, bukan admin session,
Telegram user session, atau upstream provider key. Flow ini terpisah dari user Telegram.

- `GET /api/client/profile` — Profil client terautentikasi.
- `GET /api/client/policy` — Policy prefix read-only yang ditetapkan admin.
- `GET /api/client/keys` — Daftar key milik client tanpa full key.
- `POST /api/client/keys` — Generate key baru dengan policy server-side.
- `DELETE /api/client/keys/{id}` — Revoke key milik client.
- `GET /api/client/usage` — Usage agregat milik client.
- `GET /api/client/logs?limit=50&offset=0` — Legacy ledger pagination for machine clients.
- `GET /api/client/logs?limit=50&cursor=<opaque>` — Recommended keyset pagination for high-volume machine-client history.
- `GET /api/client/logs/stream` — SSE lifecycle request milik machine client.

Admin provisioning endpoints:

- `POST /api/admin/client-policies` — Membuat policy prefix dan quota.
- `POST /api/admin/clients` — Membuat client dan menerima access token satu kali.

Client tidak dapat mengirim `allowedPrefixes`, `allowedProviders`, atau `allowedModels` untuk menimpa policy.

### 3.8. Public Model Discovery & Realtime Requests
Public data-plane requests memakai Gateway API key yang diterbitkan melalui flow Telegram
atau machine client. Model yang dikirim wajib public alias; provider prefix dan raw upstream
model selalu ditolak.

- `GET /models` / `GET /v1/models` — Daftar alias public yang aktif.
- `GET /models/info?id={alias}` / `GET /v1/models/info?id={alias}` — Metadata alias.
- `GET /v1/models/chat` — Alias chat yang aktif.
- `POST /v1/chat/completions` — OpenAI-compatible request. `stream: true` menggunakan SSE.
- `POST /v1/messages` — Anthropic-compatible request. `stream: true` menggunakan SSE.
- `POST /v1/responses` — Responses-compatible request.

Contoh request realtime:

```json
{
  "model": "unified-chat",
  "messages": [{"role": "user", "content": "hello"}],
  "stream": true
}
```

`unified-chat` dapat berupa direct alias atau composite alias. Provider/model member
composite tetap internal dan tidak dikembalikan ke client.

### 3.8.1. Admin Usage History

- `GET /api/usage/history?limit=50&cursor=<opaque>` — Bounded admin usage history using `(timestamp,id)` keyset pagination. It returns `items`, `hasMore`, and `nextCursor`; raw secrets and request/response payloads are excluded.

Production topology:

- `panel.example.com` — admin UI dan admin-only routes.
- `client.example.com` — standalone client portal dan `/api/user/*` control routes.
- `api.example.com/v1` — inference data plane menggunakan Gateway API key.
- Client portal dan inference API boleh berada pada VPS/backend yang sama, tetapi session client tidak memberikan akses admin.

### 3.9. Admin API Key Listing

- `GET /api/keys?page=1&pageSize=25` — Daftar key admin dengan pagination.
- Response mengandung `page`, `pageSize`, `total`, dan `totalPages`.
- Field `telegramUserId`, `telegramUsername`, dan `telegramDisplayName` diisi bila key
  dimiliki verified Telegram user; key yang dibuat langsung dari admin menampilkan nilai kosong.
- Full secret tidak pernah muncul dalam listing.

### 3.10. Admin Security History

- `GET /api/auth-logs?limit=25&cursor=<opaque>` — Bounded keyset page ordered by `(timestamp,id)` with `hasMore` and `nextCursor`. The legacy `offset` form remains available for compatibility.
- `GET /api/usage/history?limit=50&cursor=<opaque>&provider=&model=` — Bounded admin usage ledger page ordered by `(timestamp,id)` with optional server-side provider/model filters.

---

### 3.10.1. Dashboard model access
`POST /api/admin/ai-token` returns `token`, `expiresAt`, and `baseUrl`. The dashboard uses them for `/models` and `/v1/chat/completions`. The token lasts 30 minutes, ends with the session, and is refused on admin routes. At `panel.<domain>`, `baseUrl` is `https://api.<domain>`, which accepts that panel as a browser origin. With any other host name `baseUrl` is empty and the dashboard uses its own address.

### 3.11. MCP (`/mcp`)
`POST /mcp` takes one JSON-RPC message (MCP Streamable HTTP, versions `2025-03-26` and `2025-06-18`) and answers with plain JSON. There are no sessions and no event stream: `GET` and `DELETE` return `405`. Send `Authorization: Bearer zymcp_...`. Requests with an `Origin` header are refused, and a key may make 120 calls per minute. Keys have 256 random bits and only their SHA-256 hash is stored. Ten wrong keys block an address for 15 minutes with `429`.

| Tool | Purpose |
|---|---|
| `router_status` | Providers, paused models, last hour, and bansos. Send the last `rev` to get `changed:false` when nothing important happened |
| `provider_errors` | Kinds of errors of a provider in the last 7 days |
| `accounts` | Accounts of a provider with their status, 20 at a time |
| `admin_routes` | Finds admin routes and shows common bodies |
| `admin_read`, `admin_write` | Call any admin route as the administrator. `fields` and `max_bytes` shorten the answer, `reveal` shows secrets |

Running numbers such as requests per hour do not change `rev`. It changes with the number of enabled accounts, all accounts resting, a pause, a new error status, a bansos status, and every 10% of a bansos budget.

Keys: `GET /api/admin/mcp-keys`, `POST /api/admin/mcp-keys` with `{"name"}` (returns `secret` once), `DELETE /api/admin/mcp-keys/{id}`. Security history records `mcp_admin`, `mcp_denied`, `mcp_blocked`, `mcp_key_created`, and `mcp_key_revoked`.

Hermes, in `~/.hermes/config.yaml`:
```yaml
mcp_servers:
  zyrouter:
    url: https://panel.example.com/mcp
    headers:
      Authorization: Bearer ${ZYROUTER_MCP_KEY}
    enabled: true
```

## 4. Real-Time Telemetry & SSE Streams

## 4.0. Audit Training Record

Audit JSONL hanya menyimpan field training inti: `request`, `response`, masked `apiKey`, `provider`, `model`, status, dan timestamp. Header, URL upstream, connection ID, timing detail, token metadata, dan payload duplikat tidak dipersist. API key tidak pernah disimpan penuh; request/response masing-masing dibatasi 64 KiB dan diberi suffix `...[truncated]` jika melebihi batas.

### 4.0.1. Audit File Management
- `GET /api/audit-logs/files` lists active and archived JSONL audit files.
- `GET /api/audit-logs/files/{filename}` downloads one audit file.
- `DELETE /api/audit-logs/files/{filename}` permanently deletes one audit file.
- `DELETE /api/audit-logs/files` permanently deletes the batch and creates a fresh empty active file so recording continues.

### 4.1. `GET /usage/stream` / `GET /api/usage/stream`
- **Protocol:** Server-Sent Events (`text/event-stream`)
- **Events:**
  - `event: ping` — Keep-alive heartbeat (interval 15s).
  - `event: request_start` — Sinyal request masuk (untuk animasi grafis topologi).
  - `event: request_finish` — Metrik selesai: latensi, status, prompt tokens, completion tokens, cost.

### 4.2. `GET /translator/console-logs/stream`
- **Protocol:** Server-Sent Events (`text/event-stream`)
- **Events:**
  - `event: log` — Real-time log buffer (level, message, timestamp, trace context).

### 4.3. `GET /usage/stats` / `GET /api/usage/stats`
- **Format:** JSON
- **Query Params:** `days=7`, `provider=openai`, `model=gpt-4o`
- **Response:** `activeRequests`, `recentRequests`, `totalRequests`, `promptTokens`, `completionTokens`, `totalTokens`, `totalCost`, dan `daily` breakdown dari SQLite `usageHistory`.
