# Aturan Arsitektur, Transaksi DB, Konkurensi & Idiomatic Go (`gakkobit-api`)

> **WAJIB UNTUK SEMUA AI AGENT & KONTRIBUTOR:**
> Baca dan patuhi seluruh aturan di dokumen ini **sebelum** menulis, mengubah, atau mereview kode Go apa pun di repositori `gakkobit-api`. Dokumen ini melengkapi [docs/backend-module-conventions.md](backend-module-conventions.md).

---

## 1. Arsitektur Service–Repository & Dependency Injection

1. **Batas 3-Layer yang Tegas (`Handler -> Service -> Repository`):**
   - **Handler (`[module]_handler.go`):** Hanya menangani HTTP transport — parsing parameter/body, ekstraksi `userID` via `utils.GetUserID(c)`, pemanggilan service, mapping sentinel error ke status HTTP, dan serialisasi JSON.
   - **DILARANG** menyuntikkan `*pgxpool.Pool`, `db.WithTx`, atau menulis query SQL di dalam Handler.
   - **Service (`[module]_service.go`):** Hanya menangani logika bisnis, validasi domain, orkestrasi lintas-modul, dan batas transaksi (`db.WithTx`).
   - **DILARANG** mengimpor `github.com/gofiber/fiber/v3`, menerima `fiber.Ctx`, atau mengakses field unexported `repo.q` di dalam Service.
   - **Repository (`[module]_repository.go`):** Satu-satunya layer yang menulis query SQL dan menerima `db.Querier`.
2. **Dilarang Layer Inversion:**
   - Service **tidak boleh** bergantung pada Handler modul lain (contoh: `speaking.Service` wajib bergantung pada `*speech.Service`, bukan `*speech.Handler`).
3. **Accept Interfaces, Return Structs (Interface Segregation):**
   - Konstruktor modul baru sebaiknya mengembalikan tipe struct konkrit (`func NewService(...) *Service`, `func NewRepository(...) *Repository`).
   - Definisikan **interface kecil di sisi consumer** (idealnya 1–5 method, seperti `activity.Recorder` atau `speech.TokenExchanger`). Hindari *fat interface* (>15 method) di sisi producer.
   - Jangan gunakan *runtime type assertion backdoor* terhadap interface repository sendiri; perluas interface secara eksplisit atau buat sub-interface terpisah.
4. **Konstruksi Imutabel:**
   - Hindari *mutable post-construction setter* (`SetX`, `ConfigureY`) yang dipanggil setelah objek dibuat; gunakan parameter konstruktor atau *functional options* (`WithX(...)`) agar tidak ada risiko data race atau urutan inisialisasi yang rapuh.
5. **Gunakan Shared HTTP Helpers (`pkg/utils`):**
   - Jangan menduplikasi `getUserID`, `parseUUIDParam`, atau `decodeStrictJSON` secara manual di tiap modul. Gunakan `utils.GetUserID(c)`, `utils.ParseUUIDParam(c, name)`, dan `utils.DecodeStrictJSON[T](c)`.

---

## 2. Database Transaction & Hygiene `pgx/v5`

1. **Standar Utama: Context-Propagated Transaction (`db.TxManager` / `WithinTx` + `db.GetQuerier`):**
   - Semua modul baru dan hasil refactoring **wajib** menyuntikkan `db.TxManager` pada layer `Service` dan membungkus transaksi dengan `s.tx.WithinTx(ctx, func(ctx context.Context) error { ... })`.
   - Layer `Service` dan interface `Repository` **tidak boleh** mengimpor `pgx.Tx` atau mendefinisikan method `UseTx(tx pgx.Tx)`.
   - Di layer `Repository`, setiap method **wajib** mengambil eksekutor melalui `db.GetQuerier(ctx, r.q)` (atau helper `r.querier(ctx)`) sehingga otomatis memakai `pgx.Tx` aktif bila dipanggil di dalam `WithinTx`, dan fallback ke `*pgxpool.Pool` bila di luar transaksi.
   - `pkg/db.Tx.WithinTx` secara otomatis menjamin:
     - **Nested Savepoint:** memanggil `WithinTx` di dalam `WithinTx` otomatis membuat PostgreSQL `SAVEPOINT` via `parentTx.Begin(ctx)` di koneksi yang sama (bebas *pool exhaustion* / *self-deadlock*).
     - **Panic & Cancel Safety:** `defer` rollback memakai `context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)`, melakukan `errors.Join` bila rollback gagal, dan melakukan re-panic setelah rollback selesai.
     - **Unit Testing Tanpa DB:** gunakan `db.NewTxWithStarter(...)` untuk menguji logika transaksi di unit test.

   ```go
   // Service — bebas import pgx.Tx; selalu shadow parameter ctx!
   func (s *Service) Transfer(ctx context.Context, cmd Command) error {
       return s.tx.WithinTx(ctx, func(ctx context.Context) error {
           if err := s.repoA.Update(ctx, cmd); err != nil {
               return err
           }
           return s.repoB.Insert(ctx, cmd) // otomatis 1 transaksi yang sama
       })
   }

   // Repository — tidak perlu UseTx(pgx.Tx)
   func (r *dbRepository) querier(ctx context.Context) db.Querier {
       return db.GetQuerier(ctx, r.q)
   }
   ```

