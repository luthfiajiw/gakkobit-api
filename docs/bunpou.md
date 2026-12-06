# Modul Bunpou / Tata Bahasa (Prioritas 2 — Fase 2)

Modul Bunpou menyediakan topik dan pola tata bahasa JLPT (N5–N1) lengkap dengan rumus koneksi, penjelasan & catatan HTML tersanitasi, contoh kalimat ber-furigana (`[{text, reading}]`), chip susun kalimat + pengecoh (termasuk soal ★ gaya JLPT client-side untuk contoh dengan ≥ 4 token), serta integrasi penuh ke SRS polimorfik.

## Skema database (`000027_bunpou_module`)

- `grammar_topics`: bab/topik tata bahasa per level JLPT (`id`, `title`, `description`, `level_id`, `order_index`, `is_published`, `version`, timestamps).
- `grammar_points`: pola tata bahasa per topik (`id`, `topic_id` CASCADE, `level_id`, `pattern`, `meaning_short`, `formula jsonb`, `explanation_html`, `notes_html`, `related_point_ids uuid[]`, `order_index`, `is_published`, `version`, timestamps).
- `grammar_examples`: contoh kalimat per pola (`id`, `grammar_point_id` CASCADE, `japanese`, `furigana jsonb`, `indonesian`, `highlight_text`, `highlight_start`, `highlight_end`, `tokens text[]`, `distractors text[]`, `order_index`, timestamps).
- Trigger cleanup SRS:
  - `trg_grammar_points_cleanup_srs` (`AFTER DELETE ON grammar_points`): menghapus `srs_cards` polimorfik (`item_type = 'grammar'`).
  - `trg_grammar_topics_cleanup_srs` (`AFTER DELETE ON grammar_topics`): menghapus `srs_cards` dan `srs_enrollments` dengan `source_type = 'grammar_topic'`.

## Sanitasi HTML & Validasi

- `explanation_html` dan `notes_html` disanitasi pada saat penyimpanan dengan whitelist `pkg/contenthtml.HTML` yang sama dengan konten lesson course.
- `highlight_start`/`highlight_end` divalidasi sebagai offset rune Unicode (`0 <= start < end <= runeLen(japanese)`); jika hanya `highlight_text` yang diisi, divalidasi harus muncul di dalam `japanese`.
- `related_point_ids` divalidasi tidak mengandung `uuid.Nil` maupun ID pola itu sendiri, dan seluruh ID harus ada di `grammar_points`.
- Seluruh pembaruan topik dan pola memakai optimistic locking (`version` → `409 Conflict` bila usang).

## Integrasi SRS & XP Latihan

- Pendaftaran topik Bunpou ke SRS menggunakan `POST /api/v1/srs/enrollments` dengan `{"source_type": "grammar_topic", "source_id": "<topic_id>"}` yang diperiksa lewat `LevelAccessChecker`.
- Kartu `item_type = "grammar"` masuk ke antrean `GET /api/v1/srs/session` bersama kosakata dan kanji, menyertakan `grammar_card` (`pattern`, `meaning_short`, `formula`, `level`, `topic_title`, `cloze_sentence` dengan pola dikosongkan sebagai `（　　　）`, `example_japanese`, `example_furigana`, `example_indonesian`).
- Jika topik atau pola tata bahasa di-unpublish, kartu SRS terkait ditangguhkan (`409 Conflict` saat review) tanpa menghapus progres.
- Latihan susun kalimat dan soal ★ dinilai di client dan mencatat XP harian idempoten via `POST /api/v1/practice/complete` dengan `kind: "grammar_practice"`.

## Rute API

Seluruh rute memerlukan `Authorization: Bearer <access-token>`. Rute `/api/v1/admin/grammar/*` memerlukan role `Admin`.

| Method | Path | Akses | Deskripsi |
| --- | --- | --- | --- |
| `GET` | `/api/v1/grammar/topics` | Siswa | Daftar topik published (`?level=&search=`) + jumlah pola & progres SRS |
| `GET` | `/api/v1/grammar/topics/:id` | Siswa | Detail topik published + ringkasan pola published + status SRS |
| `GET` | `/api/v1/grammar/points` | Siswa | Daftar pola published (`?level=&topic_id=&search=&page=&limit=`) |
| `GET` | `/api/v1/grammar/points/:id` | Siswa | Detail pola published + contoh + `related_points` published |
| `GET/POST` | `/api/v1/admin/grammar/topics` | Admin | Daftar/buat topik Bunpou |
| `GET/PUT/DELETE` | `/api/v1/admin/grammar/topics/:id` | Admin | Detail/ubah (`version` → `409`)/hapus topik |
| `GET/POST` | `/api/v1/admin/grammar/points` | Admin | Daftar/buat pola Bunpou + contoh |
| `GET/PUT/DELETE` | `/api/v1/admin/grammar/points/:id` | Admin | Detail/ubah (`version` → `409`, ganti contoh atomik)/hapus pola |
