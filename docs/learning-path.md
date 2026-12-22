# Level akun dan Jalur Belajar

## Kontrak HTTP

Semua rute berikut menggunakan awalan `/api/v1`. Gunakan `Authorization: Bearer <access_token>`
kecuali pada profil publik. Semua respons sukses berikut berstatus `200` dengan JSON.
Browser menggunakan proxy SvelteKit yang sudah ada. Rute `/admin` memerlukan peran `Admin`.
Parameter ID pada path wajib berupa UUID. `:username` berupa string. Tanpa keterangan lain,
permintaan tidak memerlukan body atau parameter query. Angka yang dicontohkan adalah bilangan bulat.

### Level akun

`GET /activity/xp-summary`

```json
{"success":true,"data":{"total_xp":1200,"daily_xp":15,"daily_xp_goal":20,"weekly_league_xp":70,"league_participating":true,"account_level":{"level":9,"current_level_min_xp":1100,"next_level_min_xp":1350,"current_xp":100,"required_xp":250,"remaining_xp":150,"progress_percentage":40}}}
```

`GET /profiles/:username` (publik)

```json
{"success":true,"data":{"display_name":"Ayu","username":"ayu","avatar_url":null,"total_xp":1200,"account_level":{"level":9,"current_level_min_xp":1100,"next_level_min_xp":1350,"current_xp":100,"required_xp":250,"remaining_xp":150,"progress_percentage":40},"streak":7,"featured_badges":[]}}
```

Level dihitung dari jumlah XP sepanjang waktu, termasuk XP sebelum migrasi.
Ambang level `n` adalah `25 × (n − 1) × (n + 2) / 2`. Persentase dibulatkan ke bawah.
Saat flag dimatikan, `account_level` bernilai `null` pada ringkasan dan dihilangkan pada
profil publik. Jika `show_xp=false`, profil publik mengembalikan `total_xp:null` tanpa
`account_level`. Level akun tidak menentukan akses, kelulusan, atau sertifikat.

### Editor dan laporan admin

Rute `/admin/modules/:module/activities` (GET/PUT) dan
`/admin/modules/:module/activities/search` (GET) memakai kontrak yang sama dengan editor
lesson. Parent pada URL menentukan prasyarat; aktivitas hanya memiliki satu parent.
Pada respons editor `lesson_id` atau `module_id` bernilai `null`, sesuai parent. Field
`package_id` pada aktivitas adalah string opsional saat menyimpan dan menyimpan identitas
paket untuk sinkronisasi; item aktual tetap berasal dari snapshot `items`.

`GET /admin/lessons/:lesson/activities/search?kind=grammar&q=です&page=1`

- `kind` (string, wajib untuk hasil): `kotoba`, `kanji`, `grammar`, `reading`, `listening`, `speaking`.
- `q` (string opsional, default kosong): cari pada label, keterangan, atau nama paket.
- `page` (integer opsional, mulai 1): 30 hasil per halaman.
- `unmapped=true` (opsional): tampilkan hanya sumber yang belum dipetakan dalam latihan terbit; diabaikan saat memilih paket utuh.
- `package` (string opsional): salin `package_id` dari hasil pencarian; gunakan `page=1` dan
  `q` kosong untuk mengambil semua item dalam paket. Hasil hanya memuat sumber tersedia
  pada level pelajaran. `mapped` mengacu pada pemetaan yang sudah terbit di kurikulum.

```json
{"success":true,"data":{"total":1,"unmapped":1,"items":[{"activity_type":"grammar","source_type":"grammar","source_id":"11111111-1111-4111-8111-111111111111","item_key":"","level_id":"22222222-2222-4222-8222-222222222222","package_id":"33333333-3333-4333-8333-333333333333","package_title":"Dasar","label":"です","detail":"Kopula","position":1,"mapped":false}]}}
```

`PUT /admin/lessons/:lesson/activities` memakai `Content-Type: application/json`.
Body wajib berupa array lengkap. Urutan array menentukan urutan latihan dan item.
`id` (UUID string) dihilangkan untuk latihan baru, wajib untuk mempertahankan latihan lama.
`activity_type` (string sesuai `kind`, tetap setelah dibuat), `title` (string 1–150 karakter),
`estimated_minutes` (integer 0–180; `0` berarti tanpa estimasi), `selection_mode` (`custom` atau `package`) dan `items`
(array tidak kosong) wajib. `description` (string, default kosong) dan `is_published`
(boolean, default false) opsional. Setiap item memakai `source_type` (string) dan
`source_id` (UUID string) dari pencarian, serta `item_key` (string, wajib untuk Shadowing,
default kosong untuk jenis lain). Kombinasi ketiganya unik per latihan.

