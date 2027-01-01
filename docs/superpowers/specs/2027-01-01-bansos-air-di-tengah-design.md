# Bansos: Air di tengah

Status: dibangun 2027-01-01. Ringkasan disimpan per 10 menit, bukan per jam, supaya "1 jam terakhir" akurat; baris di atas 48 jam dihapus dan totalnya tetap.
Tanggal: 2027-01-01
Menggantikan tampilan, gerakan, dan batas ukuran di [2026-12-25-bansos-tangki-hidup-design.md](2026-12-25-bansos-tangki-hidup-design.md).

Tanda **[usul]** berarti keputusan penulis dokumen, bukan permintaan pemilik. Silakan dicoret.

## Tujuan

Halaman `/bansos/<id>` disebar ke publik. Orang yang membukanya datang untuk melihat data bansos secara langsung, dan tampilannya harus layak dipublikasikan.

Permintaan pemilik:

- air yang jatuh punya efek percikan;
- tetesan jatuh tepat di tengah layar desktop, bukan di kiri;
- seluruh tampilan dirombak supaya estetik, dengan GSAP;
- data lebih kaya. `live.jerouter.cloud` adalah acuan jenis data, bukan acuan tampilan.

## Di luar cakupan

Dashboard admin, cara membuat bansos, aturan budget, dan kontrak `/v1/*`.

## Yang nggak boleh terjadi

- Tampilannya mengingatkan ke Jerouter: deretan kartu kaca berisi angka di atas latar gradien.
- Angka palsu, atau angka yang berbeda dari data asli setelah animasi selesai.
- Animasi menghalangi orang membaca data atau menyalin key.
- IP, isi chat, akun, nama provider, biaya, atau pesan error upstream bocor ke publik.
- HP murah jadi patah-patah.
- Data lama di database berubah atau hilang.

## Pilihan yang dipertimbangkan

| Pilihan | Untung | Rugi |
|---|---|---|
| **A. Satu sumber air di tengah (dipilih pemilik)** | Data utama langsung terbaca, punya ciri sendiri, bug posisi beres dari susunannya | Detail model perlu scroll |
| B. Semua data di satu layar | Semua terlihat sekaligus di desktop | Padat, paling mirip Jerouter |
| C. Cerita lewat scroll | Paling dramatis | Berat di HP, lama sampai ke data |

## Susunan halaman

```text
                Bansos Tahun Baru
                       💧
                    \  |  /
                    6,8B
           token tersisa dari 10B
  Ditutup 1 hari 04:12:09 · habis ±9 jam · 99% sukses
                [ Salin API key ]
 ----------------------------------------------------
  Request 24 jam terakhir                      1.204
  ~~~~~/\~~~~~~~/\/\~~~~~~   grafik selebar konten
  Jawaban pertama 1,2 dtk   58 token/dtk   ±37 orang
 ----------------------------------------------------
  Model           Kondisi    Kecepatan    Pemakaian
  model-cepat     Lancar     71 tok/dtk   ======
 ----------------------------------------------------
  Baru aja dipakai          Input / Output / Cache
 ----------------------------------------------------
  Pasang: API key, Base URL, lalu contoh per tools
```

- Layar pertama setinggi layar penuh. Angka jadi elemen terbesar dan semua isinya rata tengah, di desktop maupun HP.
- "Salin API key" langsung menyalin key utuh dan selalu ada di layar pertama. Key dan base URL lengkap ada di bagian Pasang. Key tetap tersamar di layar.
- Data ditata di permukaan terbuka dengan jarak dan garis tipis, bukan satu kartu per angka. **[usul]**
- Grafik 24 jam digambar sebagai permukaan air, senada dengan angkanya. Arahkan kursor, tap, atau pakai tombol panah untuk membaca nilai per jam. **[usul]**
- Baris model bisa diklik untuk menyalin ID. Pencarian muncul kalau modelnya 7 atau lebih.
- Di HP, tabel model jadi baris dua tingkat tanpa geseran horizontal. Cara pasang tetap berupa daftar ke bawah.

## Data

| Data | Arti persis |
|---|---|
| Sisa token | Budget dikurangi pemakaian. Tanpa budget: total terpakai |
| Kira-kira habis | Sisa dibagi laju 10 menit terakhir |
| Sukses | Request berhasil dibagi request selesai, 24 jam terakhir |
| Request per jam | Request selesai per jam, 24 titik. Jam terakhir ditandai belum penuh |
| Jawaban pertama | Rata-rata waktu sampai token pertama, hanya request streaming, 24 jam |
| Kecepatan | Token output dibagi waktu setelah token pertama, hanya streaming, 24 jam |
| Perkiraan orang | Jumlah IP berbeda 24 jam terakhir, ditulis dengan "±" |
| Kondisi model | Dari 1 jam terakhir: Lancar (sukses 95% ke atas), Kadang gagal (70 sampai 95%), Sering gagal (di bawah 70%), Belum ada data (kurang dari 5 request) |
| Input, output, cache | Total sejak bansos dibuat |

Aturan hitung: **[usul]**

