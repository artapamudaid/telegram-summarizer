# Telegram Summarizer

Bot dan service HTTP berbasis Go (Fiber) yang mengumpulkan pesan grup Telegram ke Redis Streams, membuat *micro-summary* secara berkala menggunakan API LLM (kompatibel dengan OpenAI Chat Completions), lalu mengirimkan laporan rekap harian otomatis ke grup Telegram.

## Fitur Utama

- **Webhook Telegram (`/webhook`)** dengan deduplikasi `update_id` di Redis dan validasi HMAC-SHA256 opsional (`X-Telegram-Bot-Api-Secret-Token`).
- **Dukungan Multi-Thread / Forum Topic (`TARGET_THREAD_IDS`)** untuk memfilter dan merangkum topic tertentu secara terpisah, lalu mengirim hasil ringkasan kembali ke masing-masing thread asalnya.
- **Micro-Summary Worker** berjalan periodik sesuai `MICRO_CHECK_INTERVAL` ketika jumlah pesan mentah mencapai `MICRO_CHUNK_SIZE`.
- **Daily / Periodic Summary & Cleanup** mengirimkan rekap otomatis sesuai `FINAL_SUMMARY_CRON` (default `59 23 * * *`) atau interval per jam `FINAL_SUMMARY_EVERY_HOURS` (hanya jika ada pesan baru/perubahan pesan), serta membersihkan data stream lama sesuai `CLEANUP_CRON` (default `30 0 * * *`) dan `DATA_RETENTION_DAYS`, menggunakan timezone `TZ` (default `Asia/Jakarta`).
- **Resilient AI Client** dengan rate limiter (`RATE_LIMIT_RPS`, `RATE_LIMIT_BURST`), retry (exponential backoff + jitter), dan circuit breaker.
- **Health Check & Metrics (`/health`)** untuk memantau koneksi Redis dan counter metrik runtime.

## Struktur Project

```text
telegram-summarizer/
├── cmd/server/main.go          # Entrypoint aplikasi & graceful shutdown
├── internal/
│   ├── ai/client.go            # AI HTTP client (rate limit, retry, circuit breaker)
│   ├── config/config.go        # Loader & validasi environment variable
│   ├── metrics/metrics.go      # Atomic runtime counters
│   ├── server/                 # Fiber HTTP server & route handlers
│   ├── storage/redis.go        # Redis Streams storage & deduplikasi
│   ├── summarizer/             # Logika micro-summary & final summary
│   ├── telegram/sender.go      # Pengirim pesan Telegram + auto-split (>4000 chars)
│   └── worker/worker.go        # Background ticker & cron scheduler
├── Dockerfile                  # Multi-stage build (Go 1.26 + Alpine non-root)
├── docker-compose.yml          # Stack app + Redis 7
├── Makefile                    # Shortcut build, test, dan Docker Compose
└── .env.example                # Template konfigurasi environment
```

---

## Setup

### 1. Siapkan Konfigurasi Environment

Salin `.env.example` menjadi `.env`:

```bash
cp .env.example .env
```

Isi minimal variabel wajib di `.env`:

