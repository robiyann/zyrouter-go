# Smart AI: operator router

Status: batal, diganti MCP (lihat `docs/API_SPEC.md` bagian 3.11). Pemilik memilih agent sendiri dengan hak admin penuh, tanpa batas wewenang di bawah ini.
Tanggal: 2027-01-01
Dikerjakan setelah [smart pool](2027-01-01-smart-pool-design.md) dan tampilan Bansos.

Tanda **[usul]** berarti keputusan penulis dokumen, bukan permintaan pemilik.

## Tujuan

LLM pilihan pemilik mengawasi kesehatan provider dan akun, lalu bertindak lewat aturan yang di-hardcode. Contoh utama: error baru dari provider dikenali dan dibuatkan rule, sehingga berikutnya ditangani kode tanpa LLM.

Smart AI tidak pernah berada di jalur request. Kalau mati atau salah konfigurasi, router tetap berjalan seperti biasa.

## Pilihan yang dipertimbangkan

| Pilihan | Hasil |
|---|---|
| A. Semua tindakan menunggu persetujuan | Paling aman, tapi tidak menolong saat pemilik tidur |
| **B. Tindakan ringan langsung, yang berisiko menunggu (dipilih)** | Gangguan umum tertangani, kerusakan terbatas |
| C. Semua langsung | Satu salah tebak bisa mematikan banyak akun |

## Wewenang

Batas ini ada di kode. System prompt dan isi data tidak bisa mengubahnya.

| Langsung | Perlu persetujuan | Tidak tersedia |
|---|---|---|
| Istirahatkan akun, maksimal 10 menit | Disable di luar jatah | Hapus akun |
| Tes ulang akun | Ubah rule buatan pemilik | Melihat API key, isi chat, atau IP |
| Jeda atau buka provider + model | Ubah strategi provider | Ubah budget, user, password, atau Bansos |
| Buat rule cooldown, maksimal 10 menit | Rule dengan aksi disable | Perintah shell atau SQL |
| Disable maksimal 3 akun per jam | | Rule dengan aksi delete |

Syarat disable langsung: akun itu gagal terus, sementara akun lain di provider yang sama sukses dalam waktu yang sama. Syaratnya diperiksa kode, bukan LLM.

## Setelan

- Nyala/mati, bawaan mati.
- LLM utama dan cadangan. Cadangan harus dari provider lain, dan LLM dari provider yang sedang diperiksa tidak dipakai.
- System prompt custom.
- Batas token per hari. Kalau habis, berhenti sampai hari berikutnya.
- Pemicu: error yang belum dikenal muncul 5 kali, provider dijeda lebih dari 5 menit, atau tombol "Periksa sekarang". **[usul]**

## Data ke LLM

- Jumlah sukses dan gagal per akun, status smart pool, rule yang ada, dan contoh teks error.
- Akun memakai nomor samaran. Key, token, email, dan IP disensor. Teks error dipotong dan ditandai sebagai data yang tidak dipercaya.
- Error yang sama hanya dianalisis sekali.

## Riwayat

Tiap kejadian mencatat data ringkas, alasan, tindakan, hasil, dan pemakaian token, dengan tombol Batalkan. Tindakan yang menunggu punya tombol Setujui dan Tolak, dan kedaluwarsa setelah 24 jam. **[usul]**

## Pengujian

- LLM tiruan yang meminta tindakan terlarang, melebihi jatah, membalas format rusak, atau lambat: semuanya ditolak dengan aman.
- Teks error berisi perintah tidak menghasilkan tindakan di luar wewenang.
- Key, email, dan IP tidak pernah ada di data yang dikirim.
- Router tetap melayani request saat Smart AI gagal.
