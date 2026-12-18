# Modul Placement Test JLPT (Prioritas 3 — Fase C)

Modul Placement Test menyediakan tes penempatan bertingkat yang **selalu gratis** (`kana → N5 → N4 → N3 → N2 → N1`) untuk merekomendasikan level dan modul belajar awal tanpa membuka atau mengubah progres lesson secara otomatis.

## Alur Bertingkat & Aturan

- **Urutan Tahap**: `kana` → `N5` → `N4` → `N3` → `N2` → `N1`.
- **Bank Soal Eksklusif**: Setiap tahap mengambil 8–10 soal campuran (`moji_goi`, `bunpou`, `dokkai`, `choukai`; khusus `kana` menggunakan soal pengenalan hiragana/katakana) hanya dari `jlpt_questions` dengan `usage = 'placement'` (tidak pernah bercampur dengan soal `mock`).
- **Batas Lulus Tahap**: `>= 70%` → lanjut ke tahap berikutnya yang memiliki soal placement aktif. `< 70%` → tes selesai dan menampilkan rekomendasi.
- **Tanpa Kebocoran Jawaban**: Saat tahap berstatus `in_progress`, `correct_index`, `explanation_html`, dan `audio_script` tidak pernah dikirim ke client.
- **Cooldown 7 Hari**: Setelah percobaan berstatus `completed`, pengguna dapat mengulang lagi setelah 7 hari. Percobaan yang ditinggalkan (`abandoned`) tidak memicu cooldown.
- **Onboarding & Profil**: Status `placement_level`, `placement_completed_at`, dan `placement_onboarding_dismissed_at` disimpan pada tabel `users` dan diekspos melalui `GET /api/v1/user/profile` dan `GET /api/v1/jlpt/placement/status`.
- **Hanya Rekomendasi**: Hasil berisi `current_level`, `recommended_level`, `recommended_course` (dari tabel `courses` & `levels`), `skill_breakdown`, dan `weak_module_ctas` — tidak pernah mengubah `user_lesson_progress`.
- **Integrasi Fase B**: Jawaban salah otomatis masuk ke `mistake_items` (`source_context = 'placement'`) dan seluruh jawaban tahap N5–N1 tercatat pada `jlpt_mondai_answer_logs` untuk Analisis Kelemahan.

## Seeding Pool Soal Placement (`kana`, `N5`, `N4`)

```sh
go run ./cmd/jlpt-seed
```
