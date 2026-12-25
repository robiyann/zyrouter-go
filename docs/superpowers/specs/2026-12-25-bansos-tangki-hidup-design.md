# Bansos: Tangki hidup

Status: disetujui 2026-12-25, dengan perubahan di bagian paling bawah
Tanggal: 2026-12-25
Melanjutkan: [2026-12-24-bansos-design.md](2026-12-24-bansos-design.md). Dokumen ini hanya mengganti tampilan dan gerakan halaman publik.

Tanda **[usul]** berarti keputusan penulis dokumen, bukan permintaan pemilik. Silakan dicoret.

## Tujuan

Halaman `/bansos/<id>` terasa memukau sejak dibuka, tetap clean, dan tetap cepat dipakai: lihat sisa token, salin key, jalan.

Permintaan pemilik:

- gerakan yang memanjakan dan animasi pembuka yang menakjubkan;
- desktop dan HP berbeda, dua-duanya keren;
- contoh pemasangan OpenCode dengan teks yang muncul seperti sedang diketik;
- clean, tanpa kata-kata template AI.

## Di luar cakupan

API, database, dashboard admin, dan isi JSON publik tidak berubah.

## Yang nggak boleh terjadi

- Animasi menghalangi orang menyalin key.
- Angka di layar berbeda dari data asli setelah animasi selesai.
- Efek tempelan: partikel acak, gradien warna-warni, kartu melayang, teks promosi.
- HP murah jadi patah-patah atau panas.

## Pilihan yang dipertimbangkan

| Pilihan | Untung | Rugi |
|---|---|---|
| **1. Tangki hidup (dipilih)** | Gerakan punya arti: air adalah budget bersama | Paling banyak detail |
| 2. Terminal | Seluruh halaman terasa diketik | Tangki hilang, budget lebih lambat terbaca, gaya pasaran |
| 3. Tipografi bergerak | Paling ringan dan clean | Rasa budget yang surut hilang |

## Pembuka

Total sekitar 2,2 detik setelah data tiba. **[usul]**

1. Layar gelap. Setetes air jatuh dari atas.
2. Tetes menyentuh dasar, riak menyebar ke samping.
3. Air naik sampai sisa budget asli, sedikit melewati lalu tenang. Angka menghitung bersamaan dan berhenti di nilai asli.
4. Judul, waktu, key, lalu daftar model muncul berurutan dari permukaan air.

- Selama data belum tiba, tetes menggantung dan berdenyut pelan. Tanpa spinner atau persen palsu.
- Tap, klik, scroll, atau tombol apa pun langsung menyelesaikan pembuka.
- Diputar sekali per tab untuk tiap link (`sessionStorage`). Kunjungan ulang langsung ke halaman jadi.
- Bansos yang habis, dijeda, atau lewat waktu tidak memakai pembuka penuh. Air langsung turun ke posisi akhirnya.

## Gerakan setelah terbuka

| Pemicu | Gerakan |
|---|---|
| Sisa budget berubah | Angka bergulir ke nilai baru, air ikut surut |
| Kursor melintas di air (desktop) | Permukaan beriak mengikuti kursor |
| Tap di air (HP) | Riak dari titik sentuhan |
| Key atau model disalin | Riak dari posisi tombol, label berubah jadi "Tersalin" dengan centang |
| Pemakaian baru masuk | Baris baru meluncur masuk, setetes kecil jatuh ke tangki |
| Laju pemakaian tinggi | Ombak sedikit lebih hidup, dengan batas supaya tetap tenang |
| Ganti tab contoh | Penanda tab bergeser, kode diketik ulang |

## Desktop (di atas 1000px)

Air memenuhi layar pertama. Angka raksasa di kiri, daftar model di kanan, key dan base URL di bawah. Tombol "Salin" per model muncul saat baris disorot atau difokus, supaya daftar lebih bersih. Seluruh baris tetap bisa diklik. **[usul]**

```text
Bansos Akhir Tahun                              16:39:59
                                        Model        [cari]
6,8B                                    contoh-model-1
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~ contoh-model-2
token tersisa dari 10B                  contoh-model-3
[ API key ........ Salin key | Base URL ........ Salin ]
```

Label "1 jam lalu" digeser supaya tidak menabrak angka penggaris.

## HP (sampai 640px)

