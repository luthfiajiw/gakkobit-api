# Modul Pelafalan / Shadowing & Ringkasan Progres Belajar (Prioritas 2 — Fase 5)

Modul Pelafalan (`internal/speaking`) memungkinkan siswa berlatih pengucapan bahasa Jepang (`ja-JP`) menggunakan **Azure Pronunciation Assessment** dari browser lewat Azure Speech SDK. Audio rekaman **tidak pernah diunggah atau disimpan** di server, dan tidak ada konten admin baru: halaman Shadowing mengagregasi materi terpublikasi dari Kotoba, Bunpou, Dokkai, dan Choukai.

## Konfigurasi

Tambahkan variabel berikut di `.env` / `compose.yml`:

```dotenv
AZURE_SPEECH_KEY=...
AZURE_SPEECH_REGION=...
SPEAKING_DAILY_QUOTA=50
SPEAKING_MAX_DURATION_SEC=15
```

> [!WARNING]
> **Batas Biaya di Sisi Azure**: Token sementara yang diterbitkan melalui `POST /api/v1/speaking/assessment-token` (memakai ulang penukaran STS Azure di `internal/speech`) berlaku untuk **seluruh resource Azure Speech**, bukan terbatas pada satu fitur saja. Kuota harian di server (`speaking_daily_usage`) membatasi penerbitan token dan pencatatan hasil per pengguna, namun belum menjadi batas biaya yang benar-benar ketat di sisi cloud. Pasang juga **budget alert / quota cap** di level resource Azure Speech (termasuk mempertimbangkan biaya render TTS Choukai saat publish).

## Skema Database (`000030_speaking_module`)

- Enum `speaking_source_type`: `kotoba`, `grammar`, `reading`, `listening`.
- `speaking_best_scores`: menyimpan skor terbaik per `(user_id, source_type, item_key)` beserta rincian (`best_overall_score`, `best_accuracy_score`, `best_fluency_score`, `best_completeness_score`, `attempts_count`, `last_practiced_at`).
- `speaking_daily_usage`: menghitung pemakaian kuota per `(user_id, local_day)` berdasarkan timezone pengguna dan rollover pukul `04:00` lokal (sama dengan `internal/activity`).

## Alur Penilaian & Kuota

1. Klien mengecek sisa kuota lewat `GET /api/v1/speaking/quota`.
2. Klien meminta token assessment lewat `POST /api/v1/speaking/assessment-token` (`Cache-Control: no-store`). Server menolak dengan `429 Too Many Requests` jika `used_today >= daily_limit`; jika masih tersedia, server menukar kunci Azure Speech via `speech.Handler.ExchangeToken`.
3. Browser menjalankan rekaman (maksimal `SPEAKING_MAX_DURATION_SEC`, default 15 detik) dan Azure Pronunciation Assessment secara langsung tanpa mengunggah audio ke API.
4. Setelah mendapat skor, klien mengirim skor ke `POST /api/v1/speaking/results`:
   - Server mengecek & menaikkan kuota secara atomik (`429` jika kuota habis).
   - Server menyimpan/memperbarui `speaking_best_scores` (hanya menimpa rincian skor terbaik jika `overall_score > best_overall_score`).
   - Server mencatat XP melalui `internal/activity` (`kind = 'speaking_practice'`, 2 XP, idempotency key `speaking_practice:<source_type>:<item_key>:<local_day>`).

## Konvensi `item_key` Shadowing

`GET /api/v1/speaking/shadowing?level=&source=&page=&limit=` mengagregasi materi terpublikasi lintas modul (dilindungi `LevelAccessChecker`) dengan format `item_key` deterministik agar skor dari tombol inline di tiap modul dan halaman Shadowing selalu sinkron:

| `source_type` | Format `item_key` | Sumber |
| --- | --- | --- |
| `kotoba` | `word:<vocab_uuid>`, `example:<vocab_uuid>` | `kotoba_vocabularies` dari topic aktif & visible |
| `grammar` | `example:<example_uuid>` | `grammar_examples` dari point & topic terpublikasi |
| `reading` | `sentence:<reading_uuid>:<p_idx>:<s_idx>` | Kalimat di `readings.annotation` terpublikasi |
| `listening` | `turn:<item_uuid>:<turn_idx>` | Giliran bicara di `listening_items.script` terpublikasi |

## Ringkasan Progres Belajar Dashboard

`GET /api/v1/activity/learning-progress` (terautentikasi) mengembalikan ringkasan progres pengguna untuk seluruh modul:
- `kotoba`: `enrolled_cards`, `mastered_cards`
- `kanji`: `enrolled_cards`, `mastered_cards`, `total_published`
- `grammar`: `enrolled_cards`, `mastered_cards`, `total_published`
- `reading`: `completed_count`, `total_published`
- `listening`: `completed_sets`, `total_published_sets`
- `speaking`: `practiced_items`, `average_best_score`, `daily_quota_used`, `daily_quota_limit`
