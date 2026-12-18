# Prioritas 4 — Gamifikasi dan sertifikat Gakkobit

## Operasional

Terapkan migrasi 000035–000040 sebelum menjalankan versi API ini. Worker bawaan API memproses kredit liga, rekonsiliasi pencapaian dan kelulusan lama, serta pembuatan PDF. Worker berbagi state melalui PostgreSQL dan dapat dilanjutkan setelah restart. Hasil liga dimulai dari XP yang diperoleh setelah pengguna menyetujui partisipasi.

Tentukan `APP_BASE_URL` sebagai origin aplikasi yang digunakan oleh pemegang sertifikat dan pihak yang memverifikasi QR. Untuk Supabase, sediakan bucket khusus privat, isi `SUPABASE_CERTIFICATE_BUCKET` dan jalankan `go run ./cmd/certificate-storage` dengan kredensial storage. Jika bucket tidak disetel, PDF disimpan di PostgreSQL. Pengunduhan keduanya melalui pemeriksaan kepemilikan dan checksum. Pertahankan konfigurasi Supabase bagi dokumen yang sudah terbit apabila mengubah penyimpanan untuk penerbitan baru. `FEATURE_CERTIFICATES=false` menghentikan klaim, pratinjau, retry, dan penerbitan pengganti baru. Verifikasi dan pengunduhan dokumen terbit tetap tersedia.

Waktu liga dihitung di WIB hingga Senin pukul 04.00 WIB. Kredit masuk saat event aktivitas diterima database. Skor tanpa batas XP harian tetap menggunakan deduplikasi per materi dan tanggal kompetisi. Sumber kredit versi ini mencakup lesson, quiz, kartu SRS, latihan menyimak, simulasi JLPT, dan review kesalahan yang sudah memiliki aturan award di backend. Pencatatan latihan dari klien tetap memberi XP pribadi sesuai aturan sebelumnya. Badge Reading Expert dan Speaking Star menunggu bukti penyelesaian yang dinilai server.

Kelulusan menggunakan modul wajib terpublikasi dengan aturan ujian modul yang berlaku. Semua kelulusan yang terverifikasi disimpan sebagai riwayat. Untuk akun lama, tanggal dan status yang dipakai berasal dari progres yang masih tersedia saat rekonsiliasi. PDF mencantumkan kelulusan evaluasi internal apabila ada ujian yang diwajibkan. Sertifikat tersedia berdasarkan kelulusan kursus. Verifikasi mengonfirmasi catatan penerbitan Gakkobit. Nama pada sertifikat berasal dari peserta, dan kode publik memungkinkan orang yang memegang kode mengakses data dokumen valid.

## Kontrak API

Seluruh path di tabel memakai prefix `/api/v1`. Rute pribadi memakai `Authorization: Bearer <access-token>`. Rute admin juga membutuhkan role `Admin`. Kirim JSON dengan `Content-Type: application/json`. Waktu pada API berupa RFC 3339. UUID dan nama berupa string. Angka di bawah menggunakan integer. JSON sukses berbentuk `{"success":true,"data":…}`. Unduhan dan pratinjau mengembalikan `application/pdf`.

| Rute | Request | Isi `data` sukses |
| --- | --- | --- |
| GET `/activity/xp-summary` | — | `{"total_xp":1200,"daily_xp":20,"daily_xp_goal":20,"weekly_league_xp":50,"league_participating":true}` |
| GET `/achievements` | — | Array Achievement |
| GET `/achievements/:code` | — | Achievement |
| GET `/achievements/unseen` | — | Achievement yang memiliki award belum dilihat |
| POST `/achievements/acknowledge` | `{"awards":[{"code":"first_step","tier":1}]}` | `null` |
| PUT `/achievements/showcase` | `{"codes":["first_step"]}` | Array kode tersimpan, maksimal tiga |
| GET `/leagues/tiers` | — | `["Bronze","Silver","Gold","Emerald","Sapphire","Amethyst","Diamond","Shogun"]` |
| GET `/leagues/current`, `/leagues/current/leaderboard` | — | LeagueBoard |
| GET `/leagues/history` | — | Array `{"starts_at":"2026-12-20T21:00:00Z","tier":"Bronze","next_tier":"Silver","rank":1,"size":30,"xp":500}` |
| PUT `/leagues/participation` | `{"enabled":true}` | LeagueBoard |
| GET `/user/social-settings` | — | SocialSettings |
| PUT `/user/social-settings` | SocialSettings | SocialSettings |
| GET `/profiles/:username` | Publik | `{"display_name":"Rizky","username":"rizky","avatar_url":null,"total_xp":null,"streak":null,"featured_badges":["first_step"]}` |
| GET `/courses/:id/certificate-eligibility` | — | `{"eligible":true,"course_title":"N5","status":"available","certificate_id":null}` |
| GET `/certificates` | — | Array Certificate |
| GET `/certificates/available` | — | Array `{"course_id":"<uuid>","course_title":"N5","completed_at":"2026-12-18T04:44:00Z"}` |
| POST `/certificates/preview` | `{"course_id":"<uuid>","recipient_name":"Nama Lengkap"}` | PDF berwatermark |
| POST `/certificates` | `{"course_id":"<uuid>","recipient_name":"Nama Lengkap","name_confirmed":true,"verification_consent":true}` | Certificate. HTTP 202 selama diproses, 200 bila sudah ada |
| GET `/certificates/:id` | — | Certificate |
| GET `/certificates/:id/download` | — | PDF terbit sebagai attachment |
| POST `/certificates/:id/retry` | — | Certificate, HTTP 202 |
| POST `/certificates/:id/correction-requests` | `{"recipient_name":"Nama yang benar"}` | UUID permintaan, HTTP 201 |
| GET `/certificates/verify/:code` | Publik | Verification |

