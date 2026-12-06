# Modul Dokkai / Bacaan (Prioritas 2 — Fase 3)

Modul Dokkai menyediakan bacaan bahasa Jepang per level JLPT (N5–N1) dengan tokenisasi morfologis server-side (**Kagome v2 + IPADIC**), furigana otomatis hanya pada token yang mengandung kanji, gloss bahasa Indonesia otomatis dari Kotoba (dengan fallback arti Kanji), override koreksi admin per token, terjemahan per paragraf, dan soal pemahaman pilihan ganda yang dinilai di client.

## Skema database (`000028_dokkai_module`)

- `readings`: `id`, `title`, `level_id` (FK `levels`), `order_index`, `body_raw`, `annotation jsonb` (`{ "paragraphs": [...], "overrides": [...] }`), `translations jsonb` (array string sejajar dengan paragraf), `is_published`, `version` (optimistic locking), timestamps.
- `reading_questions`: `id`, `reading_id` (`ON DELETE CASCADE`), `prompt_text`, `options jsonb` (`[{ "label": "..." }]`), `correct_index`, `explanation`, `order_index`, timestamps.

## Tokenizer (`pkg/jatokenizer`)

- Dibungkus di balik interface `jatokenizer.Tokenizer` (`Tokenize(text) []Token{surface, reading, base_form, pos}`) dengan kamus IPADIC dimuat sekali (`sync.Once`) di satu tempat agar mudah diganti di kemudian hari.
- Bacaan katakana dari IPADIC dikonversi ke hiragana dan **hanya** diisi untuk token yang mengandung karakter kanji (`ContainsKanji`).
- Pemecahan teks bacaan:
  1. **Paragraf**: dipisah berdasarkan baris kosong (`SplitParagraphs`).
  2. **Kalimat**: dipisah pada `。`, `！`, `？`, `!`, `?` sambil mempertahankan tanda baca dan kurung/kutip penutup (`」`, `』`, `）`).
  3. **Gloss otomatis**: pencocokan tepat `base` (atau `surface`) terhadap `kotoba_vocabularies` dari topik aktif & terlihat (mengambil `translation` pertama beserta `vocabulary_id`), dengan fallback ke `kanji.meanings_id[1]` untuk kanji tunggal yang belum ada di Kotoba.

## Override Admin (`token_overrides`)

- Endpoint `POST /api/v1/admin/readings/preview`, `POST /api/v1/admin/readings`, dan `PUT /api/v1/admin/readings/:id` menerima `token_overrides: [{ paragraph, sentence, token, reading?, gloss_id? }]`.
- Override diterapkan di atas hasil tokenisasi & auto-gloss, lalu disimpan bersama anotasi.
- Pada `PUT /api/v1/admin/readings/:id`, jika `body_raw` tidak berubah dan `token_overrides` tidak dikirim (`null`/omitted), override yang sudah tersimpan **dipertahankan** saat re-tokenisasi. Kirim `token_overrides: []` untuk menghapus semua override.
- Respons siswa (`GET /api/v1/readings/:id`) hanya mengembalikan `annotation.paragraphs` tanpa metadata override admin.

## Rute API

Seluruh rute memerlukan `Authorization: Bearer <access-token>`. Rute `/api/v1/admin/readings/*` memerlukan role `Admin`.

| Method | Path | Akses | Deskripsi |
| --- | --- | --- | --- |
| `GET` | `/api/v1/readings` | Siswa | Daftar bacaan published (`?level=&search=&page=&limit=`), `LevelAccessChecker`, `char_count`, `question_count`, `completed_ever`, `completed_today` |
| `GET` | `/api/v1/readings/:id` | Siswa | Detail bacaan published + `annotation` + `translations` + `questions` (termasuk `correct_index` & `explanation`) |
| `POST` | `/api/v1/admin/readings/preview` | Admin | Pratinjau tokenisasi & auto-gloss tanpa menulis ke database |
| `GET/POST` | `/api/v1/admin/readings` | Admin | Daftar/buat bacaan Dokkai |
| `GET/PUT/DELETE` | `/api/v1/admin/readings/:id` | Admin | Detail/ubah (`version` → `409`)/hapus bacaan |

Penyelesaian bacaan dicatat lewat `POST /api/v1/practice/complete` dengan `{"kind": "reading_complete", "item_id": "<reading_id>"}` (menyimpan `ref_id = reading_id` di `activity_events` dan memberikan 2 XP sekali per bacaan per hari lokal).