2. **Jangan Membungkus Single-Statement Query dalam `WithinTx`:**
   - Di PostgreSQL, satu statement SQL tunggal (`INSERT`, `UPDATE`, `DELETE`, maupun satu data-modifying CTE `WITH ... UPDATE ... INSERT ...`) **sudah berjalan dalam transaksi atomik implisit**.
   - Membungkus 1 query tunggal dalam `WithinTx` hanya menambah 2 network round-trip (`BEGIN` + `COMMIT`) dan menahan koneksi pool lebih lama tanpa manfaat atomisitas.
   - Gunakan `WithinTx` **hanya** ketika ada **>= 2 query** yang harus atomik bersama, atau membutuhkan `SELECT ... FOR UPDATE` / `pg_advisory_xact_lock` yang harus bertahan hingga query berikutnya selesai.
3. **3 Guardrail Wajib Pola `WithinTx`:**
   - **Shadow parameter `ctx`:** di dalam callback `WithinTx(ctx, func(ctx context.Context) error { ... })`, selalu beri nama parameter `ctx` (atau gunakan `txCtx` secara konsisten) agar `ctx` luar yang tanpa transaksi tidak pernah terpakai secara tidak sengaja.
   - **DILARANG berbagi `txCtx` antar-goroutine paralel:** satu `pgx.Tx` tidak *concurrency-safe*. Jangan pernah meneruskan `ctx` yang membawa transaksi ke `errgroup` atau goroutine paralel; semua query di dalam satu `WithinTx` harus berjalan serial.
   - **Gunakan `db.WithoutTx(ctx)` untuk write independen:** jika di dalam `WithinTx` ada write yang memang sengaja harus ter-commit meski transaksi utama rollback (mis. audit log kegagalan), lepaskan transaksi secara eksplisit dengan `db.WithoutTx(ctx)`.
4. **Status Legacy `db.WithTx` / `UseTx`:**
   - `db.WithTx` (`Exec`) dan `UseTx(tx pgx.Tx)` dipertahankan di `pkg/db/tx.go` hanya untuk kompatibilitas mundur modul lama selama migrasi bertahap. **Jangan gunakan `db.WithTx` / `UseTx` pada modul atau fitur baru.**
   - Pada modul lama yang masih memakai `UseTx`, method `UseTx` wajib mengembalikan instance baru (`&dbRepository{q: tx}`), bukan memutasi struct shared.
   - Jika kode legacy terpaksa memanggil `pool.Begin(ctx)` langsung, **wajib** memakai `defer` rollback dengan `context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)`.
5. **DILARANG Menjalankan External I/O atau Heavy CPU di Dalam DB Transaction:**
   - Jangan pernah memanggil HTTP eksternal (Supabase Storage, Azure TTS/STS, OpenAI/Gemini, Google OAuth, SMTP email) atau proses CPU berat (render PDF) di dalam `WithinTx(...)` / `tx.Exec(...)`.
   - Gunakan pola **Claim (TX singkat) -> Process (di luar TX) -> Complete/Fail (TX singkat)** atau *persisted lease* (lihat `kotoba_service.go` dan `certificate_service.go`).
6. **Atomisitas & Granularitas Lock:**
   - Operasi *read-modify-write* kritis (rotasi refresh token, rate limit OTP, pembaruan streak/kuota/status) wajib dijalankan dalam `WithinTx` dengan row lock (`FOR UPDATE`) atau `pg_advisory_xact_lock`.
   - **Jangan** mengunci baris resource bersama secara eksklusif (`FOR UPDATE`) untuk aksi per-user (misalnya `question_sets` saat `StartAttempt`). Gunakan `pg_advisory_xact_lock(hashtextextended(...))` per `(user_id, resource_id)` dikombinasikan dengan `FOR KEY SHARE` jika perlu menjaga integritas referensi.
   - Saat mengunci JOIN dua tabel (misalnya `certificate_corrections` + `course_certificates`), pastikan semua tabel yang akan dimutasi ikut dikunci (`FOR UPDATE OF req, cert`).
7. **Disiplin `pgx.Rows` & Anti N+1:**
   - Setiap loop `for rows.Next()` **wajib** memiliki `defer rows.Close()` (bukan di dalam loop!) **dan wajib** memeriksa `if err := rows.Err(); err != nil`.
   - Hindari N+1 query atau N+1 transaksi di dalam loop; kumpulkan ID dan lakukan batch query dengan `WHERE id = ANY($1::uuid[])` atau `pgx.Batch`.
   - Semua nilai dinamis SQL termasuk `LIMIT` dan `OFFSET` wajib menggunakan placeholder parameter (`$1`, `$2`, ...), bukan `fmt.Sprintf`.
8. **Startup & Pool Config:**
   - Koneksi startup/ping DB wajib menggunakan context bertimeout (bukan `context.Background()` tanpa batas), dan `MaxConnLifetime` harus terkonfigurasi.

---

## 3. Goroutine, Background Worker & Konkurensi

