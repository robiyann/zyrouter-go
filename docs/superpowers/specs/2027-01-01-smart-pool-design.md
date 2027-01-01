# Smart pool, batas IP Bansos, dan buang kerja sia-sia

Status: disetujui 2027-01-01
Tanggal: 2027-01-01
Urutan kerja: dokumen ini, lalu [tampilan Bansos](2027-01-01-bansos-air-di-tengah-design.md), lalu [Smart AI](2027-01-01-smart-ai-design.md).

Tanda **[usul]** berarti keputusan penulis dokumen, bukan permintaan pemilik.

## Tujuan

Bansos disebar ke publik dengan perkiraan ratusan ribu request per hari, lewat satu provider berisi sekitar 100 akun. Router tetap lancar, database tidak bekerja sia-sia, dan satu skrip tidak bisa menutup jalan orang lain. Saat semua akun mati, permintaan yang terus datang tidak boleh ikut menghabiskan bandwidth ke provider.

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
   - IP yang ditolak 30 kali dalam semenit diblokir 10 menit, hanya untuk Bansos itu. Penolakan terjadi sebelum isi request dibaca.
2. **Smart pool**, global untuk semua provider, combo, dan key. Lihat bagian di bawah.
3. **Rule 429 buatan pemilik selalu dihormati.** Sekarang rule tanpa teks dengan cooldown di atas 5 detik tetap berhenti setelah 2 akun. Kalau ada rule buatan pemilik yang cocok, lanjut ke akun berikutnya.
4. **Query proxy:** 171 query jadi 1.
5. **`usageDaily` berhenti ditulis.** Tidak ada yang membacanya. Tabel dan isinya dibiarkan.
6. **Setelan SQLite** dipasang di semua koneksi, dengan cache per koneksi yang muat di RAM 2 GB.
7. **Gambar latar dashboard** dikeluarkan dari jawaban `/api/settings`. Saat dikerjakan ternyata tidak ada tampilan yang memakainya, jadi tidak perlu alamat sendiri. Menyimpan setelan lain tidak boleh menghapus gambarnya.
8. **Index dobel** `idx_uh_ts` dihapus. `idx_uh_timestamp` isinya sama.
9. **Detail request Bansos yang sukses** tidak ditulis ke `requestDetails`, karena tidak berisi chat dan sudah ada di riwayat. Error tetap ditulis.
10. **nginx di VPS:** `worker_connections` dari 768 ke 8192, dicek dengan `nginx -t` lalu reload.

## Smart pool

Status disimpan di memori per akun dan per model. Cooldown tetap disimpan di database seperti sekarang, jadi bertahan saat restart.

| Status | Arti | Dipakai |
|---|---|---|
| Baru | Belum ada catatan sejak router menyala | Ya, sama seperti Sehat |
| Sehat | Hasil terakhir sukses, waktunya dicatat | Ya |
| Istirahat | Kena error, sesuai cooldown dari rule | Tidak |
| Uji coba | Istirahat selesai atau statusnya meragukan | 1 request pada satu waktu. Sukses jadi Sehat, gagal jadi Istirahat |

Baru dan Sehat ikut giliran yang sama. Kalau Sehat didahulukan, akun pertama yang sukses akan menerima semua request.

**Memilih akun**

- Percobaan pertama mengikuti strategi provider (prioritas, round-robin, sticky, batas bersamaan).
- Percobaan berikutnya memilih akun yang belum dicoba, tidak penuh, dan paling baru sukses.
- Akun Uji coba mendapat giliran biasa. Kalau gagal, request itu lanjut ke akun lain, jadi user tidak merasakannya.
- Urutan dasar akun tidak lagi bergantung pada `updatedAt`, supaya giliran round-robin stabil.
- Maksimal 10 akun per request, seperti sekarang.

**Menentukan siapa yang salah**

| Kejadian | Tindakan |
|---|---|
| Ada rule pemilik yang cocok | Ikuti rule |
| 401, 402, 403, 404, 429 | Akun Istirahat, lanjut ke akun lain |
| 429 tanpa rule pemilik dari 2 akun berturut-turut | Request berhenti. Kedua akun jadi Uji coba, bukan Sehat, supaya limit asli tidak ditembak terus dan prompt yang ditolak tidak mengunci semua akun |
| 400 tanpa rule pemilik | Kesalahan request: langsung dikembalikan, status akun tidak berubah |
| 5xx, timeout, koneksi putus | Lanjut ke akun lain. Kalau 3 akun gagal (atau semua, bila akunnya kurang dari 3) dan tidak ada sukses di provider + model itu dalam 30 detik, provider + model dijeda |
| Gagal di relay atau proxy | Ganti proxy sesuai aturan yang ada, akun tidak dihukum |
| User memutus koneksi | Status tidak berubah |

**Jeda provider + model**

- Terjadi karena aturan di atas, atau karena tidak ada satu pun akun yang bisa dipakai.
- Selama jeda tidak ada request keluar. User langsung mendapat jawaban dengan `Retry-After`: 429 kalau penyebabnya limit, 503 kalau providernya gangguan. Combo langsung pindah ke model berikutnya.
- Setelah jeda habis, satu request asli dicoba ke satu akun. Gagal: jeda 5, 10, 20, 40, lalu maksimal 60 detik. Sukses: jeda hilang, dan semua akun yang istirahatnya selesai boleh Uji coba bersamaan.
- Jeda karena semua akun Istirahat berakhir saat akun tercepat selesai istirahat.
- Aksi rule "ignore" tetap tidak mengistirahatkan akun, tapi kegagalannya ikut dihitung untuk jeda.

**Dashboard dan database**

- Daftar akun menampilkan status, sukses terakhir, dan sisa waktu istirahat. Halaman provider menampilkan jeda beserta tombol "Coba sekarang".
- Reset manual mengembalikan status jadi Baru.
- Database hanya ditulis saat cooldown dipasang atau dicabut, bukan di setiap request sukses.

## Tidak dikerjakan

- Batas rpm per akun upstream: rule dan retry sudah menanganinya.
- Skor akun dari kecepatan dan persen sukses. Bisa menyusul.
- Cache akun di memori dan tulis riwayat per rombongan: tidak perlu untuk 100 akun dan 33 request/detik.
- Menghapus riwayat, detail lama, atau backup.

## Pilihan yang dipertimbangkan

| Pilihan | Hasil |
|---|---|
| **Smart pool 4 status + batas per IP + buang kerja sia-sia (dipilih)** | Menutup celah bandwidth, mudah dipahami, rule pemilik tetap menang |
| Hanya jeda, tanpa status akun | Lebih kecil, tapi akun yang masih mati tetap ditembak bersamaan |
| Sistem skor | Sulit ditebak kenapa suatu akun dipilih |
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

- Go: batas per menit dan bersamaan, IP berbeda, IP palsu, stream yang diputus, pindah akun, kedua format error, tiap baris tabel smart pool, jeda dan pemulihannya dengan jam tiruan, pindah model di combo, giliran round-robin yang stabil, rule dengan dan tanpa teks, rotasi proxy, setelan di tiap koneksi, serta setelan lama tetap utuh setelah gambar dipisah.
- Uji beban di atas diulang. Lulus kalau 25/detik tanpa error, dan kelebihan di 60/detik semuanya 429 dengan `Retry-After`. Ditambah: semua akun mati selama 30 detik dengan 60 request/detik, panggilan ke upstream setelah jeda pertama maksimal 1 per jeda.
- Jumlah baris tabel di VPS sebelum dan sesudah rilis sama, kecuali pemakaian baru.