Tangki satu layar penuh. Tombol salin menempel di bawah. Daftar model berupa lembaran yang ditarik atau ditap dari bawah, lengkap dengan pencarian.

```text
Bansos Akhir Tahun
16:39:59 lagi selesai

6,8B
~~~~~~~~~~~~~~~~~~~~~
token tersisa dari 10B

Base URL ...    Salin
[ 14 model          ^ ]
[     Salin key       ]
```

- Lembaran memakai `<dialog>`, bisa ditutup dengan tarik ke bawah, tombol tutup, Escape, atau tap di luar.
- Target sentuh minimal 44px, dan jarak aman layar bawah dihormati.
- Ukuran 641 sampai 1000px memakai susunan dua kolom yang sudah ada, dengan gerakan yang sama. **[usul]**

## Cara pasang

- Tab: OpenCode (pertama), Claude Code, Cursor, Python, cURL. **[usul]** untuk urutannya.
- Contoh OpenCode berisi `opencode.json` dengan provider yang kompatibel OpenAI, base URL, key, dan model pertama. Format dicek ke dokumentasi resmi OpenCode saat dibuat.
- Kode diketik saat bagian itu terlihat, dengan irama tidak rata seperti orang mengetik dan kursor berkedip. Paling lama sekitar 3 detik. Klik pada kode langsung menampilkan semuanya.
- Tinggi kotak dipesan dari awal, jadi halaman tidak bergeser.
- "Salin contoh" selalu mengambil teks lengkap.
- Pembaca layar menerima teks lengkap, bukan huruf per huruf.

## Gaya

- Palet biru gelap, Plus Jakarta Sans, dan JetBrains Mono tetap dipakai.
- Panel lebih tenang: lebih sedikit garis dan tombol berlatar.
- Bahasa santai yang sekarang tetap dipakai. Kalimat baru hanya label pendek yang menjelaskan fungsi.

## Batasan teknis

- HTML, CSS, dan JS biasa, tanpa library. Air tetap canvas 2D.
- Total terkompresi maksimal 15 KB dan `/live` maksimal 600 byte, dijaga tes yang sudah ada.
- CSP tidak dilonggarkan, jadi tanpa skrip atau gaya inline di HTML.
- Canvas berhenti saat tab tersembunyi atau tangki keluar layar, dan turun ke 30 fps saat air tenang.
- `prefers-reduced-motion`: tanpa pembuka, riak, dan ketikan. Semua isi langsung tampil.

## Pengujian

- Semua tes Go dan Node tetap lolos, termasuk batas ukuran.
- Browser dengan data tiruan di 320, 390, 844 landscape, 768, dan 1440: tidak ada geseran horizontal atau elemen bertabrakan.
- Pembuka: normal, dilewati, data lambat, kunjungan kedua, dan gerakan dikurangi.
- Keadaan: aktif, tanpa batas budget, tanpa batas waktu, dijeda, habis, lewat waktu, koneksi putus, dan link salah.
- Salin saat kode masih diketik menghasilkan teks lengkap.
- Lembaran model: keyboard, fokus kembali ke tombol asal, dan Escape.

## Diserahkan ke pembuat

Angka fisika air, kurva gerakan, jarak, dan pembagian file.

## Perubahan 2026-12-25 (permintaan pemilik)

Bagian ini mengalahkan isi di atasnya.

- Pembuka diputar ulang di setiap refresh dan selalu mulai dari atas halaman.
- Di HP, API key tidak menempel di bawah layar. Key dan base URL ada di satu kartu.
- Daftar model di HP langsung tampil lengkap di bawah tangki, tanpa lembaran.
- "Cara pasang" di HP berupa daftar tools ke bawah. Contohnya terbuka di bawah tools yang dipilih, dan baris panjang digeser ke samping.
- Tombol salin contoh ada di atas kode.

### Hero baru

- Air tidak lagi jadi latar penuh. Angka sisa token adalah tangkinya, dan air mengisi bentuk angka itu.
- Penggaris dan penanda "1 jam lalu" dihapus. Waktu, laju, perkiraan habis, dan jumlah request jadi satu baris fakta di bawah angka.
- Key, base URL, dan model ada di satu kartu. Key tampil tersamar, dan menyalin selalu mendapat key utuh.
- Tiap contoh kode diketik sekali saja, paling lama sekitar 1,3 detik.
- Tombol salin key tetap tidak menempel di layar, sesuai keputusan pemilik.