| Variabel | Wajib | Default | Keterangan |
| :--- | :---: | :--- | :--- |
| `TELEGRAM_BOT_TOKEN` | Ya | - | Token bot dari `@BotFather` |
| `TARGET_CHAT_ID` | Ya | - | ID grup/supergroup target (contoh: `-1001234567890`) |
| `TARGET_THREAD_IDS` | Tidak | `""` | Daftar `message_thread_id` (Forum Topic) dipisah koma (contoh: `42,99,105`). Kosongkan untuk meringkas seluruh grup |
| `AI_API_KEY` | Ya | - | API key untuk endpoint AI |
| `AI_API_URL` | Tidak | `https://api.openai.com/v1/chat/completions` | Endpoint Chat Completions |
| `AI_MODEL` | Tidak | `gpt-4o-mini` | Nama model AI |
| `AI_TIMEOUT` | Tidak | `60s` | Timeout request ke API AI |
| `TELEGRAM_WEBHOOK_SECRET` | Tidak | `""` | Secret untuk validasi HMAC-SHA256 header `X-Telegram-Bot-Api-Secret-Token` (kosong = skip validasi) |
| `REDIS_URL` | Tidak | `localhost:6379` | Alamat Redis (otomatis di-override ke `redis:6379` di Docker Compose) |
| `REDIS_PASSWORD` | Tidak | `""` | Password Redis jika ada |
| `HTTP_PORT` | Tidak | `8080` | Port HTTP server (bisa `8080` atau `:8080`; untuk Docker Compose gunakan angka saja, mis. `8080`) |
| `MICRO_CHUNK_SIZE` | Tidak | `30` | Minimal jumlah pesan mentah sebelum diringkas |
| `MICRO_CHECK_INTERVAL` | Tidak | `3m` | Interval pengecekan micro-summary |
| `MAX_CONCURRENT_AI_CALLS` | Tidak | `3` | Batas worker micro-summary paralel |
| `RATE_LIMIT_RPS` | Tidak | `2` | Rate limit request AI per detik |
| `RATE_LIMIT_BURST` | Tidak | `5` | Kapasitas burst rate limiter AI |
| `DATA_RETENTION_DAYS` | Tidak | `7` | Umur maksimal data stream di Redis (hari) |
| `TZ` | Tidak | `Asia/Jakarta` | Timezone aplikasi & cron (contoh: `Asia/Jakarta`, `Asia/Makassar`, `UTC`) |
| `FINAL_SUMMARY_CRON` | Tidak | `59 23 * * *` | Jadwal cron rekap harian (5-field cron). **Tidak boleh** diisi bersamaan dengan `FINAL_SUMMARY_EVERY_HOURS` |
| `FINAL_SUMMARY_EVERY_HOURS` | Tidak | - | Jalankan rekap setiap N jam (contoh: `4`). **Tidak boleh** diisi bersamaan dengan `FINAL_SUMMARY_CRON` |
| `CLEANUP_CRON` | Tidak | `30 0 * * *` | Jadwal cron hapus data lama (5-field cron, default pukul 00:30) |
| `LOG_LEVEL` | Tidak | `info` | Level log JSON (`debug`, `info`, `warn`, `error`) |

### 2. Menjalankan dengan Docker Compose (Direkomendasikan)

Pastikan Docker dan Docker Compose sudah terpasang, lalu jalankan:

```bash
docker compose up -d --build
# atau via Makefile
make up
```

Cek status container dan healthcheck:

```bash
docker compose ps
curl http://localhost:8080/health
```

### 3. Menjalankan Secara Lokal (Tanpa Docker untuk App)

Pastikan Go `1.26+` dan Redis sudah berjalan di `localhost:6379`, lalu jalankan:

```bash
set -a && source .env && set +a
make run
```

---

## Maintenance

### Perintah Harian (`Makefile`)

| Perintah | Fungsi |
| :--- | :--- |
| `make up` | Build dan jalankan `app` + `redis` di background |
| `make down` | Hentikan dan hapus container (data Redis tetap tersimpan di volume `redis_data`) |
| `make logs` | Pantau log seluruh service secara real-time |
| `make test` | Jalankan seluruh unit test dengan race detector (`go test -v -race ./...`) |
| `make vet` | Jalankan `go vet ./...` |
| `make build` | Compile binary produksi ke `bin/server` |

### Monitoring & Endpoint Operasional

- **Health Check & Metrik:**
  ```bash
  curl http://localhost:8080/health
  ```
  Mengembalikan status koneksi Redis (`healthy` / `unhealthy`), `uptime`, serta metrik `messages_received`, `micro_summaries`, `final_summaries`, dan `ai_calls_failed`.