```json
[{"activity_type":"grammar","title":"Kalimat dasar","description":"Pelajari akhiran","selection_mode":"custom","estimated_minutes":3,"is_published":true,"items":[{"source_type":"grammar","source_id":"11111111-1111-4111-8111-111111111111","item_key":""}]}]
```

`GET /admin/lessons/:lesson/activities` dan `PUT` mengembalikan bentuk yang sama:

```json
{"success":true,"data":[{"id":"44444444-4444-4444-8444-444444444444","lesson_id":"55555555-5555-4555-8555-555555555555","module_id":null,"activity_type":"grammar","title":"Kalimat dasar","description":"Pelajari akhiran","selection_mode":"custom","package_id":"","order_index":1,"estimated_minutes":3,"is_published":true,"created_at":"2026-12-22T09:00:00+00:00","updated_at":"2026-12-22T09:00:00+00:00","items":[{"id":"66666666-6666-4666-8666-666666666666","activity_id":"44444444-4444-4444-8444-444444444444","source_type":"grammar","source_id":"11111111-1111-4111-8111-111111111111","item_key":"","order_index":1,"label":"です","package_id":"33333333-3333-4333-8333-333333333333","package_title":"Dasar"}]}]}
```

Simpan dilakukan dalam satu transaksi dengan kunci pada pelajaran. Item atau latihan yang
dikeluarkan diarsipkan (`order_index=NULL`); `[]` mengarsipkan seluruh daftar. ID item
dipertahankan saat diurutkan ulang. Sumber yang hilang menghasilkan `label`, `package_id`,
dan `package_title` bernilai `null`. Perbaiki atau keluarkan sumber itu sebelum menyimpan.
Paket menyimpan daftar item saat dipilih; sinkronisasi eksplisit mengganti daftar tersebut.

`GET /admin/learning-content/coverage`: filter opsional `course` (UUID) dan `kind` (jenis latihan).

```json
{"success":true,"data":{"inventory":[{"level":"N5","activity_type":"grammar","total":1,"unmapped":0,"reused":0}],"targets":[{"level":"N5","course":"Jepang dasar","kind":"lesson","id":"55555555-5555-4555-8555-555555555555","title":"Salam","items":1,"missing":0,"drafts":0}],"courses":[{"id":"77777777-7777-4777-8777-777777777777","title":"Jepang dasar"}]}}
```

`unmapped` menghitung sumber tersedia tanpa pemetaan terbit. `missing` menghitung referensi
dalam latihan terbit yang tidak dapat ditampilkan lagi.

### Jalur dan latihan siswa

`GET /learning-path` memilih kursus terbit pada level aktif berdasarkan waktu progres terbaru,
lalu urutan level dan kursus. `GET /courses/:course/learning-path` memilih kursus tertentu.

```json
{
  "success":true,
  "data":{
    "courses":[{"id":"77777777-7777-4777-8777-777777777777","slug":"dasar","title":"Jepang dasar","description":null,"thumbnail_url":null,"total_minutes":10,"total_lessons":1,"level":{"id":"22222222-2222-4222-8222-222222222222","code":"N5","name":"Pemula"}}],
    "course_id":"77777777-7777-4777-8777-777777777777",
    "summary":{"total_activities":1,"unlocked_activities":1,"completed_activities":0,"estimated_minutes":3,"completion_percentage":0},
    "units":[{
      "module_id":"88888888-8888-4888-8888-888888888888","title":"Perkenalan","order_index":1,
      "summary":{"total_activities":1,"unlocked_activities":1,"completed_activities":0,"estimated_minutes":3,"completion_percentage":0},
      "activities":[
        {"id":"44444444-4444-4444-8444-444444444444","type":"grammar","title":"Kalimat dasar","status":"available","estimated_minutes":3,"completed_items":0,"total_items":1,"skipped":false,"prerequisite":{"type":"lesson_completed","id":"55555555-5555-4555-8555-555555555555","title":"Salam","is_completed":true}}
      ]
    }],
    "recommended_activity_id":"44444444-4444-4444-8444-444444444444"
  }
}
```

