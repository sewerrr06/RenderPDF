# Technical Specification & Build Plan: RenderPDF API (High-Scale Document Engine)

## 1. Product Goal
Build a high-throughput, low-latency, SaaS PDF generation API that outperforms standard Chromium-based solutions in speed and cost. It acts as a **Managed Template & Rendering Engine** with two modes:
1. **Fast Mode (Default):** JSON data + Typst template -> PDF in < 50ms (ultra-low RAM, ideal for invoices, receipts, certificates, reports, Cyrillic support, native QR codes).
2. **HTML Mode (Optional):** JSON data + HTML/CSS template -> proxied to an internal Gotenberg worker pool.

Key differentiators vs raw self-hosted Gotenberg:
- Built-in template storage, versioning, and live preview UI.
- API key management, usage quotas, and rate limiting.
- Pre-built localized business templates (B2B Invoices, Acts, Certificates, Analytical Reports with Cyrillic & QR codes).
- Zero-egress temporary PDF storage (Cloudflare R2 / S3 compatible) with presigned download URLs.

---

## 2. Tech Stack & Architecture
- **Core API & Auth Gateway:** Go (Fiber or Gin) — stateless, high concurrency, low memory footprint.
- **Database:** PostgreSQL 16 (via `pgx/v5` connection pool).
- **Cache, Rate Limiter & Job Queue:** Redis 7 (using `asynq` or `Streams` for async batch rendering).
- **Primary PDF Engine:** Typst CLI/binary bundled in Docker worker (or Rust `axum` microservice wrapping `typst` crate).
- **Secondary HTML Engine:** Gotenberg container (isolated internal network, no public port, SSRF protection).
- **Object Storage:** Cloudflare R2 / AWS S3 (auto-delete lifecycle rule: 24h TTL).
- **Infrastructure:** Docker Compose (local/MVP) + Terraform (production).

### Data Flow
1. Client sends `POST /v1/templates/{slug}/render` with `X-API-Key` and JSON payload.
2. Go Gateway validates API key and monthly quota in Redis (sub-millisecond).
3. If `sync=true` (default for Fast Mode): renders via Typst worker pool, returns binary PDF or uploads to R2 and returns presigned URL.
4. If `async=true` or batch request: pushes job to Redis Queue, returns `202 Accepted` with `job_id`. Webhook sent upon completion.

---

## 3. Database Schema (PostgreSQL)
Implement SQL migrations using `golang-migrate` or `goose`:
- `workspaces`: `id (UUID)`, `name`, `plan (free|starter|growth)`, `monthly_limit (INT)`, `stripe_customer_id`, `created_at`
- `api_keys`: `id (UUID)`, `workspace_id`, `key_prefix`, `key_hash (SHA-256)`, `is_active`, `last_used_at`
- `templates`: `id (UUID)`, `workspace_id`, `slug`, `name`, `engine (typst|html)`, `content (TEXT)`, `sample_data (JSONB)`, `version (INT)`, `updated_at`
- `render_jobs`: `id (UUID)`, `workspace_id`, `template_id`, `status (queued|completed|failed)`, `engine`, `duration_ms`, `file_size_bytes`, `storage_key`, `error_message`, `created_at`
- **Security constraint:** NEVER persist sensitive client JSON payloads in `render_jobs` to minimize GDPR/PII liability.

---

## 4. API Endpoints

### Public Rendering API (`X-API-Key` required)
- `POST /v1/templates/{slug}/render` — Render saved template with JSON `data`. Query params: `output=binary|url`, `async=true|false`.
- `POST /v1/render/typst` — Direct raw Typst template + JSON rendering.
- `POST /v1/render/html` — Direct raw HTML rendering (routed to internal Gotenberg).
- `GET /v1/jobs/{job_id}` — Poll status & get download URL for async jobs.
- `POST /v1/batch/render` — Submit up to 100 documents in a single request (async).

### Management API (Dashboard / JWT Auth)
- `GET / POST / PUT / DELETE /api/v1/templates` — Full CRUD for templates.
- `POST /api/v1/templates/{id}/preview` — Fast preview render using `sample_data`.
- `GET / POST / DELETE /api/v1/keys` — Generate/revoke API keys (return raw key once).
- `GET /api/v1/usage` — Current billing cycle usage & error rates.

---

## 5. Step-by-Step Execution Plan for the Agent

### Phase 1: Project Scaffold & Infrastructure (Days 1–3)
- Initialize Go project structure (`cmd/api`, `cmd/worker`, `internal/config`, `internal/db`, `internal/engine`, `internal/storage`, `internal/middleware`).
- Create `docker-compose.yml` with PostgreSQL, Redis, Gotenberg (internal only), MinIO (local S3 mock), and the Go API + Worker containers.
- Write initial SQL migrations and `sqlc` queries for type-safe database access.

### Phase 2: Fast Engine & Security (Days 4–8)
- Integrate Typst rendering inside `internal/engine/typst.go`. Pass JSON data safely as input file (`--input data=...`) in an isolated temp directory cleaned up via `defer`.
- Enforce strict execution timeouts (max 5s for Typst, 15s for Gotenberg) and max payload size (5 MB).
- Implement Gotenberg client in `internal/engine/html.go` with strict SSRF mitigation (block internal IPs/localhost/cloud metadata `169.254.169.254`).
- Embed open-source Cyrillic-friendly fonts (`Inter`, `Roboto`, `Noto Sans`) directly into the Docker image.

### Phase 3: Storage, Queue & Quotas (Days 9–13)
- Implement S3/R2 uploader in `internal/storage/s3.go` with presigned URL generation (TTL: 24h).
- Implement Redis-backed API key validation, sliding-window rate limiter, and atomic monthly quota counter (synced periodically to PostgreSQL).
- Build async worker using Redis Queue for batch requests and webhook callbacks (with HMAC-SHA256 signature header).

### Phase 4: Starter Templates & Dashboard API (Days 14–18)
- Create 5 production-ready starter templates (in Typst):
  1. B2B Invoice (multicurrency, VAT/tax breakdown, QR code for payment).
  2. Act of Completion / Service Delivery.
  3. Certificate / Diploma (landscape).
  4. Analytical Report (with tables and clean pagination).
  5. Shipping Label / Receipt.
- Expose Management API endpoints for template CRUD, live preview, and usage analytics.

### Phase 5: Hardening & Load Testing (Days 19–21)
- Add Prometheus `/metrics` endpoint and structured JSON logging (`slog`).
- Add graceful shutdown so active PDF renders finish cleanly during deployments.
- Write a k6 or Go benchmark script simulating 200 concurrent render requests to verify memory stability and p95 latency (< 100ms for Typst).

---

## 6. Agent Working Rules
- Write clean, idiomatic Go code with explicit error handling and context propagation (`context.Context`).
- Every temporary file created during PDF generation MUST be deleted immediately after reading/uploading (`defer os.RemoveAll(tmpDir)`).
- Never log raw client JSON payloads or API keys.
- Write unit tests for template validation, quota enforcement, and SSRF URL blocking.
- Confirm each phase works via `docker compose up --build` and health checks before moving to the next phase.