- **Trigger Manual Micro-Summary:**
  ```bash
  curl -X POST http://localhost:8080/trigger/micro
  ```
- **Trigger Manual Final Summary:**
  ```bash
  curl -X POST http://localhost:8080/trigger/final
  ```
- **Backup / Reset Data Redis:**
  Data stream Redis disimpan di volume Docker `redis_data` (dengan mode AOF `appendonly yes`). Untuk mereset data sepenuhnya:
  ```bash
  docker compose down -v
  ```

### Update Aplikasi

```bash
git pull
make test
make up
```

---

## Troubleshooting

### 1. Container `app` gagal start karena error config
- **Gejala:** Container restart terus dengan pesan `Config error: TARGET_CHAT_ID invalid` atau `TELEGRAM_BOT_TOKEN wajib diisi`.
- **Solusi:** Pastikan file `.env` ada di root project dan variabel wajib (`TELEGRAM_BOT_TOKEN`, `TARGET_CHAT_ID`, `AI_API_KEY`) sudah terisi dengan benar.

### 2. `/health` mengembalikan HTTP `503` (`unhealthy`)
- **Gejala:** `"status": "unhealthy"` dan error koneksi Redis.
- **Solusi:**
  - Cek status container Redis: `docker compose ps` dan `docker compose logs redis`.
  - Jika menjalankan secara lokal (di luar Docker), pastikan `REDIS_URL` di `.env` mengarah ke `localhost:6379` dan service Redis lokal sedang aktif.

### 3. Webhook mengembalikan `401 Unauthorized`
- **Gejala:** Log menampilkan `Invalid webhook signature`.
- **Solusi:**
  - Aplikasi memvalidasi header `X-Telegram-Bot-Api-Secret-Token` menggunakan HMAC-SHA256 dari request body dengan key `TELEGRAM_WEBHOOK_SECRET`.
  - Pastikan pengirim webhook (proxy/gateway) menandatangani body dengan secret yang sama, atau kosongkan `TELEGRAM_WEBHOOK_SECRET=` jika tidak menggunakan validasi signature.

### 4. Pesan grup tidak masuk ke summary
- **Gejala:** `messages_received` di `/health` tidak bertambah.
- **Solusi:**
  - Pastikan bot sudah ditambahkan ke grup/supergroup dan **Group Privacy** di `@BotFather` dimatikan (`/setprivacy` -> `Disable`) atau bot dijadikan admin agar bisa membaca semua pesan.
  - Pastikan `TARGET_CHAT_ID` sesuai dengan ID grup target (untuk supergroup diawali `-100`).
  - Jika mengisi `TARGET_THREAD_IDS`, pastikan `message_thread_id` sesuai dengan topic target (dapat dilihat dari link pesan di topic, mis. `https://t.me/c/1234567890/42/100` berarti thread ID `42`).
  - Cek log untuk melihat apakah ada error parsing atau push Redis: `docker compose logs -f app`.

### 5. AI call gagal / Circuit Breaker terbuka
- **Gejala:** Log menampilkan `Circuit breaker OPENED` atau `circuit breaker OPEN: AI service sedang down`, dan `ai_calls_failed` meningkat.
- **Solusi:**
  - Circuit breaker terbuka otomatis setelah 3 kali kegagalan berturut-turut dan akan mencoba kembali (*half-open*) setelah `30 detik`.
  - Periksa validitas `AI_API_KEY`, kuota/rate limit provider AI, serta `AI_API_URL`.
  - Jika respons model lambat, naikkan `AI_TIMEOUT` di `.env` (mis. `180s`).

### 6. Konflik Port di Host (`port is already allocated`)
- **Gejala:** `docker compose up` gagal karena port `8080` sudah dipakai aplikasi lain.
- **Solusi:** Ubah `HTTP_PORT` di `.env` menjadi port lain tanpa titik dua (contoh: `HTTP_PORT=8081`), lalu jalankan ulang `make up`.