1. **Dilarang Fire-and-Forget Goroutine di Handler:**
   - Jangan pernah memicu `go func()` liar di dalam HTTP handler. Semua background job/worker wajib didaftarkan melalui `serverLifecycle.runWorkers` di `cmd/main.go` agar ikut dihentikan dengan *graceful shutdown*.
2. **Wajib Panic Recovery pada Setiap Goroutine:**
   - Setiap goroutine background worker (dan eksekusi plugin/generator dinamis seperti AI job runner) wajib dilindungi `defer recover()` yang mencatat `slog.Error` beserta `debug.Stack()`.
3. **Siklus Hidup & Timeout Worker:**
   - Setiap `time.NewTicker` wajib diikuti `defer ticker.Stop()`.
   - Setiap iterasi/tick worker wajib membungkus eksekusinya dengan `context.WithTimeout(ctx, ...)` agar satu operasi yang lambat tidak menggantung selamanya.
   - Setiap worker harus **aman untuk multi-replica**: gunakan `FOR UPDATE SKIP LOCKED`, *persisted lease*, atau *advisory lock* — jangan hanya `SELECT ... LIMIT N` tanpa koordinasi.
   - Gunakan `context.WithoutCancel(ctx)` dengan timeout singkat (3–5 detik) untuk langkah finalisasi/pelepasan lock saat server sedang shutdown.
4. **Keamanan Memori & Concurrency:**
   - Setiap map/cache in-memory yang diakses lintas goroutine wajib dilindungi `sync.Mutex`/`sync.RWMutex` dan memiliki mekanisme batas kapasitas atau pruning periodik agar tidak bocor memori.

---

## 4. Standar Idiomatic Go, HTTP/Fiber v3, Keamanan & Operasional

1. **Zero Unchecked Type Assertions & Bounds Guard:**
   - **Dilarang** menulis `c.Locals(utils.UserIDKey).(uuid.UUID)` tanpa *comma-ok*. Selalu gunakan `uid, ok := utils.GetUserID(c)`.
   - Guard semua akses indeks slice dari nilai DB (misalnya `tierName(tier)` di `league`) agar data tak terduga tidak memicu panic.
2. **Middleware & Konfigurasi Fiber v3:**
   - Aplikasi Fiber wajib mendaftarkan `recover` middleware sebagai middleware pertama, menyetel `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, serta `ErrorHandler` JSON terpusat (`utils.ErrorRes`).
   - `AuthMiddleware()` bersifat idempoten per request agar komposisi middleware berlapis tidak mengulang verifikasi JWT/DB dua kali.
3. **Error Handling & Privasi Error:**
   - Gunakan `errors.Is` / `errors.As` dengan sentinel error milik domain masing-masing (jangan menambah error domain baru ke `pkg/utils/errors.go`; gunakan `fmt.Errorf("...: %w", err)` untuk membungkus error).
   - **Dilarang** mengembalikan `err.Error()` mentah dari database, SMTP, JWT verifier, atau layanan upstream langsung ke client HTTP. Log detail error dengan `slog.Error(...)` dan kembalikan pesan yang bersih serta konsisten dalam Bahasa Indonesia.
   - Bedakan `errors.Is(err, pgx.ErrNoRows)` (`401`/`404`) dari error infrastruktur/timeout DB (`500`/`503`).
4. **Konfigurasi Eksplisit & Structured Logging:**
   - Semua environment variable dan feature flag wajib dideklarasikan di `config/config.go` (`config.Config`). **Dilarang** menyebar pemanggilan `os.Getenv(...)` langsung di dalam paket `internal/`.
   - Gunakan `log/slog` di seluruh kode produksi (`cmd/`, `internal/`, `pkg/`). Hindari `log.Printf` / `fmt.Println`.
5. **Keamanan Outbound Client, SMTP & HTML:**
   - Setiap `http.Client` wajib memiliki `Timeout` eksplisit dan `CheckRedirect: func(...) error { return http.ErrUseLastResponse }` bila mengirim API key/bearer token.
   - Setiap pembacaan body HTTP/upload wajib memakai `io.LimitReader`, dan response body error wajib di-drain (`io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))`) sebelum `Close()` untuk menjaga HTTP keep-alive.
   - Sanitasi CRLF (`\r`, `\n`) pada seluruh header email (`From`, `To`, `Subject`, nama attachment), gunakan `mime/multipart` + `quoted-printable` + RFC 2047 untuk UTF-8, serta pasang `conn.SetDeadline` + `context.AfterFunc` pada koneksi SMTP.
   - Selalu escape teks mentah dengan `html.EscapeString(...)` sebelum menyisipkannya ke markup HTML, dan gunakan `jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()})` saat memverifikasi JWT.

---

## 5. Checklist Verifikasi Wajib Sebelum Menyelesaikan Tugas

Sebelum mengakhiri perubahan kode apa pun di `gakkobit-api`, pastikan seluruh perintah berikut berhasil tanpa error:
1. `go vet ./...`
2. `go test ./...`
3. `go build ./...`
4. `go mod tidy` (jika mengubah dependency)
5. `graphify update .` (agar knowledge graph backend tetap sinkron)