- Satu request dari pengunjung dihitung satu kali. Pindah akun di dalam router bukan kegagalan selama pengunjung akhirnya mendapat jawaban.
- Dibatalkan pengunjung dan ditolak sebelum diteruskan (rate limit, model tidak diizinkan) tidak masuk hitungan sukses.
- Persen sukses dan kecepatan tampil setelah ada minimal 20 request. Di bawah itu disembunyikan.
- Kalau IP yang tercatat ternyata IP proxy server, perkiraan orang tidak ditampilkan.
- Data kosong punya kalimatnya sendiri. Bansos di VPS saat dokumen ini ditulis tidak punya request dalam 24 jam terakhir, jadi keadaan kosong akan langsung terlihat publik dan harus tetap bagus.

## Backend

- Tabel baru berisi ringkasan per bansos, per jam, per model: request selesai, sukses, token input, output, cache, serta jumlah waktu untuk menghitung rata-rata. Dihitung di memori dan disimpan sekali per menit, jadi server yang mati mendadak paling banyak kehilangan 1 menit statistik. Budget token tetap dicatat per request. Tabel yang sudah ada tidak diubah, jadi data lama aman dan angka tidak hilang saat restart. **[usul]**
- Riwayat sebelum rilis tidak diisi mundur, karena kegagalan dan waktu token pertama tidak tersimpan lengkap. Total input, output, dan cache sebelum rilis diambil dari `usageHistory`.
- Jumlah IP dihitung di server. Hanya angkanya yang dikirim.
- Endpoint baru `GET /bansos/{id}/stats`, hasilnya disimpan 30 detik di memori supaya banyak pengunjung tidak membebani database. Halaman mengambilnya tiap 60 detik.
- `/live` tetap kecil (maksimal 600 byte) dan tetap tiap 15 detik.
- Ringkasan dihapus bersama bansosnya.

## Gerakan

Pembagian kerja: GSAP mengatur urutan pembuka, kemunculan bagian, hitungan angka, dan grafik. Fisika air, riak, dan percikan tetap di canvas.

1. Tetesan muncul di tengah layar secara horizontal, menggantung sampai data tiba, lalu jatuh.
2. Saat menyentuh dasar angka, air pecah: lembaran air naik membentuk mahkota, butiran dengan ukuran dan arah berbeda terlempar, lalu jatuh lagi dan membuat riak kecil.
3. Air mengisi bentuk angka sampai sisa budget. Hitungan berhenti di nilai asli.
4. Judul, fakta, dan tombol muncul dari titik jatuh ke luar. Bagian di bawahnya muncul saat masuk layar.

- Pembuka maksimal 2,4 detik setelah data tiba. Tap, klik, scroll, atau tombol apa pun langsung menyelesaikannya.
- Selama pembuka, bagian di bawah layar pertama tidak terlihat duluan.
- Posisi tetesan dihitung dari tengah layar, bukan dari lebar angka, dan dihitung ulang saat ukuran layar berubah.
- Setelah terbuka: request baru menjatuhkan tetes kecil dengan percikan kecil, kursor membuat riak, dan salin key memercikkan air.
- Di HP jumlah butiran dikurangi. Canvas berhenti saat tidak terlihat.
- `prefers-reduced-motion`: tanpa pembuka, percikan, dan ketikan. Semua isi langsung tampil.

## Gaya

- Biru gelap dan air tetap jadi identitas. Huruf Plus Jakarta Sans dan JetBrains Mono tetap dipakai.
- Warna hanya untuk air dan kondisi model. Kondisi selalu disertai teks, tidak mengandalkan warna.
- Bahasa santai yang sekarang tetap dipakai, tanpa kalimat promosi.

## Keadaan lain

- Habis, lewat waktu, dan dijeda: tanpa pembuka penuh. Tampil pesan penutup, total token terpakai, dan total request. Key, model, dan statistik disembunyikan. **[usul]**
- Koneksi putus: angka terakhir tetap ada dengan keterangan belum diperbarui.
- `/stats` gagal: layar pertama tetap jalan, bagian statistik memberi keterangan dan mencoba lagi.
- Link salah: pesan yang sekarang tetap dipakai.

## Batasan teknis

- GSAP inti 3.15.1 (28,4 KB terkompresi) disimpan di binary dan disajikan dari server sendiri, dengan keterangan lisensinya utuh. ScrollTrigger tidak dipakai (hemat 18 KB); pemicu scroll memakai IntersectionObserver.
- Batas ukuran naik dari 15 KB ke 60 KB terkompresi untuk HTML, CSS, JS, dan GSAP. Font tidak termasuk, sama seperti sebelumnya.
- CSP tidak dilonggarkan. Teks dari pemilik tidak pernah jadi HTML.

## Pengujian

- Go: hitungan per jam, sukses setelah pindah akun, dibatalkan pengunjung, bertahan setelah restart, terhapus bersama bansos, dan `/stats` tidak memuat IP, akun, provider, atau biaya.
- Browser dengan data tiruan di 320, 390, 844 landscape, 768, 1440, dan 1920: posisi tetesan paling jauh 1px dari tengah layar, tidak ada geseran horizontal atau elemen bertabrakan.
- Pembuka: normal, dilewati, data lambat, ukuran layar berubah di tengah jalan, dan gerakan dikurangi.
- Keadaan: kosong, sepi, ramai, tanpa budget, dijeda, habis, lewat waktu, koneksi putus, dan link salah.
- Kontras, fokus keyboard, dan pembaca layar untuk grafik dan daftar model.
- Semua tes yang ada tetap lolos. Tes batas ukuran disesuaikan.

## Diserahkan ke pembuat

Angka fisika air, kurva gerakan, ukuran huruf, jarak, warna persis, nama tabel dan field, serta pembagian file.
