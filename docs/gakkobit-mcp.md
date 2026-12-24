# Membuat draf konten melalui MCP

`gakkobit-mcp` menghubungkan agen lokal ke API admin Gakkobit tanpa mengirim kredensial atau kunci AI melalui chat. Agen membuat kandidat sendiri; server MCP tidak memanggil provider AI Gakkobit. Tinjau isi, kunci jawaban, bukti dan pembahasan sebagai pengajar sebelum menyimpan. Jangan kirim data siswa ke agen.

Bangun executable dari direktori API:

```sh
go build -o ./tmp/gakkobit-mcp.exe ./cmd/gakkobit-mcp
```

Jalankan API terlebih dahulu. Di terminal interaktif, jalankan `./tmp/gakkobit-mcp.exe login` dan masukkan email dan password admin di terminal, bukan di chat. Password tidak ditampilkan. Sesi disimpan di Windows Credential Manager, bukan file plaintext. Origin default adalah `http://127.0.0.1:8000`; gunakan `--api-url https://example.org` setelah `login`, `logout`, atau `serve` untuk origin lain. HTTP hanya diterima untuk loopback.

Untuk menghubungkan ke sesi omp, dari direktori API:

```sh
o2ctl mcp mount gakkobit -- ./tmp/gakkobit-mcp.exe serve
o2ctl mcp status gakkobit
```

Gunakan path absolut executable bila direktori kerja berbeda, dan tambahkan `--api-url` pada `serve` bila diperlukan. Mount ini tidak memerlukan perubahan konfigurasi permanen. Panduan dapat dipakai tanpa login; operasi data memerlukan login admin pada origin yang sama.

## Sambungkan ke Antigravity

Antigravity menjalankan executable Gakkobit sebagai server lokal `stdio`. Tidak perlu mount lewat omp atau membuka port baru untuk MCP. Backend Gakkobit tetap harus berjalan.

1. **Antigravity IDE:** buka **… → MCP Servers → Manage MCP Servers → View raw config**. **Antigravity App:** buka **Plugins → Installed → MCP Servers → Copy Config File Path**, lalu buka file `mcp_config.json`.
2. Tambahkan konfigurasi berikut. Jika file sudah punya `mcpServers`, tambahkan entri `gakkobit` ke dalamnya tanpa menghapus server lain. Sesuaikan path absolut executable dan origin API; contoh ini memakai port `8081`.

   ```json
   {
     "mcpServers": {
       "gakkobit": {
         "command": "D:/Projects/gakkobit/gakkobit-api/tmp/gakkobit-mcp.exe",
         "args": ["serve", "--api-url", "http://127.0.0.1:8081"]
       }
     }
   }
   ```

3. Jika Antigravity berjalan dengan akun Windows yang sama, sesi admin yang masih aktif untuk origin tersebut bisa dipakai ulang. Jika belum login atau sesi sudah habis, jalankan dari direktori API di PowerShell:

   ```powershell
   ./tmp/gakkobit-mcp.exe login --api-url http://127.0.0.1:8081
   ```

   Masukkan kredensial di terminal, bukan di chat atau `mcp_config.json`.
4. Muat ulang server MCP di Antigravity, lalu uji dengan perintah baca saja: “Pakai MCP Gakkobit untuk tampilkan daftar Dokkai. Jangan ubah apa pun.” Biarkan izin `gakkobit_save` di **Ask** dan setujui hanya setelah meninjau pratinjau terakhir.

Lihat [dokumentasi resmi MCP Antigravity](https://antigravity.google/docs/mcp) untuk pengaturan dan izin tool.

## Tinjau dan simpan dari chat

Minta agen mencari tujuan yang ada, membuat dan menampilkan pratinjau lengkap, lalu tunggu balasan berikutnya. Minta revisi jika perlu; revisi membatalkan pratinjau sebelumnya. Hanya setelah Anda secara eksplisit meminta simpan, agen boleh memanggil `gakkobit_save` dengan ID pratinjau terakhir. MCP tidak membaca percakapan dan tidak dapat membuktikan persetujuan; kepatuhan agen dan tinjauan manusia tetap diperlukan.

Hasil disimpan sebagai draf atau nonaktif, tidak diterbitkan otomatis. Tidak ada operasi hapus, unggah, publikasi, atau render audio. Pratinjau hilang saat proses berhenti, dan hanya bisa dipakai sekali oleh sesi admin yang sama. Jika target berubah, buat pratinjau baru. Jika hasil penyimpanan tidak pasti, periksa dengan lookup sebelum mencoba lagi; pada JLPT beberapa soal mungkin sudah tersimpan meski soal berikutnya gagal. Sampul Kotoba harus sudah tersedia dan siap; audio Choukai dirender terpisah dari editor setelah review.

## Logout dan hentikan MCP

Untuk mencabut sesi admin MCP sekaligus menghentikan MCP di omp, jalankan dari direktori API saat backend masih aktif:

```powershell
./tmp/gakkobit-mcp.exe logout
o2ctl mcp unmount gakkobit
```

Gunakan origin yang sama seperti saat login. Contohnya, jika login ke `http://127.0.0.1:8081`, jalankan `./tmp/gakkobit-mcp.exe logout --api-url http://127.0.0.1:8081` sebelum `unmount`.

`logout` mencabut sesi di backend dan menghapusnya dari Windows Credential Manager. Jika hanya ingin menghentikan MCP tanpa logout, jalankan `o2ctl mcp unmount gakkobit` saja. Draf yang sudah disimpan tidak ikut terhapus.
