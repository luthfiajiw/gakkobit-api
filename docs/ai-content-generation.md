# Generasi materi admin dengan AI

Question Sets (pilihan ganda), Kotoba, dan Dokkai mempunyai endpoint generasi masing-masing. Hasil adalah kandidat untuk editor: layanan generasi tidak membuat record materi, merender media, atau menerbitkan konten. API penyimpanan yang sudah ada tetap digunakan.

## Konfigurasi

1. Jalankan migrasi **000042** lewat alur migrasi biasa.
2. Atur `AI_ENABLED=true` dan pilih `AI_PROVIDER=openai` (default) atau `AI_PROVIDER=gemini`. Isi `AI_MODEL` dengan ID model yang mendukung Structured Outputs dan `AI_API_KEY` dengan key dari provider yang sama.
3. Isi `AI_INPUT_USD_PER_MILLION` dan `AI_OUTPUT_USD_PER_MILLION` dengan tarif standar model dalam USD per juta token. Harga wajib positif untuk estimasi biaya dan batas aplikasi.

Contoh Gemini Developer API dengan [Gemini 3.1 Flash-Lite](https://ai.google.dev/gemini-api/docs/models/gemini-3.1-flash-lite#pricing):

```dotenv
AI_ENABLED=true
AI_PROVIDER=gemini
AI_MODEL=gemini-3.1-flash-lite
AI_API_KEY=GANTI_DENGAN_KEY_DARI_GOOGLE_AI_STUDIO
AI_INPUT_USD_PER_MILLION=0.25
AI_OUTPUT_USD_PER_MILLION=1.50
```

Gunakan key dari [Google AI Studio](https://aistudio.google.com/api-keys). Project yang memenuhi syarat dapat memakai kuota Free Tier Google; tarif di `.env` tetap menggunakan tarif standar untuk estimasi lokal dan tidak mengaktifkan billing. Jika mengganti provider atau model, perbarui key dan tarifnya, lalu mulai ulang backend. Tidak perlu migrasi tambahan jika `000042` sudah diterapkan.

Default: 5 panggilan provider per menit dan 100 per hari UTC per admin, anggaran estimasi USD 50 per bulan UTC untuk seluruh aplikasi, dan timeout 90 detik per generasi. `AI_MAX_RETRIES=1` hanya mengulang sekali jika tidak ada kandidat yang lolos validasi dan masih ada kuota/waktu. Setiap percobaan dihitung; biaya direservasi sebelum panggilan menggunakan batas output dan estimasi konservatif input. Jika provider tidak mengirim jumlah token, reservasi tetap tercatat, kecuali pada penolakan kuota Gemini (`429`) yang tidak ditagih. Untuk Gemini, token keluaran mencakup token proses berpikir. Anggaran lokal adalah estimasi, bukan batas tagihan provider.

`AI_QUESTION_ENABLED`, `AI_KOTOBA_ENABLED`, dan `AI_READING_ENABLED` dapat mematikan masing-masing modul. Tanpa konfigurasi AI yang valid, editor manual berfungsi dan endpoint generasi mengembalikan `503`. Log `ai_generation_logs` berisi metadata model, status, jumlah token, dan estimasi biaya per percobaan; log tidak menyimpan materi sumber atau jawaban. Teks yang dimasukkan di dialog dikirim ke provider yang dipilih dengan `store: false`. Penggunaan data oleh Google tetap mengikuti [ketentuan Gemini API](https://ai.google.dev/gemini-api/docs/terms) untuk tier project.

Untuk uji model sebelum rilis, gunakan topik dan teks contoh yang sama untuk setiap kandidat model, mencakup Kana serta N5–N1. Catat proporsi hasil valid, kunci benar, level yang sesuai, dan waktu review pengajar dibandingkan penulisan manual. Gunakan `ai_generation_logs` untuk membandingkan durasi dan biaya per item yang lolos review. Menutup dialog membuang pratinjau lokal; panggilan yang sudah diterima provider mungkin tetap ditagih.

## Kontrak API

Ketiga rute memakai `POST`, `Content-Type: application/json`, dan `Authorization: Bearer <access-token>` dengan role `Admin`. Request melebihi 96 KiB atau dengan field tidak dikenal ditolak.

### `/api/v1/admin/question-sets/ai/generate`

Wajib: `source_type` (`topic|text`), `topic` (string ≤160 untuk mode `topic`) atau `source_text` (string ≤8.000 untuk mode `text`), `level` (`N5`–`N1` atau `KANA`), `count` (integer 1–20), `option_count` (integer 2–4), `instruction_language` (`id|ja`). Opsional: `difficulty` (`easy|medium|hard|mixed`), `include_explanation` (boolean), `additional_instruction` (string ≤500), `exclude` (maksimal 100 string gabungan prompt dan stimulus, dipisahkan newline).

```json
{"source_type":"topic","topic":"Bacaan kana","level":"KANA","count":1,"option_count":2,"instruction_language":"id","include_explanation":true}
```

```json
{"success":true,"data":{"questions":[{"question_type":"multiple_choice","prompt_text":"Pilih bacaan yang tepat.","stimulus_text":"あい","stimulus_media_url":null,"explanation":"あ dibaca a dan い dibaca i.","points":1,"stroke_template_id":null,"show_writing_guide":false,"options":[{"label":"ai","media_url":null,"is_correct":true},{"label":"ao","media_url":null,"is_correct":false}]}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

### `/api/v1/admin/kotoba/ai/generate`

Wajib: `mode` (`generate_topic|generate_vocabulary|from_list`), `level` (`N5`–`N1`), dan `count` (integer 1–50). Wajib `topic` (string ≤160) untuk dua mode pertama, atau `words` (array string unik, ≤80 karakter per kata dan panjang array sesuai `count`) untuk `from_list`. Opsional: `types` (array enum Kotoba), `exclude` (maksimal 200 string gabungan ejaan dan bacaan, dipisahkan newline). Contoh dan terjemahannya selalu dibuat karena keduanya wajib di editor. `title` dan `description` hanya diisi dalam `generate_topic`.

```json
{"mode":"from_list","level":"N5","count":1,"words":["学校"]}
```

```json
{"success":true,"data":{"title":"","description":"","vocabulary":[{"kanji":"学校","hiragana":"がっこう","furigana":[{"text":"学校","reading":"がっこう"}],"romaji":"gakkou","translation":"Sekolah","example":{"japanese":"学校へ行きます。","indonesian":"Saya pergi ke sekolah."},"type":"noun"}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

### `/api/v1/admin/readings/ai/generate`

Wajib: `mode` (`full|passage|questions`), `level` (`N5`–`N1`). `full` dan `passage` membutuhkan `topic` (string ≤160) dan `paragraph_count` (integer 1–8); opsional `passage_type` (`short_story|announcement|email|article|dialogue|information`). `questions` membutuhkan `body_raw` (string ≤20.000). Untuk `full` dan `questions`, `question_count` (integer 1–10) dan `option_count` (integer 2–6) wajib. Opsional: `difficulty`, `include_translation` (untuk bacaan), `include_explanation`, dan `exclude` (maksimal 100 prompt soal). `passage` menghitung satu bacaan di `meta`; mode lain menghitung soal.

```json
{"mode":"full","level":"N5","topic":"Janji bertemu","paragraph_count":1,"question_count":1,"option_count":2,"include_translation":true,"include_explanation":true}
```

```json
{"success":true,"data":{"title":"駅で会います","body_raw":"九時に駅で会います。","translations":["Kami bertemu di stasiun pukul sembilan."],"questions":[{"prompt_text":"何時に会いますか。","options":[{"label":"九時"},{"label":"十時"}],"correct_index":0,"explanation":"九時 berarti pukul sembilan.","order_index":1,"evidence":"九時に駅で会います。"}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

Pada mode `questions`, `title`, `body_raw`, dan `translations` kosong; pada mode `passage`, `questions` kosong. `evidence` adalah kutipan persis dari bacaan untuk pratinjau admin, bukan bagian payload penyimpanan soal. Pemeriksaan struktur dan kutipan tidak memastikan kunci secara semantik; pengajar tetap menilai isi dan level JLPT.

### Status

`200` juga mencakup hasil parsial: `meta` menunjukkan jumlah diminta, dihasilkan, dan valid. Kesalahan generasi berbentuk `{"success":false,"code":"invalid_request","error":"pesan"}`. Middleware autentikasi dapat mengembalikan `{"success":false,"error":"pesan"}` tanpa `code`.

| Status | Arti |
| --- | --- |
| 400 | `invalid_request` — parameter atau JSON tidak valid |
| 401 / 403 | Sesi tidak valid / role bukan Admin |
| 429 | `quota_exceeded` — batas laju, kuota harian, anggaran estimasi Gakkobit, atau kuota dari Gemini tercapai |
| 502 | `invalid_output` / `provider_error` — tidak ada hasil valid atau terjadi kegagalan provider |
| 503 | `unavailable` — generasi dinonaktifkan, provider tidak tersedia, atau reservasi tidak dapat dicatat |
