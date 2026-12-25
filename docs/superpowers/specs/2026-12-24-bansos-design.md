# Bansos: bagi-bagi token ke publik

Status: disetujui 2026-12-25, termasuk tiga tambahan di bagian "Tambahan 2026-12-25"
Tanggal: 2026-12-24
Mockup halaman publik: [2026-12-24-bansos-mockup.html](2026-12-24-bansos-mockup.html) (buka langsung di browser)

Tanda **[usul]** berarti keputusan penulis dokumen, bukan permintaan pemilik router. Silakan dicoret.

## Tujuan

Pemilik router mau ngasih akses model gratis ke publik. Orang buka `linkweb.com/bansos/<id>`, salin API key, langsung pakai. Tanpa login, tanpa daftar.

Berhasil kalau:

- pengunjung bisa menyalin key, base URL, dan model ID dari HP maupun PC dalam hitungan detik;
- semua orang tahu sisa budget dan sisa waktunya;
- bansos berhenti sendiri waktu budget habis atau waktu lewat;
- pemakaian pribadi pemilik dan keamanan dashboard nggak terganggu.

## Yang sudah diputuskan pemilik

1. Satu API key untuk semua orang, budget dipakai bareng. Nggak ada jatah per orang.
2. Semua bisa diatur per bansos: budget, masa aktif, RPM, limit token harian. `0` artinya unlimited.
3. Budget dan masa aktif menempel di API key, jadi key biasa juga dapat setting "time live" dan budget total.
4. Model yang boleh dipakai ditentukan account type. Ada tipe baru bernama **Bansos Creator**.
5. Tampilan halaman publik: Tangki versi 4. Model berupa list yang tiap ID-nya bisa disalin.
6. Cuma admin yang bisa membuat bansos.
7. Request yang sedang jalan waktu budget habis tetap diselesaikan, jadi total bisa lewat sedikit.
8. Isi chat pengguna bansos nggak disimpan.
9. Halaman disajikan langsung dari router.

## Di luar cakupan

- Jatah per orang atau per IP, klaim key, captcha, login pengunjung.
- User lain membuat bansos.
- Halaman daftar semua bansos. Link hanya diketahui orang yang dikasih.

## Yang nggak boleh terjadi

- Key bansos bisa membuka model di luar account type-nya.
- Key bansos berubah jadi administrator.
- Halaman publik membocorkan nama provider, akun, IP, atau isi chat.
- Pengunjung yang ramai bikin router lemot buat pemakaian biasa.

## Pilihan yang dipertimbangkan

| Pilihan | Untung | Rugi |
|---|---|---|
| **1. Limit di API key, bansos jadi halaman di atasnya (dipilih)** | Satu tempat pengecekan; key biasa ikut dapat fitur | Mengubah alur key yang sudah jalan |
| 2. Bansos sistem terpisah | Alur key lama hampir nggak tersentuh | Dua versi aturan akses; key biasa tetap tanpa "time live" |
| 3. Numpang limit bulanan account type | Paling cepat | Reset tiap bulan, dan query-nya makin lambat |

## Data

**`apiKeys`**: tambah kolom `tokenBudget INTEGER NOT NULL DEFAULT 0` (`0` = unlimited). Masa aktif tetap di `restrictions.expiresAt`, karena backend sudah menegakkannya.

**`apiKeyCounters`** (baru): `apiKeyId` (primary key), `totalTokens`, `requestCount`, `dayKey`, `dayTokens`.

- Dibuat waktu key diberi budget. Pemakaian dihitung sejak saat itu.
- Ditambah dengan satu perintah `UPDATE` atomik setiap request selesai, `prompt + completion`, rumus yang sama dengan limit harian sekarang. Token cache ikut dihitung.
- `dayKey` memakai hari UTC, sama seperti limit harian sekarang, jadi reset jam 07:00 WIB. Form menuliskan jam ini.

**`bansos`** (baru): `id`, `apiKeyId` (unik), `title`, `message`, `publicBaseUrl`, `isPaused`, `createdAt`, `updatedAt`.

- `id` acak 10 karakter, jadi link nggak bisa ditebak berurutan.
- Status dihitung saat dibaca, nggak disimpan: `paused`, `expired`, `exhausted`, atau `active`.

**Account type `bansos_creator`** ("Bansos Creator") dibuat otomatis sebagai tipe sistem, tanpa model.

## Pengecekan tiap request

Urutan di router:

1. Key ada dan aktif. Kalau milik bansos, bansosnya nggak sedang dijeda.
2. Belum expired.
3. Model diizinkan account type.
4. `totalTokens < tokenBudget`, dibaca dari counter.
5. RPM dan limit harian. Key yang punya counter memakai `dayTokens`, bukan `SUM`.

Limit account type tetap berlaku. Kalau tipe punya RPM lebih kecil, angka itu yang menang, dan form menampilkannya.

Kegagalan membaca counter menolak request (fail-closed).