`units[].activities[].type` adalah salah satu dari enam jenis latihan. Materi dan ujian
tidak dikirim sebagai node. Prasyarat `lesson_completed` atau `module_completed` memakai
status resmi kursus. Selesaikan ujian wajib untuk membuka latihan modul terkait.
Status aktivitas: `locked`, `available`, `in_progress`, `completed`. Rekomendasi berupa
UUID atau `null`: utamakan progres aktif terbaru, kemudian latihan yang terakhir terbuka
dan urutan kurikulum untuk waktu yang sama. Latihan dilewati tidak direkomendasikan,
tetapi dapat dibuka kembali. Tanpa kursus, `courses` dan `units` kosong dan `course_id`
adalah UUID nol.

`GET /learning-path/library` mengembalikan jumlah item unik tersedia dan dipelajari
berdasarkan progres dan riwayat yang dipertahankan. Kunci yang tidak ada berarti nol.
`enforced` menunjukkan apakah API membatasi katalog lama.

```json
{"success":true,"data":{"enforced":true,"counts":{"grammar":{"available":1,"studied":0},"kotoba":{"available":2,"studied":1}}}}
```

Rute berikut mengembalikan detail yang sama, hanya untuk aktivitas terbit setelah
pelajaran atau modul terkait selesai, termasuk saat pembatasan katalog belum diaktifkan:

- `GET /learning-activities/:id`
- `POST /learning-activities/:id/start` memulai atau melanjutkan, menghapus tanda lewati.
- `POST /learning-activities/:id/skip` menandai dilewati tanpa menghapus progres.
- `POST /learning-activities/:id/study/:item` menandai satu kosakata dipelajari.
  `:item` adalah `items[].id` dari detail Kotoba, berbeda dari `source_id`. Aman diulang.

```json
{"success":true,"data":{"id":"44444444-4444-4444-8444-444444444444","activity_type":"grammar","title":"Kalimat dasar","description":"Pelajari akhiran","level":"N5","course_id":"77777777-7777-4777-8777-777777777777","lesson_id":"55555555-5555-4555-8555-555555555555","module_id":"88888888-8888-4888-8888-888888888888","items":[{"id":"66666666-6666-4666-8666-666666666666","source_type":"grammar","source_id":"11111111-1111-4111-8111-111111111111","item_key":"","label":"です","detail":"Kopula","completed":false,"in_srs":false}]}}
```

`POST /learning-activities/:id/srs` menambahkan kartu Kotoba, Kanji atau Bunpou yang
tersedia di latihan. Kartu lama beserta jadwalnya dipertahankan. Mengulang menghasilkan
`added:0` jika tidak ada kartu baru.

```json
{"success":true,"data":{"added":1}}
```

Progres juga diperbarui dari `learning_activity_logs` untuk review Kotoba, latihan tulis
Kanji, penyelesaian Bunpou, Dokkai, Choukai, dan penilaian Shadowing. Satu item bisa dipakai
di beberapa latihan yang sudah terbuka. Pencatatan progres ini tidak memberikan XP tambahan.

### Akses dan kesalahan

Jika `LEARNING_ACCESS_ENFORCED=true`, bentuk request/response lama tetap berlaku. Daftar,
pencarian, detail, dan aksi siswa difilter pada `/kotoba/topics`, `/kanji`, `/kanji/sets`,
`/grammar/topics`, `/grammar/points`, `/readings`, `/listening/sets`, `/listening/attempts`,
`/speaking/shadowing`, `/speaking/results`, `/practice/complete`, serta kartu, sesi, pendaftaran
dan review `/srs`. Item Shadowing memakai pasangan `source_type` dan `item_key`.
Respons daftar yang tidak memiliki item tersedia dapat kosong.

| HTTP | Kondisi | Contoh JSON |
| --- | --- | --- |
| 400 | UUID atau pemetaan tidak valid | `{"success":false,"error":"ID latihan tidak valid."}` |
| 401 | Token hilang, kedaluwarsa, atau sesi tidak sah | `{"success":false,"error":"authorization header is required"}` |
| 403 | Peran salah, item terkunci atau latihan tidak bisa masuk SRS | `{"success":false,"error":"Latihan belum tersedia untuk SRS."}` |
| 404 | Kursus, latihan, item Kotoba atau profil tidak tersedia; termasuk detail latihan terkunci | `{"success":false,"error":"Materi tidak tersedia."}` |
| 500 | Kesalahan internal | `{"success":false,"error":"Data pembelajaran belum dapat dimuat."}` |
| 503 | Kebijakan akses gagal dimuat | `{"success":false,"error":"Akses latihan belum dapat diperiksa."}` |

