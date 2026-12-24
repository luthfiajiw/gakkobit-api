# Generasi materi admin dengan AI

Question Sets (pilihan ganda), Kotoba, Dokkai, Bunpou, Choukai, Kanji, serta bank JLPT (Mock dan Placement) mempunyai alur AI di editor. Hasil adalah kandidat: admin memilih dan dapat mengedit hasil sebelum menyimpan dengan API editor. Ruang Kerja AI di `/admin/ai` menyediakan generasi lintas modul, antrean massal, tinjauan dokumen, dan ringkasan penggunaan. Kursus dan Materi berada di luar fase ini.
 
Untuk membuat dan meninjau draf lewat agen lokal tanpa provider AI Gakkobit, lihat [panduan MCP](gakkobit-mcp.md).

## Konfigurasi

1. Jalankan migrasi hingga **000043** lewat alur migrasi biasa.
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

Gunakan key dari [Google AI Studio](https://aistudio.google.com/api-keys). Project yang memenuhi syarat dapat memakai kuota Free Tier Google; tarif di `.env` tetap menggunakan tarif standar untuk estimasi lokal dan tidak mengaktifkan billing. Jika mengganti provider atau model, perbarui key dan tarifnya, lalu mulai ulang backend. Migrasi `000043` diperlukan untuk antrean meskipun `000042` sudah diterapkan.

Default: 5 panggilan provider per menit dan 100 per hari UTC per admin, anggaran estimasi USD 50 per bulan UTC untuk seluruh aplikasi, dan timeout 90 detik per generasi. `AI_MAX_RETRIES=1` hanya mengulang sekali jika tidak ada kandidat yang lolos validasi dan masih ada kuota/waktu. Setiap percobaan dihitung; biaya direservasi sebelum panggilan menggunakan batas output dan estimasi konservatif input. Jika provider tidak mengirim jumlah token, reservasi tetap tercatat, kecuali pada penolakan kuota Gemini (`429`) yang tidak ditagih. Untuk Gemini, token keluaran mencakup token proses berpikir. Anggaran lokal adalah estimasi, bukan batas tagihan provider.

`AI_QUESTION_ENABLED`, `AI_KOTOBA_ENABLED`, `AI_READING_ENABLED`, `AI_GRAMMAR_ENABLED`, `AI_LISTENING_ENABLED`, `AI_KANJI_ENABLED`, dan `AI_JLPT_ENABLED` dapat mematikan masing-masing generator. Tanpa konfigurasi AI yang valid, editor manual berfungsi dan endpoint generasi mengembalikan `503`. Log `ai_generation_logs` berisi metadata model, status, jumlah token, dan estimasi biaya per percobaan. Untuk pekerjaan latar belakang, `ai_generation_jobs` menyimpan sumber serta kandidat hingga 24 jam dan membatasi akses ke admin yang mengajukannya. Materi sumber dikirim ke penyedia yang dipilih; penggunaan data Google mengikuti [ketentuan Gemini API](https://ai.google.dev/gemini-api/docs/terms) untuk tier project.

Untuk uji model sebelum rilis, gunakan topik dan teks contoh yang sama untuk setiap kandidat model, mencakup Kana serta N5–N1. Catat proporsi hasil valid, kunci benar, level yang sesuai, dan waktu review pengajar dibandingkan penulisan manual. Gunakan `ai_generation_logs` untuk membandingkan durasi dan biaya per item yang lolos review. Menutup dialog membuang pratinjau lokal; panggilan yang sudah diterima provider mungkin tetap ditagih.

## Kontrak API

Rute di bawah memerlukan `Authorization: Bearer <access-token>` dengan role `Admin`. `POST` menerima `Content-Type: application/json`; request generasi melebihi 96 KiB atau dengan field tidak dikenal ditolak.

### `/api/v1/admin/question-sets/ai/generate`

Wajib: `source_type` (`topic|text`), `topic` (string ≤160 untuk mode `topic`) atau `source_text` (string ≤8.000 untuk mode `text`), `level` (`N5`–`N1` atau `KANA`), `count` (integer 1–20), `option_count` (integer 2–4), `instruction_language` (`id|ja`). Opsional: `difficulty` (`easy|medium|hard|mixed`), `include_explanation` (boolean), `additional_instruction` (string ≤500), `exclude` (maksimal 100 string gabungan prompt dan stimulus, dipisahkan newline).

```json
{"source_type":"topic","topic":"Bacaan kana","level":"KANA","count":1,"option_count":2,"instruction_language":"id","include_explanation":true}
```

```json
{"success":true,"data":{"questions":[{"question_type":"multiple_choice","prompt_text":"Pilih bacaan yang tepat.","stimulus_text":"あい","stimulus_media_url":null,"explanation":"あ dibaca a dan い dibaca i.","points":1,"stroke_template_id":null,"show_writing_guide":false,"options":[{"label":"ai","media_url":null,"is_correct":true},{"label":"ao","media_url":null,"is_correct":false}]}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

### `/api/v1/admin/kotoba/ai/generate`

Wajib: `mode` (`generate_topic|generate_vocabulary|from_list`), `level` (`N5`–`N1`), dan `count` (integer 1–50). Wajib `topic` (string ≤160) untuk dua mode pertama, atau `words` (array string unik, ≤80 karakter per kata dan panjang array sesuai `count`) untuk `from_list`. Opsional: `source` (string ≤8.000), `types` (array enum Kotoba), `exclude` (maksimal 200 string gabungan ejaan dan bacaan, dipisahkan newline). Contoh dan terjemahannya selalu dibuat karena keduanya wajib di editor. `title` dan `description` hanya diisi dalam `generate_topic`.

```json
{"mode":"from_list","level":"N5","count":1,"words":["学校"]}
```

```json
{"success":true,"data":{"title":"","description":"","vocabulary":[{"kanji":"学校","hiragana":"がっこう","furigana":[{"text":"学校","reading":"がっこう"}],"romaji":"gakkou","translation":"Sekolah","example":{"japanese":"学校へ行きます。","indonesian":"Saya pergi ke sekolah."},"type":"noun"}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

### `/api/v1/admin/readings/ai/generate`

Wajib: `mode` (`full|passage|questions`), `level` (`N5`–`N1`). `full` dan `passage` membutuhkan `topic` (string ≤160) dan `paragraph_count` (integer 1–8); opsional `source` (string ≤8.000) dan `passage_type` (`short_story|announcement|email|article|dialogue|information`). `questions` membutuhkan `body_raw` (string ≤20.000). Untuk `full` dan `questions`, `question_count` (integer 1–10) dan `option_count` (integer 2–6) wajib. Opsional: `difficulty`, `include_translation` (untuk bacaan), `include_explanation`, dan `exclude` (maksimal 100 prompt soal). `passage` menghitung satu bacaan di `meta`; mode lain menghitung soal.

```json
{"mode":"full","level":"N5","topic":"Janji bertemu","paragraph_count":1,"question_count":1,"option_count":2,"include_translation":true,"include_explanation":true}
```

```json
{"success":true,"data":{"title":"駅で会います","body_raw":"九時に駅で会います。","translations":["Kami bertemu di stasiun pukul sembilan."],"questions":[{"prompt_text":"何時に会いますか。","options":[{"label":"九時"},{"label":"十時"}],"correct_index":0,"explanation":"九時 berarti pukul sembilan.","order_index":1,"evidence":"九時に駅で会います。"}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

Pada mode `questions`, `title`, `body_raw`, dan `translations` kosong; pada mode `passage`, `questions` kosong. `evidence` adalah kutipan persis dari bacaan untuk pratinjau admin, bukan bagian payload penyimpanan soal. Pemeriksaan struktur dan kutipan tidak memastikan kunci secara semantik; pengajar tetap menilai isi dan level JLPT.

### `POST /api/v1/admin/grammar/ai/generate`

Wajib: `level` (`N5`–`N1`), `pattern` (string ≤160), `mode` (`full|examples`), `count` (integer 1–8). Opsional: `source` (string ≤8.000) dan `exclude` (maksimal 100 kalimat Jepang).

```json
{"level":"N5","pattern":"〜たいです","mode":"full","count":1}
```

```json
{"success":true,"data":{"meaning_short":"Ingin melakukan","formula":["V ます + たいです"],"explanation_html":"<p>Menyatakan keinginan.</p>","notes_html":"","examples":[{"japanese":"水を飲みたいです。","furigana":[{"text":"水","reading":"みず"},{"text":"を飲みたいです。","reading":""}],"indonesian":"Saya ingin minum air.","highlight_text":"たいです","highlight_start":null,"highlight_end":null,"tokens":["水","を","飲み","たい","です。"],"distractors":["たく"],"order_index":1}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

`examples` mengembalikan metadata penjelasan kosong. Latihan susun kalimat memakai `tokens` dan `distractors` dari contoh.

### `POST /api/v1/admin/listening/ai/generate`

Wajib: `level` (`N5`–`N1`), `item_type` (`kadai|point|gaiyou|hatsuwa|sokuji|tougou`), `topic` (string ≤160), `count` (integer 1–8), `turn_count` (integer 1–16), `voices` (1–4 nama Azure TTS Jepang yang berbeda, dari `GET /api/v1/admin/listening/voices`). Opsional: `source` (string ≤8.000) dan `exclude` (maksimal 100 teks pertanyaan).

```json
{"level":"N5","item_type":"kadai","topic":"Stasiun","count":1,"turn_count":1,"voices":["ja-JP-NanamiNeural"]}
```

```json
{"success":true,"data":{"title":"駅で会います","description":"Latihan janji bertemu.","items":[{"item_type":"kadai","order_index":1,"prompt_text":"どこで会いますか。","question_position":"after","script":[{"speaker":"A","voice":"ja-JP-NanamiNeural","text":"駅で会います。","pause_ms":300,"furigana":[]}],"options":[{"index":0,"label":"駅"},{"index":1,"label":"学校"},{"index":2,"label":"家"},{"index":3,"label":"公園"}],"correct_index":0,"explanation_html":"<p>Mereka bertemu di stasiun.</p>"}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

`sokuji` memakai tiga opsi dengan `script_text` dan `voice`. Setelah review dan simpan draf, jalankan **Render Audio** dari editor untuk menggunakan Azure TTS.

### `POST /api/v1/admin/kanji/ai/generate`

Wajib: `id` (UUID entri referensi Kanji), `level` (`N5`–`N1`), `count` (integer 1–12). Opsional: `exclude` (maksimal 100 ejaan contoh). Bacaan referensi, goresan, radikal, dan frekuensi tidak dihasilkan ulang.

```json
{"id":"346e6746-49f0-4ded-ac4b-185b31c2a472","level":"N5","count":1}
```

```json
{"success":true,"data":{"meanings_id":["Belajar"],"examples":[{"word":"学校","reading":"がっこう","furigana":[{"text":"学校","reading":"がっこう"}],"meaning_id":"Sekolah","order_index":1}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

### `POST /api/v1/admin/jlpt/questions/ai/generate`

Wajib: `level`, `section`, `mondai_type`, `usage` (`mock|placement`), `count` (integer 1–5), dan setidaknya satu dari `topic` (string ≤160), `source` (string ≤8.000), atau `stimulus_group_id` (UUID grup dengan teks atau transkrip). `difficulty` dapat dikosongkan atau berisi `easy|medium|hard|mixed`; `exclude` opsional, maksimal 100 kunci gabungan `prompt_text`, `prompt_html`, teks tiap giliran audio, dan teks tiap opsi, dipisahkan newline. Kombinasi klasifikasi mengikuti blueprint bank; `KANA` tersedia untuk Placement. `difficulty` dan `difficulty_rationale` adalah perkiraan untuk review, tidak mengubah penilaian placement.

```json
{"level":"N5","section":"moji_goi","mondai_type":"kanji_yomi","usage":"placement","topic":"Stasiun","difficulty":"easy","count":1}
```

```json
{"success":true,"data":{"questions":[{"question":{"level":"N5","section":"moji_goi","mondai_type":"kanji_yomi","usage":"placement","stimulus_group_id":null,"prompt_text":"「駅」の読み方を選んでください。","prompt_html":"","narabekae_slots":null,"options":[{"label":"えき","image_media_id":null,"script_text":"","voice":"","audio_media_id":null},{"label":"えい","image_media_id":null,"script_text":"","voice":"","audio_media_id":null},{"label":"えさ","image_media_id":null,"script_text":"","voice":"","audio_media_id":null},{"label":"いき","image_media_id":null,"script_text":"","voice":"","audio_media_id":null}],"correct_index":0,"explanation_html":"<p>駅 dibaca えき.</p>","points_weight":1,"audio_media_id":null,"audio_script":[],"audio_pause_sec":null,"image_media_id":null,"grammar_point_id":null,"kanji_id":null,"kotoba_id":null,"is_active":false},"difficulty":"easy","difficulty_rationale":"Kosakata umum N5."}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

Stimulus baru berupa HTML aman dari teks polos atau naskah TTS, sesuai mondai. Grup yang dipilih dipakai sebagai sumber, tanpa perubahan pada grup. Editor memuat satu kandidat per soal dan menyarankan review sebelum mengaktifkannya.

### `POST /api/v1/admin/jlpt/packages/:id/suggest-questions`

`id` adalah UUID paket draf. Wajib: `per_mondai` (integer 1–5; target per tipe yang valid menurut blueprint) dan `sessions` (seluruh sesi blueprint di editor). Tiap sesi berisi `session_code` dan `questions`, dengan `question_id` (UUID), `order_index` (integer), serta `points_weight` (angka).

```json
{"per_mondai":1,"sessions":[{"session_code":"moji_goi","questions":[]},{"session_code":"bunpou_dokkai","questions":[]},{"session_code":"choukai","questions":[]}]}
```

```json
{"success":true,"data":{"sessions":[{"id":"e24e263d-74ae-4704-87b4-8d3bdc1553fc","session_code":"moji_goi","title":"Moji・Goi","order_index":0,"duration_minutes":20,"questions":[{"question_id":"6eb258f2-2f4b-4f3c-864d-1278a4b79c15","order_index":0,"points_weight":1,"section":"moji_goi","mondai_type":"kanji_yomi","prompt_text":"「駅」の読み方を選んでください。","has_audio":false}]}],"shortages":[{"session_code":"choukai","section":"choukai","mondai_type":"kadai_rikai","missing":1}]}}
```

Contoh respons menampilkan satu sesi dan satu kekurangan; respons aktual mencakup semua sesi dan kekurangan. Pilihan hanya mengambil soal mock aktif yang belum terpasang, memeriksa kebutuhan naskah/audio Choukai, dan mengabaikan soal yang sudah ada di draf. Kekurangan menautkan ke editor bank AI. Simpan dan aktifkan kandidat di bank, lalu jalankan penyusunan ulang. Rute dapat mengembalikan `400` untuk sesi tidak valid atau `404` jika paket tidak ditemukan.

### `POST /api/v1/admin/ai/review`

Wajib: `level` (`KANA|N5–N1`) dan `content` (string ≤20.000). Opsional: `feature` (string ≤80).

```json
{"level":"N5","feature":"reading","content":"駅を会います。"}
```

```json
{"success":true,"data":{"summary":"Periksa partikel lokasi.","findings":[{"severity":"warning","quote":"駅を会います。","issue":"Partikel を tidak tepat untuk lokasi pertemuan.","suggestion":"Gunakan 駅で会います。"}]},"meta":{"requested_count":1,"generated_count":1,"valid_count":1}}
```

`severity` adalah `critical|warning|note`. Impor sumber dilakukan di browser dari TXT, Markdown, atau CSV UTF-8; admin dapat mengedit teks impor sebelum mengirim. Tinjauan tidak mengubah konten.

### Antrean generasi dan statistik

Tambahkan `?background=1` pada salah satu `POST .../ai/generate` atau `POST /api/v1/admin/ai/review`, dengan payload yang sama. `202` mengembalikan:

```json
{"success":true,"data":{"id":"d78e4c02-6dd2-480a-9f22-3d3f8abd58bf","feature":"reading","status":"queued","created_at":"2026-12-21T12:00:00Z","topic":"Stasiun","level":"N5"},"meta":{"requested_count":0,"generated_count":0,"valid_count":0}}
```

- `GET /api/v1/admin/ai/jobs`: `200`, `{"success":true,"data":[…]}` dengan ringkasan pekerjaan milik admin, tanpa `request` atau `result`. `feature` adalah `question|kotoba|reading|grammar|listening|kanji|jlpt|review`. Ringkasan dapat memuat `topic`, `level`, `target_id` (Kanji), `usage`, `section`, `mondai_type` (JLPT), `finished_at`, `error_code`, dan `error_message`. Semua opsional selain `id`, `feature`, `status`, dan `created_at`.
- `GET /api/v1/admin/ai/jobs/:id`: `200` dengan objek ringkasan yang sama ditambah `request` (JSON asli) dan `result` (respons generasi lengkap bila `completed`), atau `404` bila kedaluwarsa, bukan milik admin, atau tidak ada. Status `queued|running|completed|failed`; validasi domain dapat gagal setelah `202`.
- `DELETE /api/v1/admin/ai/jobs/:id`: `204` tanpa body untuk menghapus hasil atau membatalkan pekerjaan yang belum dimulai, atau `409` jika sedang diproses/tidak tersedia.
- Antrean dibatasi 12 pekerjaan aktif dan 100 pekerjaan tersimpan per admin. Pekerjaan menunggu kuota per menit; kuota harian dan anggaran tetap berlaku. Proses terputus tidak dicoba ulang otomatis untuk menghindari panggilan ganda.
- `GET /api/v1/admin/ai/usage?days=30`: `days` opsional, integer 1–90 (default 30). Mengagregasi percobaan seluruh aplikasi per fitur dan model sejak awal periode UTC, dengan biaya dalam sepersejuta USD.

```json
{"success":true,"data":[{"feature":"reading","model":"gemini-3.1-flash-lite","attempts":3,"partial":1,"failed":0,"pending":0,"input_tokens":420,"output_tokens":1100,"cost_microusd":1755,"valid_count":7}]}
```

### Status

`200` juga mencakup hasil parsial: `meta` menunjukkan jumlah diminta, dihasilkan, dan valid. Kesalahan generasi berbentuk `{"success":false,"code":"invalid_request","error":"pesan"}`. Middleware autentikasi dapat mengembalikan `{"success":false,"error":"pesan"}` tanpa `code`.

| Status | Arti |
| --- | --- |
| 400 | `invalid_request` — parameter atau JSON tidak valid |
| 401 / 403 | Sesi tidak valid / role bukan Admin |
| 429 | `quota_exceeded` — batas laju, kuota harian, anggaran estimasi Gakkobit, atau kuota dari Gemini tercapai |
| 502 | `invalid_output` / `provider_error` — tidak ada hasil valid atau terjadi kegagalan provider |
| 503 | `unavailable` — generasi dinonaktifkan, provider tidak tersedia, atau reservasi tidak dapat dicatat |
