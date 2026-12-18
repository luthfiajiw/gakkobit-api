# Modul Bank Soal & Simulasi Mock JLPT (Prioritas 3 — Fase A)

Modul `internal/jlpt` menyediakan fondasi bank soal JLPT N5–N1 (terpisah antara penggunaan `mock` dan `placement`) serta simulasi ujian JLPT mode ketat dengan estimasi skor skala resmi (0–180).

## Arsitektur Blueprint Resmi (`jlpt.jp`)

Model data memisahkan **sesi berwaktu** (`jlpt_timed_session_code`) dari **section berskor** (`jlpt_scored_section_code`):

| Level | Sesi Berwaktu (menit) | Section Berskor (maks / min lulus) | Lulus Total |
| --- | --- | --- | --- |
| **N1** | `gengo_dokkai` (110m), `choukai` (55m) | `gengo` (60/19), `dokkai` (60/19), `choukai` (60/19) | 100 / 180 |
| **N2** | `gengo_dokkai` (105m), `choukai` (50m) | `gengo` (60/19), `dokkai` (60/19), `choukai` (60/19) | 90 / 180 |
| **N3** | `moji_goi` (30m), `bunpou_dokkai` (70m), `choukai` (40m) | `gengo` (60/19), `dokkai` (60/19), `choukai` (60/19) | 95 / 180 |
| **N4** | `moji_goi` (25m), `bunpou_dokkai` (55m), `choukai` (35m) | `gengo_dokkai` (120/38), `choukai` (60/19) | 90 / 180 |
| **N5** | `moji_goi` (20m), `bunpou_dokkai` (40m), `choukai` (30m) | `gengo_dokkai` (120/38), `choukai` (60/19) | 80 / 180 |

## Skema Database (`000032_jlpt_mock_module`)

- `jlpt_stimulus_groups`: bacaan, gambar/infografis, atau audio yang dipakai bersama oleh beberapa soal. Memakai ulang tabel `listening_media` dan bucket Supabase `choukai-audio` / `choukai-images`.
- `jlpt_questions`: bank soal JLPT dengan `level_id`, `section`, `mondai_type` resmi, `usage` (`mock` vs `placement`), `narabekae_slots`, 4 opsi (atau 3 untuk `sokuji_outou`), bobot poin, tautan opsional ke `grammar_points` / `kanji` / `kotoba_vocabularies`, dan audio (Azure TTS SSML + cache hash atau upload MP3 manual).
- `jlpt_mock_packages`, `jlpt_mock_package_sessions`, `jlpt_mock_package_questions`: paket simulasi kurasi admin. Constraint `UNIQUE (question_id)` dan trigger DB menjamin satu soal hanya ada di maksimal satu paket mock dan tidak pernah bercampur dengan soal `placement`.
- `jlpt_mock_attempts`, `jlpt_mock_session_attempts`, `jlpt_mock_answers`: riwayat percobaan siswa dengan timer server-side (`started_at`, `expires_at`), jendela lanjut 24 jam (`resume_until`), penanda `attempt_number` & `is_first_attempt`, dan penyimpanan skor estimasi.

## Aturan Mode Ketat & Akses

- **Akses**: Paket #1 (`order_index = 0` atau `is_free_teaser = true`) gratis untuk semua pengguna; paket berikutnya diverifikasi melalui `LevelAccessChecker`.
- **Timer & Kunci Sesi**: Sesi harus dikerjakan berurutan. Sesi yang sudah `submitted` atau `expired` tidak dapat dibuka kembali (`409 session_locked`). Rehat diperbolehkan antar-sesi selama masih dalam jendela 24 jam (`resume_until`).
- **Tanpa Kebocoran Jawaban**: `correct_index`, `explanation_html`, `audio_script`, dan `is_correct` tidak pernah dikirim ke client selama attempt berstatus `in_progress`.
- **Estimasi Skor**: Konversi linear per section berskor ke skala resmi, memeriksa batas lulus total **dan** batas minimum per section, selalu ditandai `is_estimate: true`.
- **XP**: Menyelesaikan simulasi memberikan **10 XP** (`activity_events.kind = 'jlpt_mock_attempt'`), maksimal sekali per paket per hari lokal.

## Seeding Paket Starter Gratis (N5 #1 & N4 #1)

Jalankan seeder idempoten secara eksplisit (tidak berjalan saat startup API):

```sh
go run ./cmd/jlpt-seed
```