Pesan error baru, dalam format error yang dipakai endpoint itu:

| Kondisi | HTTP | `code` |
|---|---|---|
| Waktu lewat | 403 | `key_expired` |
| Budget habis | 403 | `budget_exhausted` |
| Bansos dijeda | 403 | `key_paused` |

**[usul]** 403, bukan 429, supaya client nggak mencoba ulang terus-terusan.

## Mencatat pemakaian

- Semua jalur (chat, messages, responses, combo, fusion) lewat `tryForwardWithConnection`, jadi counter ditambah di satu tempat itu. Fusion menghitung tiap model yang dipanggil.
- **Stream yang diputus di tengah sekarang ikut dicatat**, untuk semua key. Kalau upstream belum mengirim angka token, dipakai perkiraan yang sudah ada (karakter dibagi 4). Barisnya berstatus `499`.
- Upstream yang gagal sebelum mengirim jawaban nggak dihitung.
- Counter tetap ditambah walaupun penulisan `usageHistory` gagal.
- Untuk key bansos, `requestDetails` nggak menyimpan pesan, jawaban, maupun isi error mentah dari upstream. Model, token, waktu, status, dan IP tetap dicatat buat admin.

## Admin

**API** di bawah `/api/admin/bansos` (sudah tercakup aturan rute admin): list, buat, ubah, hapus.

Aturan saat menyimpan:

- Budget dan masa aktif nggak boleh dua-duanya unlimited.
- Account type wajib aktif, bukan `administrator`, dan punya minimal satu model.
- Membuat bansos membuat key-nya juga, dalam satu transaksi.
- Budget dan waktu bisa ditambah kapan aja, termasuk setelah habis. Link dan key tetap sama.
- Hitungan waktu mulai saat dibuat. Jeda nggak menghentikan waktu. **[usul]**
- Menghapus bansos mematikan key-nya. Link jadi 404.
- Account type yang sedang dipakai bansos nggak bisa dihapus.

**Halaman dashboard "Bansos"** di grup Access, memakai gaya Dense Lists yang sudah ada. Tiap baris: judul, status, sisa budget, sisa waktu, tombol salin link, dan menu `⋯` (buka halaman, ubah, jeda, ganti key, hapus).

```text
Bansos                                                    [Buat bansos]
Bansos Akhir Tahun   Aktif    6,8B / 10B   17 jam lagi   [Salin link]  ⋯
Tes Komunitas        Habis    0 / 500M     -             [Salin link]  ⋯
```

Form: judul, pesan, account type (bawaan Bansos Creator, dengan jumlah model dan tautan Manage Models), budget (menerima `500M`, `10B`), masa aktif (1 jam, 24 jam, 7 hari, tanggal sendiri, tanpa batas), RPM, limit harian, base URL.

Base URL diisi manual karena domain API bisa beda dari domain halaman. Isian awalnya alamat dashboard yang sedang dibuka. **[usul]**

**Form API key biasa** dapat dua isian baru: masa aktif dan budget total. Bug yang ikut dibereskan: mengubah key sekarang menghapus `expiresAt`. Key milik bansos diberi label dan hanya bisa diubah atau dihapus lewat halaman Bansos.

## Halaman publik

| Rute | Isi |
|---|---|
| `GET /bansos/{id}` | Halaman |
| `GET /bansos/{id}/data` | JSON lengkap, diambil sekali saat dibuka dan saat isinya berubah |
| `GET /bansos/{id}/live` | Hanya angka yang bergerak: status, terpakai, jumlah request, laju, pemakaian terakhir, dan `rev` |
| `GET /bansos/_/...` | CSS dan JS halaman |

Semua di bawah `/bansos/`, jadi nginx cukup membuka satu lokasi dan dashboard tetap tertutup. Contoh konfigurasi di `deploy/` ikut diperbarui.

**Isi JSON:** judul, pesan, status, budget, terpakai, waktu selesai, base URL, key, daftar model (ID dan ukuran konteks), jumlah request, laju pemakaian per menit, posisi 1 jam lalu, dan 6 pemakaian terakhir (model, jumlah token, waktu). Nggak ada data lain.

**Key hanya dikirim saat status `active`.** Setelah selesai atau dijeda, JSON nggak membawa key dan halaman menampilkan keadaan penutup.

**Daftar model** memakai penyaring yang sama dengan `/v1/models`, supaya yang tampil pasti yang bisa dipakai.

**Beban:** jawaban disimpan 2 detik di memori per bansos, dan halaman mengambil ulang tiap 15 detik lewat rute kecil `/live`, berhenti kalau tab nggak dilihat. Seribu pengunjung tetap menghasilkan paling banyak satu pembacaan database per 2 detik per bansos.

**Laju, "1 jam lalu", dan pemakaian terakhir** disimpan di memori. Setelah router restart, bagian itu disembunyikan sampai datanya ada lagi. **[usul]**

**Tampilan** mengikuti mockup, tanpa slider percobaan di atasnya, plus keadaan yang belum ada di mockup:

