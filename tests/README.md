# Zyrouter Dedicated Testing Sandbox

Folder ini adalah lingkungan terisolasi untuk seluruh pengujian otomatis, benchmarking, dummy test payload, dan simulasi request pada **Zyrouter**.

---

## Aturan Pengujian (Testing Rules)

1. **Jangan Menyimpan File Uji di Luar Folder Ini:**
   - Semua test script (Go `_test.go` integration suites, Node/Python mock scripts, shell curl runners) **WAJIB** berada di dalam `tests/` atau unit test internal Go (`internal/*/*_test.go`).
2. **Isolasi Database Pengujian:**
   - Script test yang memerlukan database harus menggunakan in-memory SQLite (`:memory:`) atau file test temporary di dalam folder ini (misal: `tests/temp_test.db`) dan dihapus setelah test selesai.
3. **Mocking Upstream AI Providers:**
   - Pengujian integrasi tidak boleh melakukan panggilan berbayar ke API upstream nyata kecuali secara eksplisit diminta oleh user. Gunakan mock HTTP test server yang disediakan di dalam suite ini.

---

## Struktur Folder Testing

## Menjalankan Verifikasi

Dari root repository:

```bash
(cd backend && go test -p 4 ./... -count=1 && go vet ./... && go build -trimpath ./cmd/zyrouter)
node --check frontend/app.js
node tests/frontend_contract.test.mjs
node tests/e2e_proxy_test.mjs
```

```
tests/
├── README.md                   # Panduan ini
├── frontend_contract.test.mjs  # Verifikasi sinkronisasi kontrak API frontend/backend
└── e2e_proxy_test.mjs          # E2E proxy integration test suite (11 skenario)
```
