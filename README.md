# Telegram Summarizer SaaS (Multi-Tenant RLS, Multi-Bot, Multi-Group, Multi-AI)

Service HTTP berbasis Go (Fiber) dengan isolasi **Multi-Tenant PostgreSQL Row-Level Security (RLS)**, antrean **Redis Streams**, serta **Web Dashboard** bawaan agar pengguna awam dapat memilih **Nama Grup** dan **Nama Topic/Thread** tanpa harus memasukkan angka ID secara manual.

## Fitur Utama

- **Multi-Tenant + PostgreSQL RLS**: Setiap user/organisasi mendaftar lewat `/api/v1/register` (atau Web UI `/`) dan mendapat `X-API-Key`. Semua data (`ai_providers`, `telegram_bots`, `chat_configs`, `discovered_chats`, `discovered_threads`) terisolasi ketat per `tenant_id` oleh PostgreSQL RLS (`app.current_tenant_id`).
- **Auto-Discovery Nama Grup & Nama Topic**: Saat bot menerima pesan atau event bergabung ke grup (`my_chat_member`), nama grup (`chat_title`) dan nama topic (`thread_name`) otomatis tersimpan sehingga user tinggal memilih dari dropdown/checkbox di Web UI (`/`).
- **Multi-Bot (`/webhook/:bot_id`)**: Satu service menangani banyak bot Telegram dengan `bot_token` dan `webhook_secret` masing-masing.
- **Multi-Group & Multi-Thread (`chat_configs`)**: Setiap tenant bisa mendaftarkan banyak grup & topic — bisa **berbagi 1 bot & 1 AI key yang sama**, atau **memakai bot & AI key berbeda**.
- **Multi-AI (`ai_providers`)**: Rate limiter & circuit breaker terpisah per provider.
- **Jadwal Dinamis Per-Grup**: Setiap grup bebas memakai `final_summary_cron` (harian) **atau** `final_summary_every_hours` (per N jam), dan **hanya memanggil AI & mengirim rekap jika ada pesan baru**.

---

## Struktur Project

```text
telegram-summarizer/
├── cmd/server/main.go          # Entrypoint aplikasi & auto-schema Postgres
├── migrations/001_init.sql     # DDL PostgreSQL (ai_providers, telegram_bots, chat_configs)
├── internal/
│   ├── ai/client.go            # AI HTTP ClientPool (per-provider rate limit & circuit breaker)
│   ├── config/config.go        # Loader konfigurasi global (.env)
│   ├── db/postgres.go          # PostgreSQL pool & CRUD multi-bot/grup/AI
│   ├── metrics/metrics.go      # Atomic runtime counters
│   ├── server/                 # Fiber HTTP server, /webhook/:bot_id & /api/v1/*
│   ├── storage/redis.go        # Redis Streams terisolasi per bot, chat, & thread
│   ├── summarizer/             # Logika micro-summary & final summary per grup/thread
│   ├── telegram/sender.go      # Telegram SenderPool multi-bot + thread support
│   └── worker/worker.go        # Micro-summary ticker, dynamic per-chat cron/interval, & cleanup
├── docker-compose.yml          # Stack app + PostgreSQL 16 + Redis 7
└── .env.example                # Template konfigurasi environment
```

---

## Setup

### 1. Konfigurasi `.env`

```bash
cp .env.example .env
```

| Variabel | Wajib | Default | Keterangan |
| :--- | :---: | :--- | :--- |
| `DATABASE_URL` | Ya | - | Connection string PostgreSQL |
| `ADMIN_API_KEY` | Tidak | `""` | Header `X-Admin-Key` untuk `/api/v1/*` & `/trigger/*` |
| `REDIS_URL` | Tidak | `localhost:6379` | Alamat Redis (`redis:6379` di Docker Compose) |
| `REDIS_PASSWORD` | Tidak | `""` | Password Redis jika ada |
| `HTTP_PORT` | Tidak | `8080` | Port HTTP server |
| `MICRO_CHECK_INTERVAL` | Tidak | `3m` | Interval pengecekan micro-summary |
| `MAX_CONCURRENT_AI_CALLS` | Tidak | `3` | Batas worker micro-summary paralel |
| `DATA_RETENTION_DAYS` | Tidak | `7` | Umur maksimal data stream di Redis (hari) |
| `TZ` | Tidak | `Asia/Jakarta` | Timezone default aplikasi & cleanup cron |
| `CLEANUP_CRON` | Tidak | `30 0 * * *` | Jadwal cron hapus data Redis lama |
| `LOG_LEVEL` | Tidak | `info` | Level log JSON (`debug`, `info`, `warn`, `error`) |

### 2. Jalankan Stack (Docker Compose)

```bash
docker compose up -d --build
curl http://localhost:8080/health
```

---

## Contoh Pemakaian Web UI & API (Multi-Tenant)

- Buka **`http://localhost:8080/`** di browser untuk memakai **Web Dashboard** (daftar akun, tambah AI & Bot, lalu pilih **Nama Grup** & **Nama Topic** langsung dari dropdown).
- Atau via REST API:

### 0. Daftar Akun Tenant Baru
```bash
curl -X POST http://localhost:8080/api/v1/register \
  -H "Content-Type: application/json" \
  -d '{"name":"Komunitas A","email":"admin@komunitas-a.id"}'
```
Response mengembalikan `api_key` (`ts_xxxx...`). Sertakan `-H "X-API-Key: ts_xxxx..."` di semua endpoint `/api/v1/*` berikut.

### 1. Daftarkan AI Provider
```bash
curl -X POST http://localhost:8080/api/v1/ai-providers \
  -H "Content-Type: application/json" \
  -H "X-Admin-Key: change-this-admin-key" \
  -d '{
    "name": "openai-utama",
    "api_url": "https://api.openai.com/v1/chat/completions",
    "api_key": "sk-xxx",
    "model": "gpt-4o-mini"
  }'
```

### 2. Daftarkan Bot Telegram
```bash
curl -X POST http://localhost:8080/api/v1/bots \
  -H "Content-Type: application/json" \
  -H "X-Admin-Key: change-this-admin-key" \
  -d '{
    "name": "bot-utama",
    "bot_token": "123456:ABC-DEF",
    "webhook_secret": "my-secret",
    "bot_username": "my_summary_bot"
  }'
```
Response mengembalikan `data.id` dan `webhook_url` (mis. `/webhook/<bot_id>`). Arahkan webhook Telegram ke `https://domain-anda.com/webhook/<bot_id>`.

### 3. Lihat Daftar Nama Grup & Topic yang Terdeteksi
```bash
curl http://localhost:8080/api/v1/bots/<bot_id>/discovered-chats \
  -H "X-API-Key: ts_xxxx"
```

### 4. Daftarkan Grup (Bisa Pakai Bot & AI yang Sama atau Berbeda)
```bash
curl -X POST http://localhost:8080/api/v1/chats \
  -H "Content-Type: application/json" \
  -H "X-API-Key: ts_xxxx" \
  -d '{
    "name": "Grup Dev",
    "bot_id": "<bot_id>",
    "ai_provider_id": "<ai_provider_id>",
    "chat_id": -1001234567890,
    "thread_ids": [42, 99],
    "timezone": "Asia/Jakarta",
    "micro_chunk_size": 30,
    "final_summary_cron": "59 23 * * *"
  }'
```
*(Untuk jadwal per N jam, ganti `final_summary_cron` dengan `"final_summary_every_hours": 4` — keduanya tidak boleh diisi bersamaan.)*