- Tanpa batas waktu: tulis "sampai habis", tanpa hitung mundur.
- Budget unlimited: tangki selalu penuh, angka utama menampilkan token yang sudah terpakai.
- Dijeda, waktu habis, dan budget habis punya kalimat masing-masing.
- Koneksi putus: angka terakhir tetap tampil dengan keterangan "belum diperbarui".
- ID salah atau sudah dihapus: halaman 404 yang jelas.

Teks privasi di halaman: "Isi chat nggak disimpan di router ini." Halaman nggak menjanjikan apa pun soal provider di belakangnya.

**Keamanan halaman:** judul dan pesan ditampilkan sebagai teks biasa, bukan HTML. Header: `noindex`, `no-referrer`, larangan di-embed, dan CSP. JSON memakai `no-store`.

## Backup

Restore biasa sudah mempertahankan account type dan hash tiap key (diperbaiki 2026-12-24), jadi key nggak lagi berubah menjadi administrator. Bansos tetap dikecualikan supaya restore dari file lama nggak menghidupkan lagi key publik yang sudah diganti atau dihapus:

- key dan data bansos nggak ikut di-export;
- restore menghapus bansos yang ada, dan dialog restore menyebutkannya.

## Tambahan 2026-12-25

**Satu tampilan untuk semua link.** Permintaan pemilik: 100 link nggak boleh berarti 100 tampilan.

- HTML, CSS, dan JS cuma ada satu salinan, tertanam di program router dan sudah dikompres sekali saat start. Membuat bansos hanya menambah satu baris database.
- CSS dan JS memakai alamat ber-hash dan disimpan browser setahun, jadi orang yang membuka link bansos kedua nggak mengunduhnya lagi.
- Batas ukuran terkompresi, dijaga oleh tes: HTML + CSS + JS paling besar 15 KB, `/live` paling besar 600 byte.
- `/live` membawa `rev`. Halaman baru mengambil `/data` lagi kalau `rev` berubah (judul, key, model, atau status diubah).

**Pembagian beban akun.** Berlaku untuk semua trafik, bukan cuma bansos.

- `maxConcurrentPerAccount` per provider, `0` = unlimited (bawaan).
- Pada round-robin dengan sticky 1, akun dengan request aktif paling sedikit didahulukan. Kalau sama banyak, urutan giliran tetap dipakai.
- Semua akun penuh: antre paling lama 10 detik, lalu ditolak dengan 429 dan kode `accounts_busy`. Akun nggak dikenai cooldown.

**Pembersihan riwayat.** `usageRetentionDays` di Settings, `0` = simpan selamanya (bawaan, jadi data yang ada nggak tersentuh). Nilai lain minimal 32 hari, karena limit bulanan membaca riwayat bulan berjalan. Yang dihapus baris `usageHistory` dan `requestDetails`; ringkasan harian `usageDaily` tetap disimpan.

## Risiko yang diterima

- Satu orang bisa menghabiskan sebagian besar budget. Alat kendalinya RPM, limit harian, jeda, dan ganti key.
- Key akan diambil bot. Ganti key memutus semua pemakai lama sekaligus, dan halaman langsung menampilkan key baru.
- Trafik bansos memakai akun provider pemilik. Pemakaian pribadi ikut terdampak kalau akunnya sama, jadi sebaiknya alias bansos di-pin ke akun terpisah. Form menampilkan saran ini.
- Budget bisa lewat sebesar token dari request yang sedang jalan saat budget habis. Halaman menampilkan paling rendah 0.

## Pengujian

Semua memakai upstream tiruan dan SQLite sementara.

- Budget: di bawah, pas, dan lewat batas; banyak request barengan; counter gagal dibaca.
- Masa aktif: sebelum dan sesudah; mengubah key nggak menghapusnya.
- Stream diputus client: token tercatat dan mengurangi budget.
- Combo, fusion, messages, dan responses mengurangi budget yang sama.
- Key bansos: model di luar tipe ditolak, rute admin ditolak, isi chat nggak ada di `requestDetails`.
- JSON publik: hanya field yang terdaftar di atas; key hilang saat dijeda, habis, atau expired.
- Aturan simpan: dua-duanya unlimited, tipe administrator, dan tipe tanpa model ditolak.
- Backup: export nggak berisi key bansos; restore nggak menghasilkan key publik administrator.
- Kecepatan: dengan 300 ribu baris riwayat, pengecekan budget dan limit harian tetap di bawah 5 ms (median, 32 request barengan). Sekarang 471 ms.
- Browser: alur admin dari buat sampai hapus, dan halaman publik di 320, 390, 844 landscape, dan 1440.
- Key lama tanpa budget berperilaku persis seperti sebelumnya.

## Diserahkan ke pembuat

Nama fungsi dan file, urutan pengerjaan, bentuk cache di memori, dan detail CSS selama hasilnya cocok dengan mockup dan `docs/DASHBOARD_DESIGN.md`.