## Aktivasi dan pemulihan

| Variabel lingkungan | Layanan | Default | Efek |
| --- | --- | --- | --- |
| `USER_LEVEL_ENABLED` | API | aktif | `false` menyembunyikan level |
| `COURSE_ACTIVITY_EDITOR_ENABLED` | API | aktif | `false` menonaktifkan rute editor dan laporan |
| `LEARNING_PATH_ENABLED` | API dan SvelteKit | aktif | `false` memulihkan halaman enam modul dan menonaktifkan rute jalur |
| `LEARNING_PATH_CELEBRATIONS_ENABLED` | SvelteKit | aktif | `false` mematikan dialog kenaikan level dan animasi perayaan |
| `LEARNING_ACCESS_ENFORCED` | API | nonaktif | hanya `true` membatasi katalog lama |

1. Periksa versi migrasi dan cadangkan database. Terapkan migrasi tertunda secara berurutan:
   `000044_lesson_activities`, `000045_learning_progress`, `000046_learning_activity_prerequisites`,
   `000047_learning_activity_zero_duration`. Database pada versi 46 cukup menjalankan 47
   untuk mengizinkan durasi `0`. Migrasi 46 menambah prasyarat modul tanpa
   mengubah ID mapping lesson, item, atau progres. Migrasi 45 menjalankan
   `preserve_learning_access(now())` untuk bukti lama.
   Untuk lingkungan Compose lokal, jalankan `docker compose run --rm migrate` dari
   `gakkobit-api` dengan konfigurasi database lokal yang benar; layanan ini menjalankan
   `migrate up` untuk semua versi yang tertunda. Pastikan flag disetel pada lingkungan
   proses layanan masing-masing.
   Akses yang dipertahankan tetap mensyaratkan sumber terlihat dan level aktif.
2. Pertahankan `LEARNING_ACCESS_ENFORCED=false` selama pemetaan. Periksa laporan
   `/admin/learning-content` untuk semua level, item yang belum dipetakan, dan referensi hilang.
   Verifikasi akun baru, lama, akun dengan sebagian item, serta akses paket yang kedaluwarsa.
   `srs.ActiveLevelAccess` saat ini hanya memeriksa `levels.is_active`; belum ada verifikasi
   kepemilikan paket berbayar per pengguna di pemeriksaan itu. Konfirmasikan sumber hak akses
   paket sebelum mengaktifkan pembatasan di produksi.
3. Hentikan sementara penulisan latihan saat peralihan. Catat waktu batas UTC yang tetap.
   Di staging dan sebelum aktivasi, jalankan pemeriksaan berikut dengan parameter `:cutoff`
   serta `:user_id` dari lingkungan tersebut:

   ```sql
   SELECT preserve_learning_access(:cutoff::timestamptz);
   SELECT activity_type, count(*) FROM user_learning_legacy_access GROUP BY 1;
   SELECT * FROM learning_grants(:user_id::uuid);
   SELECT item_type::text, item_id FROM srs_cards WHERE user_id=:user_id::uuid
   EXCEPT SELECT source_type, source_id FROM learning_grants(:user_id::uuid) WHERE item_key='';
   ```

   Pemanggilan kedua dengan batas sama mengembalikan nol jika bukti tidak berubah.
   Tinjau selisih kartu, termasuk sumber yang disembunyikan. Hindari menjalankan fungsi
   dengan batas baru setelah aktivasi karena dapat memperluas akses permanen.
4. Aktifkan pembatasan hanya setelah hasil diverifikasi. Pantau latensi daftar, peta, sesi
   SRS, jumlah penolakan akses dan kesalahan. Untuk pulih, matikan pembatasan terlebih dahulu,
   kemudian matikan jalur di kedua layanan bila perlu. Mulai ulang proses setelah mengubah flag.
   Pertahankan tabel selama rollback aplikasi; rilis API dan frontend V2 bersama karena
   kontrak peta berubah. Migrasi turun `46` sengaja menolak rollback jika sudah ada mapping
   modul, termasuk yang diarsipkan. Migrasi turun `47` menolak rollback jika masih ada latihan
   berdurasi `0`, tanpa mengubah data. Pada pengujian tanpa mapping modul, 46 dapat diturunkan
   sebelum 45 dan 44. Migrasi 45 dan 44 yang turun menghapus progres latihan, bukti akses
   tersalin, dan pemetaan; gunakan hanya setelah mencadangkan dan menghentikan kode terkait.
