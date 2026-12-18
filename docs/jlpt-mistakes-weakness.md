# Modul Bank Soal Salah & Analisis Kelemahan (Prioritas 3 — Fase B)

Modul ini melengkapi `internal/jlpt` dengan:
1. **Bank Soal Salah (`mistake_items`)** polimorfik yang mengumpulkan jawaban salah dari seluruh sumber ujian & latihan.
2. **Sesi Review Kuis** dengan aturan kelulusan 2× benar berturut-turut di **hari logis berbeda** (rollover pukul 04:00 sesuai timezone pengguna) dan pemberian **2 XP** harian (`activity_events.kind = 'mistake_review'`).
3. **Analisis Kelemahan (`jlpt_mondai_answer_logs`)** per tipe mondai resmi (tampil sebagai analisis ketika `total_answers >= 5`) beserta rekomendasi materi tertaut (`grammar_point`, `kanji`, `kotoba`) yang langsung bisa di-enroll ke SRS (`POST /api/v1/srs/enrollments`).

## Sumber Pencatatan Otomatis

| Sumber | `source_type` | `source_context` | Mekanisme |
| --- | --- | --- | --- |
| Mock JLPT (Fase A) | `jlpt_question` | `mock` | Otomatis saat finalisasi attempt (submit/expiry) + telemetri mondai |
| Placement Test (Fase C) | `jlpt_question` | `placement` | Siap pakai via `RecordJLPTQuestionAnswer` |
| Question Set Lesson | `lesson_question` | `lesson` | Otomatis saat `SubmitAttempt` khusus `multiple_choice` (`stroke_writing` dikecualikan) |
| Choukai (Listening) | `listening_item` | `choukai` | Otomatis pada `AnswerPracticeItem` (practice) & `SubmitAttempt` (simulation) + telemetri 6 tipe mondai choukai |
| Dokkai (Reading) | `reading_question` | `dokkai` | Diverifikasi server via `POST /api/v1/readings/:id/check` |
| Bunpou ★ (Grammar) | `grammar_star` | `bunpou_star` | Diverifikasi server deterministik (`<grammar_point_id>:<example_id>`) via `POST /api/v1/grammar/points/:id/star-check` + telemetri `narabekae` |

## Aturan Kelulusan & Arsip

- **Benar di hari logis berbeda** (`today != last_correct_local_day`): `consecutive_correct_days` naik `0 → 1 → 2`; saat mencapai `2`, status berubah menjadi `mastered`.
- **Benar ulang di hari logis yang sama**: `consecutive_correct_days` tetap (tidak dapat melompat `1 → 2` di hari yang sama).
- **Salah**: `consecutive_correct_days` di-reset ke `0`, `wrong_count` bertambah, status kembali `active`.
- **Arsip manual**: `POST /api/v1/jlpt/mistakes/:id/archive` dan `POST /api/v1/jlpt/mistakes/:id/unarchive`.
- **Tanpa kebocoran jawaban**: `GET /api/v1/jlpt/mistakes/review` tidak pernah mengirim `correct_index`, `expected_tokens`, `explanation_html`, atau `audio_script`.
