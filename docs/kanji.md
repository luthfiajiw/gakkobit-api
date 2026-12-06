# Modul Kanji (Prioritas 2 — Fase 1)

Modul Kanji menyediakan katalog kanji JLPT (N5–N1), animasi urutan goresan (KanjiVG), latihan menulis client-side (dengan XP harian idempoten lewat `POST /api/v1/practice/complete`), contoh kata otomatis dari Kotoba dan contoh manual, serta integrasi SRS polimorfik melalui set otomatis 20 kanji per level.

## Skema database (`000026_kanji_module`)

- `kanji_radicals`: 214 radikal Kangxi kanonis (`id` 1–214, `character`, `name_id`, `stroke_count`), di-seed langsung oleh migrasi agar integritas FK tersedia sejak awal dan admin dapat mengisi `name_id` berbahasa Indonesia.
- `kanji`: satu baris per karakter kanji unik (NFC), menyimpan `level_id`, `order_index`, `meanings_id`, `meanings_en` (referensi admin), `onyomi`, `kunyomi`, `stroke_count`, `radical_id`, `frequency`, `stroke_data` (format viewBox 109 / 32 titik per goresan dari `pkg/kanastroke`), `source_version`, `is_published`, dan `version` (optimistic locking).
  - Trigger `trg_kanji_cleanup_srs` (`AFTER DELETE ON kanji`) membersihkan kartu `srs_cards` polimorfik (`item_type = 'kanji'`).
- `kanji_examples`: contoh kata manual per kanji (`word`, `reading`, `furigana`, `meaning_id`, `order_index`).

## Seeder CLI (`cmd/kanji-seed`)

Seeder **hanya dijalankan secara eksplisit** (tidak pernah pada startup API) dengan folder data lokal yang diunduh manual:

```sh
go run ./cmd/kanji-seed \
  --kanjivg-dir=./data/kanjivg \
  --kanjidic2=./data/kanjidic2.xml.gz \
  --jlpt-dir=./data/jlpt \
  --source-version=r202604
```

Opsi tambahan:
- `--dry-run`: mem-parse dan memvalidasi seluruh file tanpa menulis ke database.
- `--include-non-jlpt`: ikut mengimpor karakter KANJIDIC2 di luar daftar JLPT N5–N1 (dengan `level_id = NULL`).

Perilaku upsert:
- Idempoten berdasarkan `character`.
- Kanji baru selalu masuk berstatus **draft** (`is_published = false`) dengan `meanings_id = '{}'`.
- Pada konflik (`ON CONFLICT (character)`), field yang sudah diedit admin (`meanings_id`, `is_published`, `kanji_examples`, serta `level_id` / `order_index` yang sudah ditetapkan) **tidak pernah ditimpa**.

## Set SRS otomatis

Untuk setiap level JLPT (`N5`–`N1`), kanji berstatus `is_published = true` diurutkan berdasarkan `(order_index ASC, id ASC)` lalu dipecah per **20 kanji** (`set_number = 1, 2, ...`). Setiap set memiliki `set_id` deterministik berbasis UUIDv5 dari `(SetNamespaceUUID, level_id, set_number)`:
- Pendaftaran memakai `POST /api/v1/srs/enrollments` dengan `{"source_type": "kanji_set", "source_id": "<set_id>"}` (diperiksa dengan `LevelAccessChecker`).
- Perubahan urutan atau publikasi di kemudian hari tidak memindahkan kartu SRS yang sudah terdaftar antar set.
- Kartu `item_type = "kanji"` masuk ke antrean `GET /api/v1/srs/session` yang sama bersama kosakata (berbagi `daily_new_limit`), menyertakan objek `kanji_card`.

## Rute API

Seluruh rute memerlukan `Authorization: Bearer <access-token>`. Rute `/api/v1/admin/kanji/*` juga memerlukan role `Admin`.

| Method | Path | Akses | Deskripsi |
| --- | --- | --- | --- |
| `GET` | `/api/v1/kanji` | Siswa | Daftar kanji published (`?level=&search=&page=&limit=`) |
| `GET` | `/api/v1/kanji/sets` | Siswa | Daftar set otomatis 20 kanji per level + status SRS (`?level=`) |
| `GET` | `/api/v1/kanji/:id` | Siswa | Detail kanji published + radikal + `stroke_data` + `kotoba_examples` (otomatis, maks. 12, prioritas level sama) + `manual_examples` |
| `GET` | `/api/v1/admin/kanji` | Admin | Daftar semua kanji termasuk draft & `meanings_en` (`?level=&status=all\|draft\|published&search=&page=&limit=`) |
| `GET` | `/api/v1/admin/kanji/:id` | Admin | Detail editor lengkap termasuk `meanings_en`, `version`, `is_published`, `stroke_data`, `kotoba_examples`, `manual_examples` |
| `PUT` | `/api/v1/admin/kanji/:id` | Admin | Pembaruan kanji dengan optimistic locking (`version` → `409` jika usang), validasi publikasi (`meanings_id` & `level` wajib), penggantian atomik `manual_examples` |
| `GET` | `/api/v1/admin/kanji/radicals` | Admin | Daftar seluruh 214 radikal Kangxi |
| `PUT` | `/api/v1/admin/kanji/radicals/:id` | Admin | Perbarui `name_id` radikal Kangxi (1–214) |

## Atribusi lisensi data

Modul Kanji menggunakan sumber data terbuka berikut (lisensi wajib ditampilkan pada halaman Kanji di aplikasi):

- **KanjiVG** — Copyright © Ulrich Apel, dilisensikan di bawah **CC BY-SA 3.0** (<https://kanjivg.tagaini.net/>).
- **KANJIDIC2** — Electronic Dictionary Research and Development Group (EDRDG), dilisensikan di bawah **CC BY-SA 4.0** (<https://www.edrdg.org/wiki/index.php/KANJIDIC_Project>).
- **Daftar JLPT N5–N1** — Jonathan Waller (tanos.co.uk), dilisensikan di bawah **CC BY** (<https://www.tanos.co.uk/jlpt/>).
