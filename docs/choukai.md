# Modul Choukai / Listening (Prioritas 2 — Fase 4)

Modul Choukai menyediakan latihan dan simulasi mendengar bahasa Jepang bergaya JLPT (6 tipe soal: `kadai`, `point`, `gaiyou`, `hatsuwa`, `sokuji`, `tougou`), rendering audio multi-voice **Azure Neural TTS** (SSML → MP3) yang di-cache berdasarkan hash naskah, penyimpanan media di Supabase Storage, penilaian server-side via attempt, dan pencatatan XP `listening_attempt`.

## Konfigurasi & Provisioning Bucket

Tambahkan variabel berikut di `.env` / `compose.yml`:

```dotenv
AZURE_SPEECH_KEY=...
AZURE_SPEECH_REGION=...
SUPABASE_URL=https://your-project.supabase.co
SUPABASE_SERVICE_ROLE_KEY=...
SUPABASE_CHOUKAI_AUDIO_BUCKET=choukai-audio
SUPABASE_CHOUKAI_IMAGE_BUCKET=choukai-images
```

Provision bucket secara eksplisit (tidak pernah berjalan saat startup API):

```sh
go run ./cmd/choukai-storage
```

| Bucket | MIME types | Batas ukuran |
| --- | --- | --- |
| `choukai-audio` | `audio/mpeg` | 10 MiB |
| `choukai-images` | `image/png`, `image/jpeg`, `image/webp` | 2 MiB |

## Skema Database (`000029_choukai_module`)

- Enum `listening_item_type`: `kadai`, `point`, `gaiyou`, `hatsuwa`, `sokuji`, `tougou`.
- Enum `listening_attempt_mode`: `practice`, `simulation`.
- `listening_media`: metadata media audio/gambar di Supabase Storage.
- `listening_sets`: katalog set choukai per level & tipe (`is_published`, `version` optimistic lock).
- `listening_items`: soal dalam set (`prompt_text`, `question_position` `before|after|both`, `script jsonb`, `script_hash`, `audio_media_id`, `situation_image_media_id`, `options jsonb`, `correct_index`, `explanation_html` tersanitasi `pkg/contenthtml.HTML`).
- `listening_attempts` & `listening_answers`: riwayat percobaan & jawaban siswa (unik per `(attempt_id, item_id)`).

## Render Audio SSML & Hash Cache

- Suara yang diizinkan berasal dari whitelist `ja-JP-*Neural` (`GET /api/v1/admin/listening/voices`).
- Teks pada setiap giliran di-escape dengan `xml.EscapeText` sebelum membentuk SSML `<voice>` + `<break time="...ms"/>`.
- `script_hash` (SHA-256) dihitung hanya dari `(voice, text, pause_ms)` — menyunting label pembicara (`speaker`) atau `furigana` **tidak** memicu render ulang TTS.
- Opsi audio (`sokuji`, `options[].script_text`) di-render sebagai MP3 terpisah dengan hash sendiri.
- Menyimpan draft (`is_published: false`) tetap berhasil tanpa kredensial Azure/Supabase. Mempublikasikan atau memanggil `POST /api/v1/admin/listening/sets/:id/render-audio` tanpa kredensial mengembalikan `503 Service Unavailable` tanpa membocorkan kunci/respons upstream.

## Mode Latihan vs Simulasi & XP

- **Practice (`practice`)**: siswa dapat memutar ulang audio dan memanggil `POST /api/v1/listening/attempts/:attemptId/answer` untuk melihat `is_correct`, `correct_index`, `script`, dan `explanation_html` per soal.
- **Simulation (`simulation`)**: endpoint `/answer` ditolak dengan `400`; seluruh jawaban dinilai sekaligus saat `POST /api/v1/listening/attempts/:attemptId/submit`.
- Saat submit, server memberi **2 XP** melalui `activity_events` (`kind = 'listening_attempt'`, `ref_id = set_id`, idempotency key `listening_attempt:<set_id>:<local_day>`), maksimal sekali per set per hari lokal pengguna (rollover 04:00).
