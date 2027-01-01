# Bansos ramai: batas per IP dan buang kerja sia-sia

Status: menunggu persetujuan pemilik
Tanggal: 2027-01-01
Dikerjakan sebelum [tampilan Bansos](2027-01-01-bansos-air-di-tengah-design.md).

Tanda **[usul]** berarti keputusan penulis dokumen, bukan permintaan pemilik.

## Tujuan

Bansos disebar ke publik dengan perkiraan ratusan ribu request per hari, lewat satu provider berisi sekitar 100 akun. Router tetap lancar, database tidak bekerja sia-sia, dan satu skrip tidak bisa menutup jalan orang lain.

## Hasil ukur

Laptop dibatasi 2 core, upstream tiruan, 100 akun dengan laju 20 rpm per akun (diuji sebagai 5 request per 15 detik).

| Kondisi | Berhasil | Error ke user | Ditolak upstream |
|---|---|---|---|
| Round-robin, tanpa rule, 25/detik | 375/375 | 0 | 0 |
| Tanpa round-robin, tanpa rule, 25/detik | 55/375 | 320 | 1.320 |
| Tanpa round-robin, rule 429 berteks, 25/detik | 375/375 | 0 | 300 |
| Round-robin, tanpa rule, 60/detik | 500/900 | 400 | 1.602 |
| Round-robin, rule 429 berteks, 60/detik | 500/900 | 400 | 200 |

Kesimpulan: dengan rule 429, retry antar akun sudah bekerja. Di atas batas 100 akun (33/detik) tidak ada akun tersisa untuk dicoba, dan yang kurang hanya pesannya: user menerima 502, bukan 429. Router sendiri sanggup sekitar 345 request/detik dengan 100 akun.

## Yang dikerjakan

1. **Batas per IP, hanya di Bansos.** Dua isian di form Bansos: request per menit dan request bersamaan. 0 berarti tanpa batas. Bansos baru terisi 20 dan 3; yang sudah ada tetap 0 sampai diubah. **[usul]** untuk nilai bansos lama.
   - Berlaku bersama batas per tipe akun yang sudah ada.
   - Tidak ada batas jumlah token per orang.
   - Dihitung di memori per bansos dan per IP. IPv6 dihitung per /64. **[usul]**
   - Pindah akun di dalam router dihitung satu request. Request bersamaan selesai saat jawabannya selesai atau diputus.
   - Saat kena batas: 429, `Retry-After`, dan pesan jelas, sesuai format OpenAI atau Anthropic.
   - IP diambil dari header hanya kalau pengirimnya nginx di server sendiri, supaya tidak bisa dipalsukan.
2. **Semua akun sedang cooldown:** kirim 429 dengan `Retry-After` dari akun yang paling cepat pulih, bukan 502. Berlaku untuk semua provider. Retry dan rule tidak diubah.
3. **Rule 429 buatan pemilik selalu dihormati.** Sekarang rule tanpa teks dengan cooldown di atas 5 detik tetap berhenti setelah 2 akun. Kalau ada rule buatan pemilik yang cocok, lanjut ke akun berikutnya. Tanpa rule, pengaman 2 akun tetap ada.
4. **Query proxy:** 171 query jadi 1.
5. **`usageDaily` berhenti ditulis.** Tidak ada yang membacanya. Tabel dan isinya dibiarkan.
6. **Setelan SQLite** dipasang di semua koneksi, dengan cache per koneksi yang muat di RAM 2 GB.
7. **Gambar latar dashboard** dipisah dari `/api/settings` dan di-cache browser. Menyimpan setelan lain tidak boleh menghapus gambarnya.
8. **Index dobel** `idx_uh_ts` dihapus. `idx_uh_timestamp` isinya sama.
9. **Detail request Bansos yang sukses** tidak ditulis ke `requestDetails`, karena tidak berisi chat dan sudah ada di riwayat. Error tetap ditulis.
10. **nginx di VPS:** `worker_connections` dari 768 ke 8192, dicek dengan `nginx -t` lalu reload.

## Tidak dikerjakan

- Batas rpm per akun upstream: rule dan retry sudah menanganinya.
- Cache akun di memori dan tulis riwayat per rombongan: tidak perlu untuk 100 akun dan 33 request/detik.
- Menghapus riwayat, detail lama, atau backup.

## Pilihan yang dipertimbangkan

| Pilihan | Hasil |
|---|---|
| **Buang kerja sia-sia + batas per IP (dipilih)** | Cukup untuk target, risiko kecil |
| Ditambah tulis per rombongan dan cache akun | Baru berguna jauh di atas batas upstream |
| Postgres atau Redis | RAM dan perawatan bertambah tanpa manfaat di skala ini |

## Perubahan database

Dua kolom baru di tabel `bansos` dan satu index dihapus. Tidak ada baris data yang diubah atau dihapus.

## Yang harus disiapkan pemilik

- Round-robin nyala di provider yang dipakai.
- Rule 429 di provider itu, dengan teks error dari providernya.
- Budget. 200 juta token habis dalam sekitar 20 ribu request kalau rata-rata 10 ribu token per request.
- Ruang disk. Kalau mau dibatasi, retensi 32 hari sudah tersedia di Settings.

## Pengujian

- Go: batas per menit dan bersamaan, IP berbeda, IP palsu, stream yang diputus, pindah akun, kedua format error, semua akun cooldown, rule dengan dan tanpa teks, rotasi proxy, setelan di tiap koneksi, serta setelan lama tetap utuh setelah gambar dipisah.
- Uji beban di atas diulang. Lulus kalau 25/detik tanpa error, dan kelebihan di 60/detik semuanya 429 dengan `Retry-After`.
- Jumlah baris tabel di VPS sebelum dan sesudah rilis sama, kecuali pemakaian baru.