Rute detail kursus yang sudah ada menambahkan objek `progress` dengan field `mandatory_modules`, `completed_mandatory_modules`, `optional_modules`, `completed_optional_modules`, `completion_percentage`, `is_completed`, dan `completed_at` (nullable).

### Contoh objek

```json
{
  "code": "first_step",
  "name": "First Step",
  "category": "belajar",
  "icon": "👣",
  "description": "Pelajaran pertama selesai",
  "current_value": 1,
  "targets": [1],
  "awards": [{"code":"first_step","tier":1,"earned_at":"2026-12-18T04:44:00Z","seen":false}],
  "is_featured": false,
  "available": true
}
```

```json
{
  "enabled": true,
  "tier": "Bronze",
  "starts_at": "2026-12-20T21:00:00Z",
  "ends_at": "2026-12-27T21:00:00Z",
  "server_time": "2026-12-21T03:00:00Z",
  "entries": [
    {"rank":1,"display_name":"Rizky","username":null,"avatar_url":null,"xp":20,"zone":"stay","is_current_user":true}
  ]
}
```

```json
{"username":"rizky","is_public":false,"show_xp":false,"show_streak":false,"show_badges":false}
```

```json
{
  "id": "<uuid>",
  "course_id": "<uuid>",
  "certificate_code": "GKB-2026-7K9P-M4TX-Q8WR-J2YM",
  "recipient_name": "Nama Lengkap",
  "course_title": "N5",
  "course_level": "N5",
  "assessment_passed": null,
  "completed_at": "2026-12-18T04:44:00Z",
  "issued_at": null,
  "status": "generating"
}
```

Status Certificate terdiri dari `generating`, `issued`, `failed`, `revoked`, dan `superseded`. `issued_at` terisi setelah terbit. `assessment_passed` bernilai true atau null. Eligibility juga memakai `locked` dan `available`.

```json
{
  "status": "issued",
  "valid": true,
  "certificate_code": "GKB-2026-7K9P-M4TX-Q8WR-J2YM",
  "issuer": "Gakkobit",
  "recipient_name": "Nama Lengkap",
  "course_title": "N5",
  "course_level": "N5",
  "completed_at": "2026-12-18T04:44:00Z",
  "issued_at": "2026-12-18T05:00:00Z"
}
```

Verification hanya menyertakan `assessment_passed` jika data tersedia. Jika status `revoked` atau `superseded`, objek hanya berisi `status`, `valid: false`, `certificate_code`, dan `issuer`. Kode belum terbit atau tidak ditemukan mengembalikan 404.

### Administrasi

| Rute | Request | Isi `data` sukses |
| --- | --- | --- |
| GET `/admin/achievements` | — | Array Achievement katalog |
| PATCH `/admin/achievements/:code` | `{"targets":[10,25,50,100],"reason":"Alasan perubahan"}` | `null` |
| GET `/admin/leagues/memberships`, `/admin/leagues/flags` | `page`, `limit`, `search` opsional | `{"items":[{"user_id":"<uuid>","display_name":"Rizky","tier":1,"group_id":2,"xp":30,"withdrawn":false,"flagged":false}],"meta":{"page":1,"limit":10,"total":1,"total_pages":1}}` |
| GET `/admin/leagues/periods` | `page`, `limit` opsional | Array `{"starts_at":"2026-12-20T21:00:00Z","settled_at":null,"groups":2,"players":31}` |
| POST `/admin/leagues/memberships/:user/moderate` | `{"reason":"Bukti tercatat","xp_delta":-10,"disqualify":false}`. Gunakan delta null dan `disqualify:true` untuk diskualifikasi | `null` |
| GET `/admin/certificates` | `page`, `limit`, `search` opsional | `{"items":[…Certificate],"total":1}` |
| GET `/admin/certificates/correction-requests` | `page`, `limit`, `search` opsional | Array `{"id":"<uuid>","certificate_id":"<uuid>","requested_name":"Nama","status":"pending","created_at":"2026-12-18T04:44:00Z"}` |
| POST `/admin/certificates/:id/revoke` | `{"reason":"Alasan pencabutan"}` | `null` |
| POST `/admin/certificates/:id/reissue` | `{"reason":"Alasan persetujuan"}`, membutuhkan permintaan koreksi | Certificate baru, HTTP 202 |

Kesalahan JSON memakai `{"success":false,"error":"<pesan>"}`. Status 400 untuk input tidak valid, 401 untuk autentikasi, 403 untuk akses admin, 404 untuk data tidak ditemukan atau bukan milik pengguna, 409 untuk konflik status atau username, 422 untuk kelulusan atau penghargaan yang belum memenuhi syarat, 429 untuk limit Fiber, 503 jika penerbitan dinonaktifkan, dan 500 untuk kegagalan internal. Middleware limiter dapat memakai pesan bawaan Fiber pada HTTP 429.

## Verifikasi lokal

Jalankan `go test ./...`, `go vet ./...`, dan `go build ./...` pada backend. Aktifkan `KANA_TEMPLATE_TEST_DATABASE_URL` yang menunjuk PostgreSQL lokal terisolasi untuk menjalankan `go test ./internal/achievement ./internal/certificate ./internal/league`. Test membuat database disposable dari migrasi dan mencakup ambang badge, kapasitas grup, rollover, settlement, klaim paralel, hak pengunduhan, dan pencabutan.

Di frontend jalankan `npm run check`, `npm run test:unit -- --run`, dan `npm run build`. Gunakan `VITEST_BROWSER_CHANNEL=msedge` bila browser pengujian yang tersedia adalah Microsoft Edge.
